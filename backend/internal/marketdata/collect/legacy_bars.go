package collect

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/security"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/tiingo"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/yahoo"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/marketdata/repository"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

// LegacyBarSource owns the fetch policy for a legacy US bars request. Backtests can read identity evidence only.
type LegacyBarSource interface {
	Fetch(context.Context, Request, bool) (BarRows, error)
}

type sharedYahooBars interface {
	BarSource
	FetchWithLegacy(context.Context, feed.Request) (feed.Result, yahoo.LegacyHistory, error)
}

// LegacyBarsOptions holds the settings and credentials of one service request.
type LegacyBarsOptions struct {
	SectorETFs  []string
	Calendar    security.Calendar
	ReadProfile func(context.Context, security.ID) (*model.Profile, error)
	StoredBars  storedBarsReader
	Key         string
	Tiingo      feed.Options
	Sleep       func(time.Duration)
}

type legacyBars struct {
	primary sharedYahooBars
	options LegacyBarsOptions
}

func NewLegacyBars(primary sharedYahooBars, options LegacyBarsOptions) LegacyBarSource {
	options.SectorETFs = slices.Clone(options.SectorETFs)
	options.Key = strings.TrimSpace(options.Key)
	return legacyBars{primary: primary, options: options}
}

type legacyObservation struct {
	old           BarRows
	result        feed.Result
	verified      bool
	conflict      bool
	foundationErr error
}

type legacyTarget struct {
	request                Request
	id                     security.ID
	profile                *model.Profile
	old, foundation, query security.Span
	clock                  time.Time
	knownFund              bool
	candidate              bool
	probe                  bool
}

type legacyCall func(context.Context, security.Span) foundationFetch[legacyObservation]

func (l legacyBars) Fetch(ctx context.Context, req Request, backtest bool) (BarRows, error) {
	out := BarRows{Source: security.VendorYFinance}
	target, err := l.plan(ctx, req, backtest)
	if err != nil {
		return out, err
	}
	call := l.primaryCall(target)
	primary, got, fetchErr := readLegacyHistory(ctx, call, target, &out, !backtest)
	verified := target.verified(primary)
	out.IdentityPending = !target.knownFund && !verified
	var olderStart time.Time
	if fetchErr == nil {
		if backtest {
			out.Rows, out.Skipped = got.Rows, got.Skipped
			return out, nil
		}
		olderStart, fetchErr = l.completeCollection(ctx, target, call, primary, got, &out, verified)
		if fetchErr == nil || olderStart.IsZero() || !foundationFallback(fetchErr) {
			return out, fetchErr
		}
	}
	primaryEmpty := isEmpty(fetchErr) && len(got.Rows) == 0
	canFallback := target.candidate && fetchErr != nil && foundationFallback(fetchErr) && !primary.conflict &&
		l.options.Key != "" && !req.disableBackup && ctx.Err() == nil
	if backtest && canFallback && l.options.ReadProfile != nil {
		// A successful Yahoo read never opens the database. A failed identity read provides no evidence.
		if profile, err := l.options.ReadProfile(ctx, target.id); err == nil {
			target.profile = profile
		}
	}
	verified = target.verified(primary)
	out.IdentityPending = !target.knownFund && !verified
	if canFallback && verified {
		fetchErr = l.tryBackup(ctx, target, primary, olderStart, backtest, &out, fetchErr)
	}
	if !backtest && fetchErr != nil && primaryEmpty && primary.verified && verified && !out.IdentityPending && ctx.Err() == nil {
		// Keep independently confirmed chart metadata when neither source can supply prices.
		out.Foundation = legacyProfileOnly(target.id, primary.result.Metadata, target.request.Now)
	}
	return out, fetchErr
}

