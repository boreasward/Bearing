package collect

import (
	"context"
	"errors"
	"maps"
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
	calendar := f.Config.Calendars[id.Market]
	profile := profileFromSeed(id, seed, calendar, input.Now)
	verified := stored != nil || seed != nil
	if stored != nil {
		profile.Exchange, profile.Currency = stored.Exchange, stored.Currency
		profile.ListedDate, profile.Progress = stored.ListedDate, stored.Progress
		profile.Source, profile.Status = stored.Source, stored.Status
		profile.VendorSymbols = maps.Clone(stored.VendorSymbols)
		if profile.VendorSymbols == nil {
			profile.VendorSymbols = make(map[string]string)
		}
		if seed != nil {
			maps.Copy(profile.VendorSymbols, seed.VendorSymbols)
		}
	}
	var directory foundationFetch[feed.Metadata]
	if seed == nil {
		directory = f.lookup(ctx, profile, plan.span)
		profileRecord.addFetch(directory.source, directory.attempts, directory.fallback, directory.elapsed)
		if directory.err == nil {
			verified = verified || directory.value.AssetType == id.AssetType
			applyFoundationMetadata(&profile, directory.source, directory.value)
		}
	}
	needsHistory := explicit || profile.InitialStatus != "complete"
	var history *foundationTarget
	if needsHistory {
		history = &historyRecord
		switch {
		case explicit:
			history.Cause = "requested"
		case profile.InitialStart == nil:
			history.Cause = "initial_backfill"
		default:
			history.Cause = "resume_initial_gaps"
		}
	}
	if identityConflict(directory.err) {
		profileRecord.err = directory.err
		if history != nil {
			history.err = directory.err
		}
		return profileRecord, history, nil
	}
	setDefaultCurrency(&profile)
	f.verifyStock(profile, verified)
	lastClose, closed := security.LastClosed(calendar, plan.span.End, input.Now)
	windows := foundationWindows(&profile, plan.span, lastClose, explicit)
	var batches []model.Batch
	if history != nil && len(windows) == 0 {
		history.err = feed.Empty("no closed session in requested window")
		if !closed {
			history.Gaps = wireFoundationGaps([]security.Gap{{Span: plan.span, Kind: security.GapCalendar, Reason: "last closed session could not be verified"}})
		}
	}
	for _, span := range windows {
		if profile.InitialStart == nil {
			profile.InitialStart, profile.InitialEnd = &span.Start, &span.End
		}
		result := f.history(ctx, profile, verified, span, input.Now)
		window := foundationWindow{foundationSpan: wireFoundationSpan(span), Source: result.source, Attempts: len(result.attempts)}
		if result.err != nil {
			kind, _ := httpx.Classify(result.err)
			window.ErrorKind = string(kind)
		}
		history.Actual = append(history.Actual, window)
		history.addFetch(result.source, result.attempts, result.fallback, result.elapsed)
		batch := result.value
		if identityConflict(result.err) {
			profileRecord.err, history.err = result.err, result.err
			return profileRecord, history, nil
		}
		if result.err != nil {
			history.err = result.err
			history.incomplete = true
		}
		if batch.Profile.Status == "active" {
			verified = true
			mergeHistoryProfile(&profile, batch.Profile)
			f.verifyStock(profile, verified)
		}
		if batch.Span.Start.IsZero() {
			kind, _ := httpx.Classify(result.err)
			batch.Span = span
			batch.Gaps = []security.Gap{{Span: span, Kind: security.GapBars, Reason: "history unavailable: " + string(kind)}}
		}
		if (stored == nil || stored.InitialStart == nil) && profile.ListedDate != nil && profile.InitialStart.Before(*profile.ListedDate) {
			if profile.ListedDate.After(*profile.InitialEnd) {
				profile.InitialStart, profile.InitialEnd = nil, nil
			} else {
				profile.InitialStart = profile.ListedDate
			}
		}
		batch.Profile = profile
		batch.Source, batch.IsBackup, batch.FetchedAt, batch.RunID = result.source, result.backup, input.Now.UTC(), input.RunID
		FoundationCoverage(&batch, calendar, input.Now, nil)
		if input.VerifyBackup && !result.backup && result.err == nil && len(batch.Bars) > 0 {
			parity, attempts, elapsed := f.parity(ctx, profile, verified, batch, input.Now)
			history.Parity = append(history.Parity, parity)
			history.addFetch("", attempts, Fallback{}, elapsed)
		}
		history.observe(batch)
		batches = append(batches, batch)
	}
	if !verified {
		profileRecord.err = directory.err
		if profileRecord.err == nil {
			profileRecord.err = feed.Empty("identity_pending")
		}
		if history != nil && history.err == nil {
			history.err = feed.Empty("identity_pending")
		}
		return profileRecord, history, nil
	}
	if profile.Source == "" {
		profile.Source = directory.source
	}
	if len(batches) == 0 {
		batches = append(batches, model.Batch{FetchedAt: input.Now.UTC()})
	}
	var receipt model.Receipt
	err = f.Deps.Transaction(ctx, func(tx *gorm.DB) error {
		for _, batch := range batches {
			// The repository takes the security lock and merges the current checkpoint with observations from this batch.
			batch.Profile = profile
			if batch.Source == "" {
				batch.Source = profile.Source
			}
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
	if err != nil {
		profileRecord.err = err
		if history != nil {
			history.err, history.usable = err, false
		}
		return profileRecord, history, err
	}
	profileRecord.usable, profileRecord.Rows, profileRecord.Source = true, receipt.Profiles, profile.Source
	profileRecord.Progress = wireFoundationProgress(receipt.Progress)
	if history != nil {
		history.Rows, history.ActionsWritten = receipt.Bars, receipt.Actions
		history.Progress = profileRecord.Progress
	}
	return profileRecord, history, nil
}

func setDefaultCurrency(profile *model.Profile) {
	if profile.Currency != "" {
		return
	}
	switch profile.ID.Market {
	case security.MarketUS:
		profile.Currency = "USD"
	case security.MarketCN:
		profile.Currency = "CNY"
	case security.MarketHK:
		profile.Currency = "HKD"
	}
}

func mergeHistoryProfile(p *model.Profile, history model.Profile) {
	if history.NameEN != nil {
		p.NameEN = history.NameEN
	}
	if history.NameZH != nil {
		p.NameZH = history.NameZH
	}
	if history.Exchange != "" {
		p.Exchange = history.Exchange
	}
	if history.Currency != "" {
		p.Currency = history.Currency
	}
	if history.ListedDate != nil {
		p.ListedDate = history.ListedDate
	}
	if len(history.VendorSymbols) > 0 {
		if p.VendorSymbols == nil {
			p.VendorSymbols = make(map[string]string)
		}
		maps.Copy(p.VendorSymbols, history.VendorSymbols)
	}
	if history.Source != "" && p.Source == "" {
		p.Source = history.Source
	}
	if history.Status == "active" {
		p.Status = history.Status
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
				err = observedFoundationIdentity(req, m)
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

func (f Foundation) history(ctx context.Context, profile model.Profile, verified bool, span security.Span, now time.Time) foundationFetch[model.Batch] {
	out := foundationFetch[model.Batch]{err: feed.Empty("no available history source")}
	var partial foundationFetch[model.Batch]
	for i, vendor := range foundationRoutes(profile.ID, false) {
		if f.Sources.History[vendor] == nil {
			continue
		}
		if _, ok := foundationSymbol(profile, vendor); !ok {
			continue
		}
		policy := httpx.Once()
		if i == 0 {
			policy = httpx.Default()
		}
		fetch := f.historySource(ctx, profile, verified, span, now, vendor, policy)
		if fetch.value.Profile.Status == "active" {
			verified = true
			f.verifyStock(profile, verified)
		} else if out.value.Profile.Status == "active" {
			fetch.value.Profile = out.value.Profile
		}
		out = nextFoundationFetch(out, fetch, i > 0)
		if out.err == nil || !foundationFallback(out.err) || ctx.Err() != nil {
			break
		}
		if len(out.value.Bars) > len(partial.value.Bars) {
			partial = out
		}
	}
	if out.err != nil && !identityConflict(out.err) && len(partial.value.Bars) > 0 {
		out.value, out.source, out.backup = partial.value, partial.source, partial.backup
	}
	return out
}

func (f Foundation) historySource(ctx context.Context, profile model.Profile, verified bool, span security.Span, now time.Time,
	vendor string, policy httpx.Policy,
) foundationFetch[model.Batch] {
	symbol, _ := foundationSymbol(profile, vendor)
	req := feedRequest(profile.ID, symbol, span)
	clock := f.Deps.Clock
	if clock == nil {
		clock = time.Now
	}
	var partial model.Batch
	out := tryFoundation(ctx, vendor, policy, f.Deps.Sleep, func(callCtx context.Context) (model.Batch, []httpx.Attempt, error) {
		result, fetchErr := f.Sources.History[vendor].Fetch(callCtx, req)
		m := result.Metadata
		if err := observedFoundationIdentity(req, m); err != nil {
			return model.Batch{}, result.Attempts, err
		}
		if profile.ID.Market == security.MarketHK && verified && m.Currency != "" && profile.Currency != m.Currency {
			return model.Batch{}, result.Attempts, feed.Invalid("provider trading currency mismatch")
		}
		observed := confirmedHistoryProfile(profile, vendor, m)
		if fetchErr != nil && (!foundationFallback(fetchErr) || len(result.Bars) == 0) {
			return model.Batch{Profile: observed}, result.Attempts, fetchErr
		}
		if !verified && observed.Status != "active" {
			if fetchErr != nil {
				return model.Batch{}, result.Attempts, fetchErr
			}
			return model.Batch{}, result.Attempts, feed.Empty("identity_pending")
		}
		if fetchErr != nil {
			// Already returned pages can prove their price observations. An interrupted query cannot certify events.
			kind, _ := httpx.Classify(fetchErr)
			result.ActionsComplete = false
			result.Gap("bars", span.Start, span.End, "history stopped: "+string(kind))
		}
		batch, err := normalizeFoundation(result, profile.ID, span, now, clock())
		if err != nil {
			return model.Batch{Profile: observed}, result.Attempts, err
		}
		batch.Profile = observed
		batch.Profile.Status = "active"
		calendar := f.Config.Calendars[profile.ID.Market]
		FoundationCoverage(&batch, calendar, now, nil)
		if fetchErr != nil {
			if len(batch.Bars) > len(partial.Bars) {
				partial = batch
			}
			return batch, result.Attempts, fetchErr
		}
		if len(batch.Bars) == 0 && hasFoundationBarGap(batch.Gaps) {
			return batch, result.Attempts, feed.Empty("no usable daily bars")
		}
		return batch, result.Attempts, nil
	})
	if foundationFallback(out.err) && len(partial.Bars) > len(out.value.Bars) {
		out.value = partial
	}
	return out
}

func confirmedHistoryProfile(profile model.Profile, vendor string, m feed.Metadata) model.Profile {
	observed := model.Profile{ID: profile.ID, ListedDate: profile.ListedDate}
	if m.AssetType == profile.ID.AssetType {
		observed.Status = "active"
	}
	applyFoundationMetadata(&observed, vendor, m)
	return observed
}

// FoundationCoverage clips observations to verified closed sessions and uses the calendar and actual rows to
// determine uncovered intervals. excused days require separate evidence of suspension.
func FoundationCoverage(batch *model.Batch, calendar security.Calendar, now time.Time, excused []time.Time) {
	span := batch.Span
	if span.Start.IsZero() || span.End.Before(span.Start) {
		return
	}
	var dates []time.Time
	bars := batch.Bars[:0]
	for _, bar := range batch.Bars {
		closed, known := calendar.CloseAt(bar.TradeDate)
		if !known || closed.After(now) {
			continue
		}
		if batch.Profile.ListedDate != nil && bar.TradeDate.Before(*batch.Profile.ListedDate) {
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
	if batch.Profile.ListedDate != nil {
		span.Start = maxDate(span.Start, *batch.Profile.ListedDate)
	}
	if span.End.Before(span.Start) {
		batch.Gaps = nil
		batch.BarsComplete, batch.ActionsComplete = true, true
		return
	}
	missing := security.MissingGaps(calendar, span, dates, excused)
	gaps := append([]security.Gap(nil), missing...)
	for _, gap := range batch.Gaps {
		if gap.Kind == security.GapBars {
			// A truncated page can cover dates with independent observations. Only report its unobserved sessions.
			for _, actual := range missing {
				if clipped, ok := intersects(gap.Span, actual.Span); ok && actual.Kind == security.GapBars {
					gaps = append(gaps, security.Gap{Span: clipped, Kind: gap.Kind, Reason: gap.Reason})
				}
			}
		} else if clipped, ok := intersects(gap.Span, span); ok {
			gap.Span = clipped
			gaps = append(gaps, gap)
		}
	}
	if !batch.ActionsComplete && batch.Profile.ID.AssetType == security.AssetStock {
		gaps = append(gaps, security.Gap{Span: span, Kind: security.GapActions, Reason: "event coverage unavailable"})
	}
	batch.Gaps = security.MergeGaps(gaps)
	batch.BarsComplete = !hasFoundationBarGap(batch.Gaps)
}

func hasFoundationBarGap(gaps []security.Gap) bool {
	for _, gap := range gaps {
		if gap.Kind == security.GapBars || gap.Kind == security.GapCalendar {
			return true
		}
	}
	return false
}
