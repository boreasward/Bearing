package collect

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/security"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/marketdata/repository"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

// Foundation assembles the isolated foundation collector for one request.
type Foundation struct {
	Deps    Deps
	Config  FoundationConfig
	Sources FoundationSources
}

func (s Service) CollectFoundation(ctx context.Context, input FoundationInput) ([]model.FetchRun, WriteStatus, error) {
	cfg, err := LoadFoundationConfig(s.FoundationRoot)
	if err != nil {
		return nil, WriteStatus{}, err
	}
	plan, err := cfg.plan(input)
	if err != nil {
		return nil, WriteStatus{}, err
	}
	deps, err := s.Deps()
	if err != nil {
		return nil, WriteStatus{}, err
	}
	if err = deps.Ready(ctx); err != nil {
		return nil, WriteStatus{}, err
	}
	if err = foundationTablesReady(ctx, deps); err != nil {
		return nil, WriteStatus{}, err
	}
	sources, err := s.FoundationSources(cfg)
	if err != nil {
		return nil, WriteStatus{}, err
	}
	if sources.close != nil {
		defer sources.close()
	}
	f := Foundation{Deps: deps, Config: cfg, Sources: sources}
	return f.collect(ctx, plan, input)
}

func foundationTablesReady(ctx context.Context, deps Deps) error {
	return deps.Transaction(ctx, func(tx *gorm.DB) error {
		var ready bool
		if err := tx.Raw(`SELECT to_regclass('md_securities') IS NOT NULL
			AND to_regclass('md_daily_bars') IS NOT NULL AND to_regclass('md_corporate_actions') IS NOT NULL`).Scan(&ready).Error; err != nil {
			return err
		}
		if !ready {
			return &UnavailableError{Reason: "多市场数据表未就绪（需执行迁移 042）"}
		}
		return nil
	})
}

func (f Foundation) collect(ctx context.Context, plan foundationPlan, input FoundationInput) ([]model.FetchRun, WriteStatus, error) {
	started := f.Deps.Clock()
	ledger := make(map[string]*foundationTally)
	add := func(family string, result foundationTarget) {
		if ledger[family] == nil {
			ledger[family] = newFoundationTally(family)
		}
		ledger[family].add(result)
	}
	for _, id := range plan.targets {
		profile, history, err := f.collectTarget(ctx, plan, input, id)
		var unavailable *UnavailableError
		if errors.As(err, &unavailable) {
			return nil, WriteStatus{}, unavailable
		}
		add(foundationProfiles, profile)
		if history != nil {
			add(foundationBarFamily(id), *history)
		}
	}
	rows := make([]model.FetchRun, 0, len(ledger))
	for _, family := range []string{foundationProfiles, foundationIndices, foundationStocks} {
		if tally := ledger[family]; tally != nil {
			rows = append(rows, tally.row(RowParams{Trigger: input.Trigger, RunID: &input.RunID, Scope: "family",
				Session: plan.session, StartedAt: started, FinishedAt: f.Deps.Clock()}))
		}
	}
	written, err := f.Deps.WriteRuns(ctx, rows)
	if err != nil {
		reason := httpx.SanitizeReason(err.Error())
		return rows, WriteStatus{Error: &reason}, nil
	}
	return written, WriteStatus{Written: len(written)}, nil
}