func (l legacyBars) plan(ctx context.Context, req Request, backtest bool) (legacyTarget, error) {
	symbol := strings.ToUpper(strings.TrimSpace(req.Target))
	knownFund := symbol == benchmark || slices.ContainsFunc(l.options.SectorETFs, func(fund string) bool {
		return strings.EqualFold(symbol, strings.TrimSpace(fund))
	})
	id, idErr := security.ParseID("US:stock:" + symbol)
	clock := l.options.Tiingo.Clock()
	zone, _ := security.Location(security.MarketUS)
	basis := feed.Date(clock.In(zone))
	if req.Now.IsZero() {
		req.Now = clock
	}
	old := security.Span{Start: feed.Date(req.Start), End: feed.Date(req.End)}
	t := legacyTarget{request: req, id: id, clock: clock, knownFund: knownFund, old: old, query: old}
	// Other one-letter suffixes can name a foreign exchange (for example .L or .T).
	shareClass := strings.HasSuffix(symbol, ".A") || strings.HasSuffix(symbol, ".B")
	t.candidate = !knownFund && idErr == nil && (id.Code == symbol || shareClass) &&
		!old.Start.IsZero() && !old.Start.After(basis) && !old.End.Before(old.Start)
	if !t.candidate {
		return t, nil
	}
	t.probe = id.Code == symbol
	if !backtest && l.options.ReadProfile != nil {
		p, err := l.options.ReadProfile(ctx, id)
		if err != nil {
			return t, err
		}
		t.profile = p
		// A dotted share-class alias can overlap a foreign ticker suffix. Require independent US evidence.
		t.probe = t.probe || legacyVerifiedProfile(p) && t.mappingAgrees()
	}
	if t.probe {
		t.query.End = minDate(old.End, basis)
		if !backtest && t.mappingAgrees() {
			t.foundation = l.foundationWindow(id, t.profile, old, req.Now)
			if !t.foundation.Start.IsZero() {
				t.query.Start = minDate(t.query.Start, t.foundation.Start)
			}
		}
	}
	return t, nil
}

func (t legacyTarget) mappingAgrees() bool {
	if t.profile == nil {
		return true
	}
	symbol := t.profile.VendorSymbols[security.VendorYFinance]
	return symbol == "" || symbol == t.id.Code
}

func (t legacyTarget) verified(a legacyObservation) bool {
	return t.candidate && !a.conflict && t.mappingAgrees() && !legacyIdentityConflict(t.profile, a.result.Metadata) &&
		(a.verified || legacyVerifiedProfile(t.profile))
}

func (l legacyBars) primaryCall(t legacyTarget) legacyCall {
	if t.probe {
		return func(ctx context.Context, span security.Span) foundationFetch[legacyObservation] {
			return l.yahoo(ctx, t.id, span)
		}
	}
	return func(ctx context.Context, span security.Span) foundationFetch[legacyObservation] {
		return l.yahooLegacy(ctx, t.request.Target, span.Start, span.End)
	}
}

func (l legacyBars) tryBackup(ctx context.Context, t legacyTarget, primary legacyObservation, olderStart time.Time,
	backtest bool, out *BarRows, cause error,
) error {
	p := model.Profile{ID: t.id}
	if t.profile != nil {
		p = *t.profile
	}
	symbol, ok := foundationSymbol(p, security.VendorTiingo)
	if !ok {
		return cause
	}
	if !backtest && olderStart.IsZero() && l.options.StoredBars != nil {
		stored, err := l.options.StoredBars(ctx, t.request.Target, t.old.Start, nil)
		if err != nil {
			return err
		}
		if len(stored.Before) > 0 {
			olderStart = stored.Before[0]
		}
	}
	if !olderStart.IsZero() {
		t.query.Start = minDate(t.query.Start, olderStart)
	}
	zone, _ := security.Location(t.id.Market)
	t.query.End = minDate(t.query.End, feed.Date(t.clock.In(zone)))
	reason := httpx.SanitizeReason(cause.Error())
	out.Fallback = Fallback{Tried: true, Reason: &reason}
	out.Source = security.VendorTiingo
	backup := l.tiingo(symbol)
	call := func(ctx context.Context, span security.Span) foundationFetch[legacyObservation] {
		return l.backup(ctx, backup, p, primary.result.Metadata, symbol, span, t.request.Now, t.clock)
	}
	observed, got, err := readLegacyHistory(ctx, call, t, out, false)
	if observed.conflict {
		out.IdentityPending = true
	}
	if err != nil {
		return err
	}
	if backtest {
		out.Rows, out.Skipped = got.Rows, got.Skipped
		return nil
	}
	_, err = l.completeCollection(ctx, t, nil, observed, got, out, true)
	return err
}