func (f Foundation) collectTarget(ctx context.Context, plan foundationPlan, input FoundationInput, id security.ID) (foundationTarget, *foundationTarget, error) {
	profileRecord := foundationTarget{ID: id.String(), Requested: wireFoundationSpan(plan.span)}
	historyRecord := foundationTarget{ID: id.String(), Requested: profileRecord.Requested}
	var stored *model.Profile
	err := f.Deps.Transaction(ctx, func(tx *gorm.DB) error {
		var err error
		stored, err = repository.LoadProfile(tx, id)
		return err
	})
	explicit := plan.families[foundationBarFamily(id)]
	if err != nil {
		profileRecord.err = err
		if explicit {
			historyRecord.err = err
			return profileRecord, &historyRecord, err
		}
		return profileRecord, nil, err
	}

	seed := f.Config.index(id)
	patch := profileFromSeed(id, seed, input.Now)
	// Only patch contains fields observed in this run. The snapshot supplies planning context and is never written back.
	planning := model.Profile{ID: id}
	if stored != nil {
		planning = *stored
		planning.VendorSymbols = maps.Clone(stored.VendorSymbols)
	}
	verified := stored != nil || seed != nil
	var directory foundationFetch[feed.Metadata]
	if seed == nil {
		directory = f.lookup(ctx, planning, plan.span)
		profileRecord.addFetch(directory.source, directory.attempts, directory.fallback, directory.elapsed)
		if directory.err == nil {
			verified = verified || directory.value.AssetType == id.AssetType
			applyFoundationMetadata(&patch, directory.source, directory.value)
		}
	}
	mergeFoundationObservation(&planning, patch)
	history := foundationHistoryRecord(&historyRecord, explicit, planning.Progress)
	if identityConflict(directory.err) {
		return rejectFoundationTarget(profileRecord, history, directory.err, nil)
	}

	var batches []model.Batch
	if history != nil {
		var validationErr error
		batches, verified, validationErr = f.collectTargetWindows(ctx, plan, input, explicit, history, &planning, &patch, verified)
		if validationErr != nil {
			return rejectFoundationTarget(profileRecord, history, validationErr, nil)
		}
	}
	if !verified {
		failure := directory.err
		if failure == nil {
			failure = feed.Empty("identity_pending")
		}
		return rejectFoundationTarget(profileRecord, history, failure, nil)
	}
	if stored == nil {
		if err := foundationNewProfile(&patch); err != nil {
			return rejectFoundationTarget(profileRecord, history, err, nil)
		}
	}
	preserve := patch.Source == ""
	if preserve {
		profileRecord.err = directory.err
		if profileRecord.err == nil {
			profileRecord.err = feed.Empty("no new security profile observation")
		}
		if len(batches) == 0 && len(patch.InitialGaps) == 0 {
			profileRecord.Progress = wireFoundationProgress(planning.Progress)
			return profileRecord, history, nil
		}
	}
	patch.FetchedAt = input.Now.UTC()
	receipt, err := f.storeTarget(ctx, patch, preserve, batches)
	if err != nil {
		return rejectFoundationTarget(profileRecord, history, err, err)
	}
	if !preserve {
		profileRecord.usable, profileRecord.Source = true, patch.Source
	}
	profileRecord.Rows = receipt.Profiles
	profileRecord.Progress = wireFoundationProgress(receipt.Progress)
	if history != nil {
		history.Rows, history.ActionsWritten = receipt.Bars, receipt.Actions
		history.Progress = profileRecord.Progress
		for _, batch := range batches {
			history.observe(batch)
		}
	}
	return profileRecord, history, nil
}

func rejectFoundationTarget(profile foundationTarget, history *foundationTarget, failure, serviceErr error) (foundationTarget, *foundationTarget, error) {
	profile.err = failure
	if history != nil {
		history.err = failure
	}
	return profile, history, serviceErr
}

func foundationHistoryRecord(record *foundationTarget, explicit bool, progress model.Progress) *foundationTarget {
	switch {
	case explicit:
		record.Cause = "requested"
	case progress.InitialStatus == "complete":
		return nil
	case progress.InitialStart == nil:
		record.Cause = "initial_backfill"
	default:
		record.Cause = "resume_initial_gaps"
	}
	return record
}