func (call legacyCall) record(ctx context.Context, span security.Span, out *BarRows) foundationFetch[legacyObservation] {
	found := call(ctx, span)
	out.Attempts = appendFoundationAttempts(out.Attempts, found.attempts, found.source)
	out.ElapsedMS += found.elapsed
	return found
}

func readLegacyHistory(ctx context.Context, call legacyCall, t legacyTarget, out *BarRows, repairLast bool) (legacyObservation, BarRows, error) {
	found := call.record(ctx, t.query, out)
	observed := found.value
	got := legacyWindow(observed.old, t.old.Start, t.old.End)
	if t.verified(observed) {
		if err := validateLegacyStock(t, observed); err != nil {
			return observed, BarRows{}, err
		}
	}
	if found.err != nil {
		return observed, got, found.err
	}
	if repairLast && legacyNeedsLast(t.request, got) {
		day := t.request.Session
		last := call.record(ctx, security.Span{Start: day, End: day}, out)
		if t.verified(observed) && legacyEvidenceConflicts(t, observed, last.value) {
			observed.conflict = true
			return observed, BarRows{}, feed.Invalid("Yahoo last-day response conflicts with the security identity")
		}
		confirmedStock := t.verified(observed) || t.verified(last.value)
		if confirmedStock {
			if err := validateLegacyStock(t, last.value); err != nil {
				return observed, BarRows{}, err
			}
		}
		if last.err != nil && !isEmpty(last.err) {
			return observed, got, last.err
		}
		if i := slices.IndexFunc(last.value.old.Rows, func(b model.Bar) bool { return b.Date.Equal(day) }); i >= 0 {
			if confirmedStock {
				if err := validateLegacyOverlap(t, observed, last.value, maxDate(t.query.Start, day)); err != nil {
					return observed, BarRows{}, err
				}
			}
			got.Rows = append(got.Rows, last.value.old.Rows[i])
			got.Skipped = slices.DeleteFunc(got.Skipped, day.Equal)
			mergeLegacyLast(&observed, last.value, day)
		}
	}
	if len(got.Rows) == 0 {
		return observed, got, feed.Empty("no valid bars")
	}
	return observed, got, nil
}

func (l legacyBars) completeCollection(ctx context.Context, t legacyTarget, call legacyCall, observed legacyObservation,
	got BarRows, out *BarRows, verified bool,
) (time.Time, error) {
	var batch *model.Batch
	if verified {
		var err error
		batch, err = l.batch(observed.result, t, out.Source)
		if err != nil {
			return time.Time{}, err
		}
	}
	basisResult, basisStart := observed.result, t.query.Start
	if l.options.StoredBars != nil {
		var refetchedFrom time.Time
		fetch := func(ctx context.Context, start, end time.Time) (BarRows, error) {
			if call == nil {
				// A fallback already fetched the full required range in one request.
				return legacyWindow(observed.old, start, end), nil
			}
			refetchedFrom = start
			found := call.record(ctx, security.Span{Start: start, End: end}, out)
			if verified && legacyEvidenceConflicts(t, observed, found.value) {
				out.IdentityPending = true
				return BarRows{}, feed.Invalid("Yahoo older history conflicts with the security identity")
			}
			if verified {
				if err := validateLegacyStock(t, found.value); err != nil {
					return BarRows{}, err
				}
				if found.err == nil {
					if err := validateLegacyOverlap(t, observed, found.value, maxDate(t.query.Start, start)); err != nil {
						return BarRows{}, err
					}
					if start.Before(basisStart) {
						basisResult, basisStart = found.value.result, start
					}
				}
			}
			return found.value.old, found.err
		}
		older, err := olderBarsInTheNewBasis(ctx, l.options.StoredBars, fetch, t.request.Target, got.Rows, observed.old.Rows, t.old.Start)
		if err != nil {
			return refetchedFrom, err
		}
		if len(older.Rows) > 0 {
			out.rebaseBefore = t.old.Start
		}
		got.Rows = append(older.Rows, got.Rows...)
		got.Skipped = append(older.Skipped, got.Skipped...)
	}
	if verified && basisResult.SplitChainComplete {
		basis, err := legacyShareBasis(basisResult, basisStart, got.Rows)
		if err != nil {
			return time.Time{}, err
		}
		out.basis = basis
	}
	out.Rows, out.Skipped, out.Foundation = got.Rows, got.Skipped, batch
	out.ActionsSkippedOnBackup = batch != nil && batch.IsBackup && !batch.ActionsComplete
	return time.Time{}, nil
}

func validateLegacyStock(t legacyTarget, a legacyObservation) error {
	if a.foundationErr != nil {
		return a.foundationErr
	}
	for _, b := range a.old.Rows {
		bar := security.Bar{TradeDate: b.Date, Open: b.Open, High: b.High, Low: b.Low, Close: b.Close, Volume: b.Volume}
		if err := security.Validate(t.id, bar, t.request.Now); err != nil {
			return feed.Invalid(err.Error())
		}
	}
	// Validate the observed prices even when the separate split evidence is incomplete.
	for _, b := range a.result.Bars {
		b.PriceBasis = feed.Raw
		if _, _, err := normalizeFoundationBar(b, t.id, security.Span{Start: b.Date, End: b.Date}, t.request.Now, "USD", nil); err != nil {
			return err
		}
	}
	return nil
}

func legacyEvidenceConflicts(t legacyTarget, first, second legacyObservation) bool {
	return first.conflict || second.conflict || legacyIdentityConflict(t.profile, second.result.Metadata) ||
		legacyVenueConflict(first.result.Metadata.Exchange, second.result.Metadata.Exchange)
}

func validateLegacyOverlap(t legacyTarget, first, second legacyObservation, from time.Time) error {
	if !first.verified || !second.verified || legacyEvidenceConflicts(t, first, second) {
		return feed.Invalid("Yahoo history responses disagree on security identity")
	}
	a, b := first.result, second.result
	if !a.SplitChainComplete || !b.SplitChainComplete || !a.Basis.Equal(b.Basis) {
		return feed.Invalid("Yahoo history responses do not prove a common split basis")
	}
	left, leftErr := legacySplitsThrough(a, from)
	right, rightErr := legacySplitsThrough(b, from)
	if leftErr != nil || rightErr != nil || !slices.EqualFunc(left, right, func(a, b security.Action) bool {
		return a.ExDate.Equal(b.ExDate) && a.SplitFactor.Equal(b.SplitFactor)
	}) {
		return feed.Invalid("Yahoo history responses disagree on splits through the adjustment basis")
	}
	return nil
}

func legacyShareBasis(result feed.Result, start time.Time, rows []model.Bar) (repository.LegacyShareBasis, error) {
	chain, err := legacySplitsThrough(result, start)
	if err != nil {
		return repository.LegacyShareBasis{}, err
	}
	basis := repository.LegacyShareBasis{Through: result.Basis, Splits: make(map[time.Time]decimal.Decimal, len(chain))}
	for _, action := range chain {
		// The compatibility column stores six places; price conversion used the full factor already.
		basis.Splits[action.ExDate] = action.SplitFactor.RoundBank(6)
	}
	for _, b := range rows {
		factor, found := basis.Splits[b.Date]
		if !found {
			factor = foundationOne
		}
		if !b.SplitFactor.Equal(factor) {
			return repository.LegacyShareBasis{}, feed.Invalid("legacy split factor disagrees with the verified split chain")
		}
	}
	return basis, nil
}