func (f Foundation) collectTargetWindows(ctx context.Context, plan foundationPlan, input FoundationInput, explicit bool, history *foundationTarget,
	planning, patch *model.Profile, verified bool,
) ([]model.Batch, bool, error) {
	calendar := f.Config.Calendars[planning.ID.Market]
	requested := plan.span
	// Until E can be verified, keep the original request independent of
	// subsequent profile refreshes. Only then freeze its initial window.
	pending := planning.InitialStart == nil && len(planning.InitialGaps) > 0 && planning.InitialGaps[0].Kind == security.GapCalendar
	if pending {
		requested = planning.InitialGaps[0].Span
	}
	lastClose, closed := security.LastClosed(calendar, requested.End, input.Now)
	windows := foundationWindows(planning, requested, lastClose, explicit)
	if pending && explicit {
		if end, ok := security.LastClosed(calendar, plan.span.End, input.Now); ok && !end.Before(plan.span.Start) {
			windows = security.MergeSpans(append(windows, security.Span{Start: plan.span.Start, End: end}))
		}
	}
	if len(windows) == 0 {
		history.err = feed.Empty("no closed session in requested window")
		if !closed {
			gaps := []security.Gap{{Span: requested, Kind: security.GapCalendar, Reason: "last closed session could not be verified"}}
			history.Gaps = wireFoundationGaps(gaps)
			if planning.InitialStart == nil {
				patch.InitialGaps = gaps
			}
		}
	}
	var batches []model.Batch
	for _, span := range windows {
		f.verifyStock(*planning, verified)
		result := f.history(ctx, *planning, verified, span, input.Now)
		history.recordWindow(span, result)
		kind, _ := httpx.Classify(result.err)
		if kind == httpx.Parse {
			return nil, verified, result.err
		}
		verified = verified || result.value.verified
		mergeFoundationObservation(planning, result.value.observed)
		mergeFoundationObservation(patch, result.value.observed)
		if planning.InitialStart == nil {
			if initial, ok := security.InitialSpan(requested, lastClose, planning.ListedDate); ok {
				patch.InitialStart, patch.InitialEnd = &initial.Start, &initial.End
			}
		}
		batch := result.value.batch
		if result.err != nil {
			history.err, history.incomplete = result.err, true
			if batch.Span.Start.IsZero() {
				batch.Span = span
				batch.Profile = model.Profile{ID: planning.ID, ListedDate: planning.ListedDate}
				batch.Gaps = []security.Gap{{Span: span, Kind: security.GapBars, Reason: "history unavailable: " + string(kind)}}
				FoundationCoverage(&batch, calendar, input.Now, nil)
			}
		}
		batch.Source, batch.IsBackup, batch.FetchedAt, batch.RunID = result.source, result.backup, input.Now.UTC(), input.RunID
		// Record which pending span this batch planned against, so the store step retires only that request when it
		// adopts the fixed window under the lock.
		if pending {
			batch.PlannedPending = []security.Gap{{Span: requested, Kind: security.GapCalendar, Reason: planning.InitialGaps[0].Reason}}
		}
		if input.VerifyBackup && !result.backup && result.err == nil && len(batch.Bars) > 0 {
			parity, attempts, elapsed := f.parity(ctx, *planning, verified, batch, input.Now)
			history.Parity = append(history.Parity, parity)
			history.addParityAttempts(attempts, elapsed)
		}
		batches = append(batches, batch)
	}
	return batches, verified, nil
}

func (f Foundation) storeTarget(ctx context.Context, patch model.Profile, preserve bool, batches []model.Batch) (model.Receipt, error) {
	if len(batches) == 0 {
		batches = []model.Batch{{FetchedAt: patch.FetchedAt}}
	}
	var receipt model.Receipt
	err := f.Deps.Transaction(ctx, func(tx *gorm.DB) error {
		for _, batch := range batches {
			batch.Profile, batch.PreserveProfile = patch, preserve
			part, err := repository.StoreFoundation(tx, batch)
			if err != nil {
				return err
			}
			receipt.Profiles = max(receipt.Profiles, part.Profiles)
			receipt.Bars += part.Bars
			receipt.Actions += part.Actions
			receipt.Progress = part.Progress
		}
		return nil
	})
	return receipt, err
}

func foundationNewProfile(profile *model.Profile) error {
	if profile.Source == "" {
		return feed.Empty("no verified security profile observation")
	}
	if profile.Exchange == "" {
		profile.Exchange = foundationExchange(profile.ID, "")
	}
	if profile.Currency != "" {
		return nil
	}
	switch profile.ID.Market {
	case security.MarketUS:
		profile.Currency = "USD"
	case security.MarketCN:
		profile.Currency = "CNY"
	default:
		return feed.Empty("no verified Hong Kong trading currency")
	}
	return nil
}

func mergeFoundationObservation(p *model.Profile, observed model.Profile) {
	if observed.NameEN != nil {
		p.NameEN = observed.NameEN
	}
	if observed.NameZH != nil {
		p.NameZH = observed.NameZH
	}
	if observed.Exchange != "" {
		p.Exchange = observed.Exchange
	}
	if observed.Currency != "" {
		p.Currency = observed.Currency
	}
	if observed.ListedDate != nil {
		p.ListedDate = observed.ListedDate
	}
	if len(observed.VendorSymbols) > 0 {
		if p.VendorSymbols == nil {
			p.VendorSymbols = make(map[string]string)
		}
		maps.Copy(p.VendorSymbols, observed.VendorSymbols)
	}
	if p.Source == "" {
		p.Source = observed.Source
	}
}

func identityConflict(err error) bool {
	if err == nil {
		return false
	}
	kind, _ := httpx.Classify(err)
	for _, word := range []string{"identity", "instrument type", "currency mismatch", "counter currency"} {
		if kind == httpx.Parse && strings.Contains(err.Error(), word) {
			return true
		}
	}
	return false
}

func (f Foundation) lookup(ctx context.Context, profile model.Profile, span security.Span) foundationFetch[feed.Metadata] {
	var out foundationFetch[feed.Metadata]
	for i, vendor := range foundationRoutes(profile.ID, true) {
		symbol, ok := foundationSymbol(profile, vendor)
		source := f.Sources.Directories[vendor]
		if !ok || source == nil {
			continue
		}
		policy := httpx.Once()
		if i == 0 && vendor != vendorSEC {
			policy = httpx.Default()
		} // SEC applies fetch-1 inside the directory cache.
		req := feedRequest(profile.ID, symbol, span)
		fetch := tryFoundation(ctx, vendor, policy, f.Deps.Sleep, func(callCtx context.Context) (feed.Metadata, []httpx.Attempt, error) {
			m, err := source.Lookup(callCtx, req)
			if err == nil {
				err = observedFoundationIdentity(profile.ID, req, m)
			}
			return m, m.Attempts, err
		})
		out = nextFoundationFetch(out, fetch, i > 0)
		if out.err == nil || !foundationFallback(out.err) || ctx.Err() != nil {
			return out
		}
	}
	return out
}

func (f Foundation) verifyStock(profile model.Profile, verified bool) {
	if symbol, ok := foundationSymbol(profile, security.VendorTiingo); verified && ok && profile.ID.Market == security.MarketUS &&
		profile.ID.AssetType == security.AssetStock && f.Sources.verifiedUSStocks != nil {
		f.Sources.verifiedUSStocks[symbol] = true
	}
}

type foundationHistory struct {
	batch    model.Batch
	observed model.Profile
	verified bool
}

func (f Foundation) history(ctx context.Context, profile model.Profile, verified bool, span security.Span, now time.Time) foundationFetch[foundationHistory] {
	out := foundationFetch[foundationHistory]{err: feed.Empty("no available history source")}
	var partial foundationFetch[foundationHistory]
	for i, vendor := range foundationRoutes(profile.ID, false) {
		if _, ok := foundationSymbol(profile, vendor); !ok || f.Sources.History[vendor] == nil {
			continue
		}
		policy := httpx.Once()
		if i == 0 {
			policy = httpx.Default()
		}
		fetch := f.historySource(ctx, profile, verified, span, now, vendor, policy)
		if fetch.value.verified {
			verified = true
			f.verifyStock(profile, verified)
		}
		if fetch.value.observed.Source == "" {
			fetch.value.observed = out.value.observed
		}
		fetch.value.verified = fetch.value.verified || out.value.verified
		out = nextFoundationFetch(out, fetch, i > 0)
		if out.err == nil || !foundationFallback(out.err) || ctx.Err() != nil {
			break
		}
		if len(out.value.batch.Bars) > len(partial.value.batch.Bars) {
			partial = out
		}
	}
	if retainsFoundationPages(out.err) && len(partial.value.batch.Bars) > len(out.value.batch.Bars) {
		out.value, out.source, out.backup = partial.value, partial.source, partial.backup
	}
	return out
}