func legacySplitsThrough(result feed.Result, from time.Time) ([]security.Action, error) {
	result.Actions = append(slices.Clone(result.Actions), result.TailActions...)
	actions, err := foundationSplitChain(result, security.Span{Start: from, End: result.Basis}, result.Basis)
	slices.SortFunc(actions, func(a, b security.Action) int { return a.ExDate.Compare(b.ExDate) })
	return actions, err
}

func (l legacyBars) foundationWindow(id security.ID, profile *model.Profile, old security.Span, now time.Time) security.Span {
	zone, _ := security.Location(id.Market)
	last, ok := security.LastClosed(l.options.Calendar, minDate(old.End, feed.Date(now.In(zone))), now)
	if !ok {
		return security.Span{}
	}
	if profile == nil {
		profile = &model.Profile{ID: id}
	}
	span := security.Span{Start: old.Start, End: last}
	for _, window := range foundationWindows(profile, old, last, true) {
		span.Start = minDate(span.Start, window.Start)
	}
	return span
}

func legacyVerifiedProfile(profile *model.Profile) bool {
	return profile != nil && profile.Currency == "USD" &&
		slices.Contains([]string{vendorSEC, security.VendorYFinance, security.VendorTiingo}, profile.Source)
}

func legacyIdentityConflict(profile *model.Profile, observed feed.Metadata) bool {
	if profile == nil {
		return false
	}
	return profile.Currency != "" && observed.Currency != "" && profile.Currency != observed.Currency ||
		legacyVenueConflict(profile.Exchange, observed.Exchange)
}

func legacyVenueConflict(prior, current string) bool {
	prior, current = strings.TrimSpace(prior), strings.TrimSpace(current)
	if prior == "" || current == "" || strings.EqualFold(prior, current) {
		return false
	}
	left, right := feed.USExchange(prior), feed.USExchange(current)
	return left != "US" && right != "US" && (left == "" || left != right)
}

func (l legacyBars) yahoo(ctx context.Context, id security.ID, span security.Span) foundationFetch[legacyObservation] {
	return tryFoundation(ctx, security.VendorYFinance, httpx.Default(), l.options.Sleep,
		func(ctx context.Context) (legacyObservation, []httpx.Attempt, error) {
			r, old, err := l.primary.FetchWithLegacy(ctx, feedRequest(id, id.Code, span))
			kind, _ := httpx.Classify(err)
			out := legacyObservation{result: r, verified: r.Metadata.AssetType == id.AssetType,
				conflict: kind == httpx.Parse && r.Metadata.AssetType == ""}
			for _, b := range old.Bars {
				out.old.Rows = append(out.old.Rows, model.Bar(b))
			}
			out.old.Skipped = old.Skipped
			if old.Err != nil && out.conflict {
				return out, r.Attempts, err
			}
			if out.verified && kind == httpx.Parse {
				out.foundationErr = err
			}
			return out, r.Attempts, yahooError(old.Err)
		})
}

func (l legacyBars) yahooLegacy(ctx context.Context, symbol string, start, end time.Time) foundationFetch[legacyObservation] {
	out := foundationFetch[legacyObservation]{source: security.VendorYFinance}
	answer, err := httpx.Fetch(ctx, symbol, func() (BarRows, error) {
		return history(ctx, l.primary, symbol, start, end)
	}, httpx.Default(), l.options.Sleep)
	out.value.old, out.attempts, out.elapsed, out.err = answer.Value, answer.Attempts, answer.ElapsedMS, err
	var failure *httpx.Error
	if errors.As(err, &failure) {
		out.attempts, out.elapsed = failure.Attempts, failure.ElapsedMS()
	}
	return out
}

func legacyWindow(got BarRows, start, end time.Time) BarRows {
	var clipped BarRows
	for _, bar := range got.Rows {
		if feed.InWindow(bar.Date, start, end) {
			clipped.Rows = append(clipped.Rows, bar)
		}
	}
	for _, day := range got.Skipped {
		if feed.InWindow(day, start, end) {
			clipped.Skipped = append(clipped.Skipped, day)
		}
	}
	return clipped
}

func legacyNeedsLast(req Request, got BarRows) bool {
	return req.Start.Before(req.Session) && !req.Session.After(req.End) && !hasDay(got.Rows, req.Session)
}

func mergeLegacyLast(first *legacyObservation, last legacyObservation, day time.Time) {
	// The repair can prove the last price. Coverage and corporate-action evidence still come from the full response.
	if !first.verified || !last.verified || !last.result.SplitChainComplete || !first.result.Basis.Equal(last.result.Basis) ||
		slices.ContainsFunc(first.result.Bars, func(b feed.Bar) bool { return b.Date.Equal(day) }) {
		return
	}
	for _, bar := range last.result.Bars {
		if bar.Date.Equal(day) {
			first.result.Bars = append(first.result.Bars, bar)
			return
		}
	}
}

func legacyProfileOnly(id security.ID, metadata feed.Metadata, now time.Time) *model.Batch {
	p := model.Profile{ID: id, FetchedAt: now.UTC()}
	applyFoundationMetadata(&p, security.VendorYFinance, metadata)
	return &model.Batch{Profile: p, Source: security.VendorYFinance, FetchedAt: now.UTC()}
}

func (l legacyBars) batch(result feed.Result, t legacyTarget, source string) (*model.Batch, error) {
	profile, id, span, req := t.profile, t.id, t.foundation, t.request
	if span.Start.IsZero() || span.End.Before(span.Start) {
		return legacyCalendarPending(t, result.Metadata, source), nil
	}
	// Today's (possibly open) and later observations can prove the adjustment basis, but lie outside the storage span.
	result.TailActions = append(slices.Clone(result.TailActions), slices.DeleteFunc(slices.Clone(result.Actions), func(a feed.Action) bool {
		return !a.Date.After(span.End)
	})...)
	result.Actions = slices.DeleteFunc(slices.Clone(result.Actions), func(a feed.Action) bool { return a.Date.After(span.End) })
	result.Bars = slices.DeleteFunc(slices.Clone(result.Bars), func(b feed.Bar) bool { return b.Date.After(span.End) })
	if source == security.VendorYFinance && !result.SplitChainComplete {
		// Keep the legacy price basis and retain the missing evidence. Never persist adjusted prices as raw.
		result.Bars, result.Actions = nil, nil
		result.BarsComplete, result.ActionsComplete = false, false
	}
	batch, err := normalizeFoundation(result, id, span, req.Now, t.clock)
	if err != nil {
		return nil, err
	}
	applyFoundationMetadata(&batch.Profile, source, result.Metadata)
	if profile != nil {
		if batch.Profile.ListedDate == nil || req.Now.Before(profile.FetchedAt) {
			batch.Profile.ListedDate = profile.ListedDate
		}
		if batch.Profile.Exchange == "US" && profile.Exchange != "" {
			batch.Profile.Exchange = profile.Exchange
		}
	}
	if profile == nil || profile.InitialStart == nil && profile.InitialEnd == nil {
		if initial, ok := security.InitialSpan(span, span.End, batch.Profile.ListedDate); ok {
			batch.Profile.InitialStart, batch.Profile.InitialEnd = &initial.Start, &initial.End
		}
	}
	FoundationCoverage(&batch, l.options.Calendar, req.Now, nil)
	batch.Source, batch.IsBackup, batch.RunID = source, source == security.VendorTiingo, req.runID
	return &batch, nil
}

func legacyCalendarPending(t legacyTarget, metadata feed.Metadata, source string) *model.Batch {
	now := t.request.Now.UTC()
	p := model.Profile{ID: t.id, FetchedAt: now}
	applyFoundationMetadata(&p, source, metadata)
	if t.profile != nil && (p.ListedDate == nil || now.Before(t.profile.FetchedAt)) {
		p.ListedDate = t.profile.ListedDate
	}
	zone, _ := security.Location(t.id.Market)
	end := minDate(t.old.End, feed.Date(now.In(zone)))
	span, ok := security.InitialSpan(t.old, end, p.ListedDate)
	batch := model.Batch{Profile: p, Source: source, IsBackup: source == security.VendorTiingo, RunID: t.request.runID, FetchedAt: now}
	if ok {
		batch.Profile.InitialStart, batch.Profile.InitialEnd = &span.Start, &span.End
		batch.Span = span
		batch.Gaps = []security.Gap{{Span: span, Kind: security.GapCalendar, Reason: "calendar does not confirm a closed US session"}}
	}
	return &batch
}