func (f Foundation) historySource(ctx context.Context, profile model.Profile, verified bool, span security.Span, now time.Time,
	vendor string, policy httpx.Policy,
) foundationFetch[foundationHistory] {
	symbol, _ := foundationSymbol(profile, vendor)
	req := feedRequest(profile.ID, symbol, span)
	clock := f.Deps.Clock
	if clock == nil {
		clock = time.Now
	}
	var partial foundationHistory
	out := tryFoundation(ctx, vendor, policy, f.Deps.Sleep, func(callCtx context.Context) (foundationHistory, []httpx.Attempt, error) {
		result, fetchErr := f.Sources.History[vendor].Fetch(callCtx, req)
		m := result.Metadata
		if err := observedFoundationIdentity(profile.ID, req, m); err != nil {
			return foundationHistory{}, result.Attempts, err
		}
		if profile.ID.Market == security.MarketHK && profile.Currency != "" && m.Currency != "" && profile.Currency != m.Currency {
			return foundationHistory{}, result.Attempts, feed.Invalid("provider trading currency mismatch")
		}
		observation := foundationHistory{observed: model.Profile{ID: profile.ID}, verified: m.AssetType == profile.ID.AssetType}
		applyFoundationMetadata(&observation.observed, vendor, m)
		if fetchErr != nil && (!foundationFallback(fetchErr) || len(result.Bars) == 0) {
			return observation, result.Attempts, fetchErr
		}
		if !verified && !observation.verified {
			if fetchErr == nil {
				fetchErr = feed.Empty("identity_pending")
			}
			return foundationHistory{}, result.Attempts, fetchErr
		}
		if fetchErr != nil {
			// Already returned pages can prove their price observations. An interrupted query cannot certify events.
			kind, _ := httpx.Classify(fetchErr)
			result.BarsComplete, result.ActionsComplete, result.DividendsComplete = false, false, false
			result.Gap("bars", span.Start, span.End, "history stopped: "+string(kind))
		}
		batch, err := normalizeFoundation(result, profile.ID, span, now, clock())
		if err != nil {
			return observation, result.Attempts, err
		}
		if batch.Profile.ListedDate == nil || now.Before(profile.FetchedAt) && profile.ListedDate != nil {
			batch.Profile.ListedDate = profile.ListedDate
		}
		FoundationCoverage(&batch, f.Config.Calendars[profile.ID.Market], now, nil)
		observation.batch = batch
		if fetchErr != nil {
			if len(batch.Bars) > len(partial.batch.Bars) {
				partial = observation
			}
			return observation, result.Attempts, fetchErr
		}
		if len(batch.Bars) == 0 && hasFoundationBarGap(batch.Gaps) {
			return observation, result.Attempts, feed.Empty("no usable daily bars")
		}
		return observation, result.Attempts, nil
	})
	if retainsFoundationPages(out.err) && len(partial.batch.Bars) > len(out.value.batch.Bars) {
		out.value = partial
	}
	return out
}

// Terminal HTTP and transport failures still allow already validated pages to be committed.
func retainsFoundationPages(err error) bool {
	kind, _ := httpx.Classify(err)
	return err != nil && kind != httpx.Parse
}