func (l legacyBars) tiingo(symbol string) feed.Source {
	options := l.options.Tiingo
	options.Credentials = func() (feed.Credentials, error) { return feed.Credentials{TiingoAPIKey: l.options.Key}, nil }
	options.IsVerifiedStock = func(req feed.Request) bool { return req.Market == security.MarketUS && req.Symbol == symbol }
	options.TradingSession = func(_ feed.Request, day time.Time) (bool, bool) { return l.options.Calendar.IsTradingDay(day) }
	return tiingo.New(options)
}

func (l legacyBars) backup(ctx context.Context, source feed.Source, p model.Profile, yahooMetadata feed.Metadata,
	symbol string, span security.Span, now, clock time.Time,
) foundationFetch[legacyObservation] {
	return tryFoundation(ctx, security.VendorTiingo, httpx.Once(), l.options.Sleep,
		func(ctx context.Context) (legacyObservation, []httpx.Attempt, error) {
			req := feedRequest(p.ID, symbol, span)
			result, err := source.Fetch(ctx, req)
			out := legacyObservation{result: result}
			kind, _ := httpx.Classify(err)
			if observedFoundationIdentity(req, result.Metadata) != nil || legacyIdentityConflict(&p, result.Metadata) ||
				legacyVenueConflict(yahooMetadata.Exchange, result.Metadata.Exchange) || kind == httpx.Parse && result.Metadata.Symbol == "" {
				out.conflict = true
				return out, result.Attempts, feed.Invalid("Tiingo metadata conflicts with verified identity")
			}
			if err == nil {
				out.old, err = tiingoLegacy(result, p.ID, span, now, clock)
			}
			return out, result.Attempts, err
		})
}

func tiingoLegacy(result feed.Result, id security.ID, span security.Span, now, clock time.Time) (BarRows, error) {
	zone, _ := security.Location(id.Market)
	if !result.SplitChainComplete || !result.Basis.Equal(feed.Date(clock.In(zone))) {
		return BarRows{}, feed.Invalid("Tiingo did not establish the split chain through the legacy price basis")
	}
	batch, err := normalizeFoundation(result, id, span, now, clock)
	if err != nil {
		return BarRows{}, err
	}
	chain, err := foundationSplitChain(result, span, result.Basis)
	if err != nil {
		return BarRows{}, err
	}
	adjusted, _, err := security.Adjust(batch.Bars, chain, security.ModeSplitOnly, batch.Profile.Currency)
	if err != nil {
		return BarRows{}, feed.Invalid(fmt.Sprintf("cannot form compatible Tiingo bars: %v", err))
	}
	factors := make(map[time.Time]security.Action, len(chain))
	for _, a := range chain {
		factors[a.ExDate] = a
	}
	quotes := make(map[time.Time]feed.Bar, len(result.Bars))
	for _, row := range result.Bars {
		quotes[row.Date] = row
	}
	var old BarRows
	for _, row := range adjusted {
		q := quotes[row.TradeDate]
		if q.AdjClose == nil || !q.AdjClose.RoundBank(6).IsPositive() {
			old.Skipped = append(old.Skipped, row.TradeDate)
			continue
		}
		factor := foundationOne
		if a, ok := factors[row.TradeDate]; ok {
			factor = a.SplitFactor.RoundBank(6)
		}
		if !factor.IsPositive() {
			return BarRows{}, feed.Invalid("split factor cannot be represented in legacy prices")
		}
		old.Rows = append(old.Rows, model.Bar{Date: row.TradeDate, Open: row.Open, High: row.High, Low: row.Low,
			Close: row.Close, Volume: row.Volume, AdjClose: q.AdjClose.RoundBank(6), SplitFactor: factor})
	}
	return old, nil
}