// FoundationCoverage clips observations to independently verified scope, then checks actual rows against
// exchange sessions. Excused dates require separate suspension evidence.
func FoundationCoverage(batch *model.Batch, calendar security.Calendar, now time.Time, excused []time.Time) {
	span := batch.Span
	if span.Start.IsZero() || span.End.Before(span.Start) {
		return
	}
	if batch.Profile.ListedDate != nil {
		span.Start = maxDate(span.Start, *batch.Profile.ListedDate)
	}
	if span.End.Before(span.Start) {
		batch.Span = security.Span{}
		batch.Bars, batch.Actions, batch.Gaps = nil, nil, nil
		batch.BarsComplete, batch.ActionsComplete = false, false
		return
	}
	batch.Span = span
	var dates []time.Time
	bars := batch.Bars[:0]
	for _, bar := range batch.Bars {
		closed, known := calendar.CloseAt(bar.TradeDate)
		if !known || closed.After(now) || !feed.InWindow(bar.TradeDate, span.Start, span.End) {
			continue
		}
		bar.PrevClose = nil
		if n := len(bars); n > 0 {
			prev := bars[n-1]
			if day, ok := security.LastClosed(calendar, bar.TradeDate.AddDate(0, 0, -1), now); ok && day.Equal(prev.TradeDate) {
				bar.PrevClose = &prev.Close
			}
		}
		bars = append(bars, bar)
		dates = append(dates, bar.TradeDate)
	}
	batch.Bars = bars
	batch.Actions = slices.DeleteFunc(batch.Actions, func(a security.Action) bool {
		return !feed.InWindow(a.ExDate, span.Start, span.End)
	})
	missing := security.MissingGaps(calendar, span, dates, excused)
	gaps := foundationPageGaps(span, missing, batch.Gaps, dates, batch.BarsComplete)
	if !batch.ActionsComplete && batch.Profile.ID.AssetType == security.AssetStock {
		gaps = append(gaps, security.Gap{Span: span, Kind: security.GapActions, Reason: "event coverage unavailable"})
	}
	batch.Gaps = security.MergeGaps(gaps)
	batch.BarsComplete = !hasFoundationBarGap(batch.Gaps) && !slices.ContainsFunc(batch.Gaps, func(g security.Gap) bool { return g.Kind == security.GapPagination })
}

func foundationPageGaps(span security.Span, missing, reported []security.Gap, dates []time.Time, complete bool) []security.Gap {
	gaps := append([]security.Gap(nil), missing...)
	hasPriceReport := false
	for _, gap := range reported {
		if gap.Kind == security.GapBasis {
			gaps = append(gaps, gap)
			continue
		}
		clipped, ok := intersects(gap.Span, span)
		if !ok {
			continue
		}
		gap.Span = clipped
		switch gap.Kind {
		case security.GapBars, security.GapPagination:
			hasPriceReport = true
			matched := false
			for _, actual := range missing {
				if lost, ok := intersects(clipped, actual.Span); ok && actual.Kind == security.GapBars {
					gaps = append(gaps, security.Gap{Span: lost, Kind: security.GapBars, Reason: gap.Reason})
					matched = true
				}
			}
			// Preserve pagination evidence separately when the observed dates do not explain the provider's report.
			if (gap.Kind == security.GapPagination || !complete && !matched) && slices.ContainsFunc(dates, func(d time.Time) bool {
				return feed.InWindow(d, clipped.Start, clipped.End)
			}) {
				gap.Kind = security.GapPagination
				gaps = append(gaps, gap)
			}
		default:
			gaps = append(gaps, gap)
		}
	}
	if !complete && !hasPriceReport && !hasFoundationBarGap(missing) && len(dates) > 0 {
		gaps = append(gaps, security.Gap{Span: span, Kind: security.GapPagination, Reason: "provider did not confirm price pagination"})
	}
	return gaps
}

func hasFoundationBarGap(gaps []security.Gap) bool {
	return slices.ContainsFunc(gaps, func(g security.Gap) bool { return g.Kind == security.GapBars || g.Kind == security.GapCalendar })
}
