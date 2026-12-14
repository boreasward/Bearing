package repository

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"sort"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/security"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
)

// ErrTransactionRequired is returned when StoreFoundation is called outside an active database transaction.
var ErrTransactionRequired = errors.New("StoreFoundation requires an active database transaction")

const gapReasonNotFetched = "not_fetched"

func inTransaction(tx *gorm.DB) bool {
	if tx == nil || tx.Statement == nil || tx.Statement.ConnPool == nil {
		return false
	}
	_, ok := tx.Statement.ConnPool.(gorm.TxCommitter)
	return ok
}

func dayUTC(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func dayPtrUTC(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	d := dayUTC(*t)
	return &d
}

// LoadProfile reads one md_securities row by canonical security_id. Returns (nil, nil) when the security has not been
// profiled yet so callers can distinguish first-time profiling from database errors.
func LoadProfile(conn *gorm.DB, id security.ID) (*model.Profile, error) {
	canonical, err := security.ParseID(id.String())
	if err != nil {
		return nil, err
	}
	var out *model.Profile
	err = each(conn, func(r *sql.Rows) error {
		var p model.Profile
		var vendors, checkpoint []byte
		if err := r.Scan(&p.ID.Market, &p.ID.AssetType, &p.ID.Code, &p.Exchange, &p.NameZH, &p.NameEN,
			&p.Currency, &p.LotSize, &p.Status, &p.ListedDate, &p.DelistedDate, &vendors,
			&p.InitialStart, &p.InitialEnd, &p.InitialStatus, &checkpoint, &p.Source, &p.FetchedAt); err != nil {
			return err
		}
		if err := json.Unmarshal(vendors, &p.VendorSymbols); err != nil {
			return fmt.Errorf("decode vendor_symbols for %s: %w", canonical, err)
		}
		if err := p.DecodeCheckpoint(checkpoint); err != nil {
			return fmt.Errorf("decode initial_gaps for %s: %w", canonical, err)
		}
		p.ListedDate, p.DelistedDate = dayPtrUTC(p.ListedDate), dayPtrUTC(p.DelistedDate)
		p.InitialStart, p.InitialEnd = dayPtrUTC(p.InitialStart), dayPtrUTC(p.InitialEnd)
		p.FetchedAt = p.FetchedAt.UTC()
		out = &p
		return nil
	}, `SELECT market, asset_type, code, exchange, name_zh, name_en, currency, lot_size, status,
	           listed_date, delisted_date, vendor_symbols, initial_start, initial_end, initial_status, initial_gaps,
	           source, fetched_at FROM md_securities WHERE security_id = ?`, canonical.String())
	return out, err
}

// LoadHistory reads the point-in-time raw daily bars and active corporate actions of id within span (inclusive) as
// known at cutoff. It filters fetched_at <= cutoff first, picks the highest revision per date, and drops inactive
// corporate actions only after selecting the latest revision per ex_date. Both slices are ordered ascending by date.
func LoadHistory(conn *gorm.DB, id security.ID, span security.Span, cutoff time.Time) ([]security.Bar, []security.Action, error) {
	canonical, err := security.ParseID(id.String())
	if err != nil {
		return nil, nil, err
	}
	if !span.Start.IsZero() && !span.End.IsZero() && dayUTC(span.End).Before(dayUTC(span.Start)) {
		return nil, nil, nil
	}
	bars, err := loadBarsAtCutoff(conn, canonical, span, cutoff.UTC())
	if err != nil {
		return nil, nil, err
	}
	actions, err := loadActionsAtCutoff(conn, canonical, span, cutoff.UTC())
	if err != nil {
		return nil, nil, err
	}
	return bars, actions, nil
}

func loadBarsAtCutoff(conn *gorm.DB, id security.ID, span security.Span, cutoff time.Time) ([]security.Bar, error) {
	query := `SELECT trade_date, open, high, low, close, prev_close, volume, turnover
	          FROM (
	            SELECT DISTINCT ON (trade_date)
	                   trade_date, open, high, low, close, prev_close, volume, turnover
	            FROM md_daily_bars
	            WHERE security_id = ? AND fetched_at <= ?`
	args := []any{id.String(), cutoff}
	if !span.Start.IsZero() {
		query += " AND trade_date >= ?"
		args = append(args, dayUTC(span.Start))
	}
	if !span.End.IsZero() {
		query += " AND trade_date <= ?"
		args = append(args, dayUTC(span.End))
	}
	query += ` ORDER BY trade_date, revision DESC
	          ) latest
	          ORDER BY trade_date ASC`

	var out []security.Bar
	err := each(conn, func(r *sql.Rows) error {
		var (
			tradeDate             time.Time
			open, high, low, clse decimal.Decimal
			prevClose, turnover   decimal.NullDecimal
			volume                int64
		)
		if err := r.Scan(&tradeDate, &open, &high, &low, &clse, &prevClose, &volume, &turnover); err != nil {
			return err
		}
		bar := security.Bar{
			TradeDate: dayUTC(tradeDate),
			Open:      open,
			High:      high,
			Low:       low,
			Close:     clse,
			Volume:    volume,
		}
		if prevClose.Valid {
			v := prevClose.Decimal
			bar.PrevClose = &v
		}
		if turnover.Valid {
			v := turnover.Decimal
			bar.Turnover = &v
		}
		out = append(out, bar)
		return nil
	}, query, args...)
	return out, err
}

// StoreFoundation atomically upserts the security profile & initial backfill progress, appends changed raw daily bar
// revisions, and applies corporate action revisions/reviews inside the caller's transaction. It takes the per-security
// transaction advisory lock before re-reading existing state.
func StoreFoundation(tx *gorm.DB, batch model.Batch) (model.Receipt, error) {
	id, err := lockFoundationSecurity(tx, batch.Profile.ID)
	if err != nil {
		return model.Receipt{}, err
	}
	return storeFoundationLocked(tx, id, batch)
}

func lockFoundationSecurity(tx *gorm.DB, id security.ID) (security.ID, error) {
	if !inTransaction(tx) {
		return security.ID{}, ErrTransactionRequired
	}
	id, err := security.ParseID(id.String())
	if err != nil {
		return security.ID{}, err
	}
	err = tx.Exec("SELECT pg_advisory_xact_lock(hashtext(?))", "md_security:"+id.String()).Error
	return id, err
}

func storeFoundationLocked(tx *gorm.DB, id security.ID, batch model.Batch) (model.Receipt, error) {
	var receipt model.Receipt
	fetchedAt := batch.FetchedAt
	if fetchedAt.IsZero() {
		fetchedAt = batch.Profile.FetchedAt
	}
	fetchedAt = fetchedAt.UTC()

	profileFetchedAt := batch.Profile.FetchedAt
	if profileFetchedAt.IsZero() {
		profileFetchedAt = fetchedAt
	}
	profileFetchedAt = profileFetchedAt.UTC()

	batchSource := batch.Source
	if batchSource == "" {
		batchSource = batch.Profile.Source
	}
	profileSource := batch.Profile.Source
	if profileSource == "" {
		profileSource = batchSource
	}

	existing, err := LoadProfile(tx, id)
	if err != nil {
		return receipt, err
	}

	incoming := batch.Profile
	incoming.ID = id
	incoming.Source = profileSource
	incoming.FetchedAt = profileFetchedAt
	incoming.ListedDate = dayPtrUTC(incoming.ListedDate)
	incoming.DelistedDate = dayPtrUTC(incoming.DelistedDate)
	incoming.InitialStart = dayPtrUTC(incoming.InitialStart)
	incoming.InitialEnd = dayPtrUTC(incoming.InitialEnd)
	if batch.PreserveProfile && existing != nil {
		incoming = model.Profile{ID: id, Progress: incoming.Progress, FetchedAt: existing.FetchedAt}
	}

	merged, profileChanged := mergeProfile(existing, incoming, batch)
	existingWatermarks := merged.CoverageWatermarks
	if existing == nil {
		if err := insertProfile(tx, merged); err != nil {
			return receipt, err
		}
		receipt.Profiles = 1
	}

	barsWritten, err := storeFoundationBars(tx, id, batch.Bars, batchSource, fetchedAt, existingWatermarks)
	if err != nil {
		return receipt, err
	}
	receipt.Bars = barsWritten

	existingReviews, existingObservations := merged.ActionReviews, merged.ActionObservations
	actionsWritten, err := storeFoundationActions(tx, &merged, batch, batchSource, fetchedAt)
	if err != nil {
		return receipt, err
	}
	receipt.Actions = actionsWritten

	merged.CoverageWatermarks = advanceWatermarks(merged.CoverageWatermarks, id.AssetType, batch, fetchedAt)
	checkpointChanged := !watermarksEqual(existingWatermarks, merged.CoverageWatermarks) ||
		!reflect.DeepEqual(existingReviews, merged.ActionReviews) || !reflect.DeepEqual(existingObservations, merged.ActionObservations)

	if existing == nil {
		if checkpointChanged {
			if err := updateProfileCheckpoint(tx, merged); err != nil {
				return receipt, err
			}
		}
	} else if profileChanged || checkpointChanged {
		if err := updateProfile(tx, merged); err != nil {
			return receipt, err
		}
		receipt.Profiles = 1
	}

	receipt.Progress = merged.Progress
	return receipt, nil
}

func mergeProfile(existing *model.Profile, incoming model.Profile, batch model.Batch) (model.Profile, bool) {
	if existing == nil {
		p := incoming
		if p.Exchange == "" && p.ID.Market == security.MarketUS && p.ID.AssetType == security.AssetStock {
			p.Exchange = "US"
		}
		if p.Status == "" {
			p.Status = "unknown"
		}
		if p.VendorSymbols == nil {
			p.VendorSymbols = map[string]string{}
		} else {
			p.VendorSymbols = maps.Clone(p.VendorSymbols)
		}
		p.ActionReviews = nil
		p.ActionObservations = nil
		p.CoverageWatermarks = nil
		var seedGaps []security.Gap
		if p.InitialStart != nil && p.InitialEnd != nil && !p.InitialEnd.Before(*p.InitialStart) {
			w := security.Span{Start: *p.InitialStart, End: *p.InitialEnd}
			seedGaps = append(seedGaps, security.Gap{Span: w, Kind: security.GapBars, Reason: gapReasonNotFetched})
			if p.ID.AssetType == security.AssetStock {
				seedGaps = append(seedGaps, security.Gap{Span: w, Kind: security.GapActions, Reason: gapReasonNotFetched})
			}
		}
		p.Progress = advanceProgress(p.Progress, seedGaps, p.ID.AssetType, p.ListedDate, batch)
		return p, true
	}

	merged := *existing
	merged.VendorSymbols = maps.Clone(existing.VendorSymbols)
	if merged.VendorSymbols == nil {
		merged.VendorSymbols = map[string]string{}
	}
	older := incoming.FetchedAt.Before(existing.FetchedAt)

	if incoming.Exchange != "" && (merged.Exchange == "" || !older) {
		merged.Exchange = incoming.Exchange
	}
	if incoming.Currency != "" && (merged.Currency == "" || !older) {
		merged.Currency = incoming.Currency
	}
	if incoming.NameZH != nil && *incoming.NameZH != "" && (merged.NameZH == nil || *merged.NameZH == "" || !older) {
		v := *incoming.NameZH
		merged.NameZH = &v
	}
	if incoming.NameEN != nil && *incoming.NameEN != "" && (merged.NameEN == nil || *merged.NameEN == "" || !older) {
		v := *incoming.NameEN
		merged.NameEN = &v
	}
	if incoming.LotSize != nil && *incoming.LotSize > 0 && (merged.LotSize == nil || !older) {
		v := *incoming.LotSize
		merged.LotSize = &v
	}
	if incoming.ListedDate != nil && (merged.ListedDate == nil || !older) {
		d := dayUTC(*incoming.ListedDate)
		merged.ListedDate = &d
	}
	if incoming.DelistedDate != nil && (merged.DelistedDate == nil || !older) {
		d := dayUTC(*incoming.DelistedDate)
		merged.DelistedDate = &d
	}
	if incoming.Status != "" && incoming.Status != "unknown" {
		if merged.Status == "" || merged.Status == "unknown" || !older {
			merged.Status = incoming.Status
		}
	}
	for k, v := range incoming.VendorSymbols {
		if v == "" {
			continue
		}
		cur, exists := merged.VendorSymbols[k]
		if !exists || cur == "" || !older {
			merged.VendorSymbols[k] = v
		}
	}
	if incoming.FetchedAt.After(existing.FetchedAt) {
		merged.FetchedAt = incoming.FetchedAt
		if incoming.Source != "" {
			merged.Source = incoming.Source
		}
	}

	// Once set, the initial window [InitialStart, InitialEnd] stays fixed. A batch planned against a pending calendar
	// request adopts the window and retires that request; a pending gap over a different span (stored by a concurrent
	// request or a later profile refresh) appeared after the plan was made and must stay retryable.
	existingGaps := existing.InitialGaps
	if merged.InitialStart == nil && merged.InitialEnd == nil && incoming.InitialStart != nil && incoming.InitialEnd != nil {
		merged.InitialStart = incoming.InitialStart
		merged.InitialEnd = incoming.InitialEnd
		if !merged.InitialEnd.Before(*merged.InitialStart) {
			w := security.Span{Start: *merged.InitialStart, End: *merged.InitialEnd}
			planned := batch.PlannedPending
			if len(planned) == 0 {
				planned = incoming.InitialGaps // batches without the new field planned against what they carry
			}
			// The planned pending calendar request is now represented by the fixed window; a pending gap over a
			// different span appeared in the meantime and stays retryable.
			kept := existingGaps[:0:0]
			for _, g := range existingGaps {
				if g.Kind != security.GapCalendar || !spanPlannedPending(g.Span, planned) {
					kept = append(kept, g)
				}
			}
			existingGaps = kept
			existingGaps = append(existingGaps, security.Gap{Span: w, Kind: security.GapBars, Reason: gapReasonNotFetched})
			if merged.ID.AssetType == security.AssetStock {
				existingGaps = append(existingGaps, security.Gap{Span: w, Kind: security.GapActions, Reason: gapReasonNotFetched})
			}
		}
	}
	merged.Progress = advanceProgress(merged.Progress, existingGaps, merged.ID.AssetType, merged.ListedDate, batch)

	return merged, !profilesEqual(*existing, merged)
}

func profilesEqual(a, b model.Profile) bool {
	return a.ID == b.ID &&
		a.Exchange == b.Exchange &&
		strPtrEqual(a.NameZH, b.NameZH) &&
		strPtrEqual(a.NameEN, b.NameEN) &&
		a.Currency == b.Currency &&
		intPtrEqual(a.LotSize, b.LotSize) &&
		a.Status == b.Status &&
		timePtrEqual(a.ListedDate, b.ListedDate) &&
		timePtrEqual(a.DelistedDate, b.DelistedDate) &&
		maps.Equal(a.VendorSymbols, b.VendorSymbols) &&
		timePtrEqual(a.InitialStart, b.InitialStart) &&
		timePtrEqual(a.InitialEnd, b.InitialEnd) &&
		a.InitialStatus == b.InitialStatus &&
		reflect.DeepEqual(a.InitialGaps, b.InitialGaps) &&
		a.Source == b.Source &&
		a.FetchedAt.Equal(b.FetchedAt)
}

func strPtrEqual(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func intPtrEqual(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func timePtrEqual(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

// spanPlannedPending reports whether the stored pending span equals one the batch planned against on its unlocked
// snapshot; only such a span may be retired when the batch adopts the fixed window.
func spanPlannedPending(s security.Span, planned []security.Gap) bool {
	for _, p := range planned {
		if validSpan(p.Span) && p.Span.Start.Equal(s.Start) && p.Span.End.Equal(s.End) {
			return true
		}
	}
	return false
}

func advanceProgress(progress model.Progress, existingGaps []security.Gap, assetType string, listed *time.Time, batch model.Batch) model.Progress {
	if progress.InitialStart == nil || progress.InitialEnd == nil || progress.InitialEnd.Before(*progress.InitialStart) {
		// Before E is known there is no fixed window to clip against. Retain
		// the first calendar request under the security lock, including on replay.
		pending := model.Progress{InitialStatus: "pending"}
		for _, gaps := range [][]security.Gap{existingGaps, batch.Profile.InitialGaps} {
			for _, gap := range gaps {
				if gap.Kind == security.GapCalendar && validSpan(gap.Span) {
					pending.InitialGaps = []security.Gap{gap}
					return pending
				}
			}
		}
		return pending
	}
	w := security.Span{Start: *progress.InitialStart, End: *progress.InitialEnd}
	// A verified listing date can excuse the pre-listing range in the fixed checkpoint without adding coverage watermarks.
	if listed != nil && listed.After(w.Start) {
		w.Start = *listed
	}
	if w.End.Before(w.Start) {
		progress.InitialGaps, progress.InitialStatus = nil, "complete"
		return progress
	}
	span := batch.Span

	var barGaps, actionGaps, pagination, outsideCalendar []security.Gap
	for _, g := range existingGaps {
		if g.Kind == security.GapCalendar && validSpan(g.Span) {
			clipped, ok := clipSpan(g.Span, w)
			if !ok || !clipped.Start.Equal(dayUTC(g.Span.Start)) || !clipped.End.Equal(dayUTC(g.Span.End)) {
				// A pending calendar request reaching outside the window is not window coverage (for example a concurrent
				// request that appeared while this batch was in flight): keep it verbatim for a later retry.
				outsideCalendar = append(outsideCalendar, g)
				continue
			}
		}
		clipped, ok := clipSpan(g.Span, w)
		if !ok {
			continue
		}
		cg := security.Gap{Span: clipped, Kind: g.Kind, Reason: g.Reason}
		switch g.Kind {
		case security.GapBars, security.GapCalendar:
			barGaps = append(barGaps, cg)
		case security.GapPagination:
			pagination = append(pagination, cg)
		case security.GapActions:
			if assetType == security.AssetStock {
				actionGaps = append(actionGaps, cg)
			}
		}
	}

	if !span.Start.IsZero() && !span.End.IsZero() && !dayUTC(span.End).Before(dayUTC(span.Start)) {
		if q, ok := clipSpan(security.Span{Start: dayUTC(span.Start), End: dayUTC(span.End)}, w); ok {
			var reportedBarGaps, reportedActionGaps, reportedPagination []security.Gap
			for _, g := range batch.Gaps {
				clipped, ok := clipSpan(g.Span, q)
				if !ok {
					continue
				}
				cg := security.Gap{Span: clipped, Kind: g.Kind, Reason: g.Reason}
				switch g.Kind {
				case security.GapBars, security.GapCalendar:
					reportedBarGaps = append(reportedBarGaps, cg)
				case security.GapPagination:
					reportedPagination = append(reportedPagination, cg)
				case security.GapActions:
					if assetType == security.AssetStock {
						reportedActionGaps = append(reportedActionGaps, cg)
					}
				}
			}

			// Pagination is separate evidence. A truncated response cannot reopen dates already proven by an earlier query.
			if batch.BarsComplete {
				completePages := subtractSpans([]security.Span{q}, append(gapSpans(reportedPagination), gapSpans(reportedBarGaps)...))
				pagination = subtractFromGaps(pagination, completePages)
			}
			openPriceRanges := security.MergeSpans(append(gapSpans(barGaps), gapSpans(pagination)...))
			for _, gap := range reportedPagination {
				for _, pending := range openPriceRanges {
					if clipped, ok := clipSpan(gap.Span, pending); ok {
						pagination = append(pagination, security.Gap{Span: clipped, Kind: gap.Kind, Reason: gap.Reason})
					}
				}
			}
			// Bars & calendar: prove Q minus reportedBarGaps, never un-proving already proven days.
			if batch.BarsComplete || len(batch.Bars) > 0 {
				proven := subtractSpans([]security.Span{q}, gapSpans(reportedBarGaps))
				barGaps = subtractFromGaps(barGaps, proven)
			}
			barGaps = refineNotFetchedGaps(barGaps, reportedBarGaps)

			// Actions (stocks only): only ActionsComplete proves Q minus reportedActionGaps.
			if assetType == security.AssetStock {
				if batch.ActionsComplete {
					reportedActionSpans := gapSpans(reportedActionGaps)
					provenActionSpans := subtractSpans([]security.Span{q}, reportedActionSpans)
					actionGaps = subtractFromGaps(actionGaps, provenActionSpans)
				}
				actionGaps = refineNotFetchedGaps(actionGaps, reportedActionGaps)
			}
		}
	}

	combined := security.MergeGaps(append(append(append(barGaps, actionGaps...), pagination...), outsideCalendar...))
	progress.InitialStatus = "complete"
	if len(combined) > 0 {
		progress.InitialStatus = "partial"
		if spansCover(gapSpans(barGaps), w) {
			progress.InitialStatus = "pending"
		}
	}
	progress.InitialGaps = combined
	return progress
}

func clipSpan(s, bound security.Span) (security.Span, bool) {
	start, end := dayUTC(s.Start), dayUTC(s.End)
	if end.Before(start) {
		return security.Span{}, false
	}
	if start.Before(bound.Start) {
		start = bound.Start
	}
	if end.After(bound.End) {
		end = bound.End
	}
	if end.Before(start) {
		return security.Span{}, false
	}
	return security.Span{Start: start, End: end}, true
}

func gapSpans(gaps []security.Gap) []security.Span {
	if len(gaps) == 0 {
		return nil
	}
	spans := make([]security.Span, 0, len(gaps))
	for _, g := range gaps {
		spans = append(spans, g.Span)
	}
	return security.MergeSpans(spans)
}

// subtractSpans returns all days in base that are not covered by any span in minus.
func subtractSpans(base, minus []security.Span) []security.Span {
	mergedBase := security.MergeSpans(base)
	mergedMinus := security.MergeSpans(minus)
	if len(mergedBase) == 0 || len(mergedMinus) == 0 {
		return mergedBase
	}
	var out []security.Span
	for _, b := range mergedBase {
		curStart := b.Start
		for _, m := range mergedMinus {
			if m.End.Before(curStart) {
				continue
			}
			if m.Start.After(b.End) {
				break
			}
			if m.Start.After(curStart) {
				out = append(out, security.Span{Start: curStart, End: m.Start.AddDate(0, 0, -1)})
			}
			next := m.End.AddDate(0, 0, 1)
			if next.After(curStart) {
				curStart = next
			}
			if curStart.After(b.End) {
				break
			}
		}
		if !curStart.After(b.End) {
			out = append(out, security.Span{Start: curStart, End: b.End})
		}
	}
	return security.MergeSpans(out)
}

func subtractFromGaps(gaps []security.Gap, proven []security.Span) []security.Gap {
	if len(gaps) == 0 || len(proven) == 0 {
		return gaps
	}
	var out []security.Gap
	for _, g := range gaps {
		for _, rem := range subtractSpans([]security.Span{g.Span}, proven) {
			out = append(out, security.Gap{Span: rem, Kind: g.Kind, Reason: g.Reason})
		}
	}
	return security.MergeGaps(out)
}

// refineNotFetchedGaps replaces generic "not_fetched" gaps with more specific reported gaps ONLY on days that are still
// un-proven (never introducing gaps on already-proven days).
func refineNotFetchedGaps(existing, reported []security.Gap) []security.Gap {
	if len(existing) == 0 || len(reported) == 0 {
		return existing
	}
	var out []security.Gap
	for _, eg := range existing {
		if eg.Reason != gapReasonNotFetched {
			out = append(out, eg)
			continue
		}
		var refinedSpans []security.Span
		for _, rg := range reported {
			if ov, ok := clipSpan(eg.Span, rg.Span); ok {
				out = append(out, security.Gap{Span: ov, Kind: rg.Kind, Reason: rg.Reason})
				refinedSpans = append(refinedSpans, ov)
			}
		}
		for _, rem := range subtractSpans([]security.Span{eg.Span}, refinedSpans) {
			out = append(out, security.Gap{Span: rem, Kind: eg.Kind, Reason: eg.Reason})
		}
	}
	return security.MergeGaps(out)
}

func spansCover(spans []security.Span, target security.Span) bool {
	merged := security.MergeSpans(spans)
	return len(merged) == 1 && !merged[0].Start.After(target.Start) && !merged[0].End.Before(target.End)
}

func encodeProfileJSON(p model.Profile) (vendors, checkpoint string, err error) {
	vendorsRaw, err := json.Marshal(p.VendorSymbols)
	if err != nil {
		return "", "", err
	}
	checkpointRaw, err := p.EncodeCheckpoint()
	if err != nil {
		return "", "", err
	}
	return string(vendorsRaw), string(checkpointRaw), nil
}

func insertProfile(tx *gorm.DB, p model.Profile) error {
	vendorsJSON, gapsJSON, err := encodeProfileJSON(p)
	if err != nil {
		return err
	}
	return tx.Exec(`INSERT INTO md_securities (
		security_id, market, asset_type, code, exchange,
		name_zh, name_en, currency, lot_size, status,
		listed_date, delisted_date, vendor_symbols,
		initial_start, initial_end, initial_status, initial_gaps,
		source, fetched_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?::jsonb, ?, ?, ?, ?::jsonb, ?, ?)`,
		p.ID.String(), p.ID.Market, p.ID.AssetType, p.ID.Code, p.Exchange,
		p.NameZH, p.NameEN, p.Currency, p.LotSize, p.Status,
		p.ListedDate, p.DelistedDate, vendorsJSON,
		p.InitialStart, p.InitialEnd, p.InitialStatus, gapsJSON,
		p.Source, p.FetchedAt,
	).Error
}

func updateProfile(tx *gorm.DB, p model.Profile) error {
	vendorsJSON, gapsJSON, err := encodeProfileJSON(p)
	if err != nil {
		return err
	}
	return tx.Exec(`UPDATE md_securities
	SET exchange = ?, name_zh = ?, name_en = ?, currency = ?, lot_size = ?, status = ?,
	    listed_date = ?, delisted_date = ?, vendor_symbols = ?::jsonb,
	    initial_start = ?, initial_end = ?, initial_status = ?, initial_gaps = ?::jsonb,
	    source = ?, fetched_at = ?, updated_at = clock_timestamp()
	WHERE security_id = ?`,
		p.Exchange, p.NameZH, p.NameEN, p.Currency, p.LotSize, p.Status,
		p.ListedDate, p.DelistedDate, vendorsJSON,
		p.InitialStart, p.InitialEnd, p.InitialStatus, gapsJSON,
		p.Source, p.FetchedAt, p.ID.String(),
	).Error
}

func updateProfileCheckpoint(tx *gorm.DB, p model.Profile) error {
	gapsJSON, err := p.EncodeCheckpoint()
	if err != nil {
		return err
	}
	return tx.Exec(`UPDATE md_securities
	SET initial_gaps = ?::jsonb, updated_at = clock_timestamp()
	WHERE security_id = ?`, string(gapsJSON), p.ID.String()).Error
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func watermarkAt(watermarks []model.CoverageWatermark, kind string, date time.Time) time.Time {
	var best time.Time
	for _, w := range watermarks {
		if w.Kind == kind && containsDay(w.Span, date) && w.ConfirmedAt.After(best) {
			best = w.ConfirmedAt
		}
	}
	return best
}

func advanceWatermarks(existing []model.CoverageWatermark, assetType string, batch model.Batch, fetchedAt time.Time) []model.CoverageWatermark {
	if fetchedAt.IsZero() {
		return compactWatermarks(existing)
	}
	out := mergeCoverageWatermarks(existing, security.GapBars, confirmedBarSpans(batch), fetchedAt)
	out = mergeCoverageWatermarks(out, security.GapActions, confirmedActionSpans(assetType, batch), fetchedAt)
	return out
}

func confirmedBarSpans(batch model.Batch) []security.Span {
	var spans []security.Span
	for _, b := range batch.Bars {
		d := dayUTC(b.TradeDate)
		spans = append(spans, security.Span{Start: d, End: d})
	}
	span := security.Span{Start: dayUTC(batch.Span.Start), End: dayUTC(batch.Span.End)}
	if validSpan(span) && (batch.BarsComplete || len(batch.Bars) > 0) {
		var reported []security.Span
		for _, g := range batch.Gaps {
			if g.Kind == security.GapBars || g.Kind == security.GapCalendar {
				if clipped, ok := clipSpan(g.Span, span); ok {
					reported = append(reported, clipped)
				}
			}
		}
		spans = append(spans, subtractSpans([]security.Span{span}, reported)...)
	}
	return security.MergeSpans(spans)
}

func confirmedActionSpans(assetType string, batch model.Batch) []security.Span {
	if assetType == security.AssetIndex || batch.IsBackup || !batch.ActionsComplete {
		return nil
	}
	actionGaps := actionGapSpans(batch.Gaps)
	span := security.Span{Start: dayUTC(batch.Span.Start), End: dayUTC(batch.Span.End)}
	if validSpan(span) {
		return subtractSpans([]security.Span{span}, actionGaps)
	}
	var spans []security.Span
	for _, a := range batch.Actions {
		d := dayUTC(a.ExDate)
		if !dateInSpans(d, actionGaps) {
			spans = append(spans, security.Span{Start: d, End: d})
		}
	}
	return security.MergeSpans(spans)
}

func mergeCoverageWatermarks(existing []model.CoverageWatermark, kind string, covered []security.Span, confirmedAt time.Time) []model.CoverageWatermark {
	covered = security.MergeSpans(covered)
	if len(covered) == 0 || confirmedAt.IsZero() {
		return compactWatermarks(existing)
	}
	var other, same []model.CoverageWatermark
	for _, w := range existing {
		if w.Kind == kind {
			same = append(same, w)
		} else {
			other = append(other, w)
		}
	}
	for _, span := range covered {
		same = applyWatermarkSpan(same, kind, span, confirmedAt)
	}
	return compactWatermarks(append(other, same...))
}

func applyWatermarkSpan(segs []model.CoverageWatermark, kind string, span security.Span, confirmedAt time.Time) []model.CoverageWatermark {
	var next []model.CoverageWatermark
	remaining := []security.Span{span}
	for _, seg := range segs {
		ov, ok := clipSpan(seg.Span, span)
		if !ok {
			next = append(next, seg)
			continue
		}
		if !confirmedAt.After(seg.ConfirmedAt) {
			next = append(next, seg)
			remaining = subtractSpans(remaining, []security.Span{ov})
			continue
		}
		for _, piece := range subtractSpans([]security.Span{seg.Span}, []security.Span{ov}) {
			next = append(next, model.CoverageWatermark{Kind: kind, Span: piece, ConfirmedAt: seg.ConfirmedAt})
		}
	}
	for _, piece := range remaining {
		next = append(next, model.CoverageWatermark{Kind: kind, Span: piece, ConfirmedAt: confirmedAt})
	}
	return next
}

func compactWatermarks(watermarks []model.CoverageWatermark) []model.CoverageWatermark {
	if len(watermarks) == 0 {
		return nil
	}
	sorted := make([]model.CoverageWatermark, 0, len(watermarks))
	for _, w := range watermarks {
		if w.Span.Start.IsZero() || w.Span.End.IsZero() || w.Span.End.Before(w.Span.Start) || w.ConfirmedAt.IsZero() {
			continue
		}
		sorted = append(sorted, model.CoverageWatermark{
			Kind:        w.Kind,
			Span:        security.Span{Start: dayUTC(w.Span.Start), End: dayUTC(w.Span.End)},
			ConfirmedAt: w.ConfirmedAt.UTC(),
		})
	}
	sort.Slice(sorted, func(i, j int) bool {
		a, b := sorted[i], sorted[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if !a.Span.Start.Equal(b.Span.Start) {
			return a.Span.Start.Before(b.Span.Start)
		}
		return a.Span.End.Before(b.Span.End)
	})
	var out []model.CoverageWatermark
	for _, w := range sorted {
		if n := len(out); n > 0 && out[n-1].Kind == w.Kind && out[n-1].ConfirmedAt.Equal(w.ConfirmedAt) &&
			!w.Span.Start.After(out[n-1].Span.End.AddDate(0, 0, 1)) {
			if w.Span.End.After(out[n-1].Span.End) {
				out[n-1].Span.End = w.Span.End
			}
			continue
		}
		out = append(out, w)
	}
	return out
}

func watermarksEqual(a, b []model.CoverageWatermark) bool {
	ca, cb := compactWatermarks(a), compactWatermarks(b)
	if len(ca) != len(cb) {
		return false
	}
	for i := range ca {
		if ca[i].Kind != cb[i].Kind || !ca[i].Span.Start.Equal(cb[i].Span.Start) ||
			!ca[i].Span.End.Equal(cb[i].Span.End) || !ca[i].ConfirmedAt.Equal(cb[i].ConfirmedAt) {
			return false
		}
	}
	return true
}

type storedBar struct {
	bar       security.Bar
	revision  int
	fetchedAt time.Time
}

func loadLatestBars(tx *gorm.DB, id security.ID, bars []security.Bar) (map[string]storedBar, error) {
	dates := make(textArray, 0, len(bars))
	seenDate := map[string]bool{}
	for _, b := range bars {
		ds := dayUTC(b.TradeDate).Format(time.DateOnly)
		if !seenDate[ds] {
			seenDate[ds] = true
			dates = append(dates, ds)
		}
	}
	latestByDate := map[string]storedBar{}
	err := each(tx, func(r *sql.Rows) error {
		var (
			tradeDate             time.Time
			open, high, low, clse decimal.Decimal
			prevClose, turnover   decimal.NullDecimal
			volume                int64
			revision              int
			barFetchedAt          time.Time
		)
		if err := r.Scan(&tradeDate, &open, &high, &low, &clse, &prevClose, &volume, &turnover, &revision, &barFetchedAt); err != nil {
			return err
		}
		sb := storedBar{
			bar: security.Bar{
				TradeDate: dayUTC(tradeDate),
				Open:      open,
				High:      high,
				Low:       low,
				Close:     clse,
				Volume:    volume,
			},
			revision:  revision,
			fetchedAt: barFetchedAt.UTC(),
		}
		if prevClose.Valid {
			v := prevClose.Decimal
			sb.bar.PrevClose = &v
		}
		if turnover.Valid {
			v := turnover.Decimal
			sb.bar.Turnover = &v
		}
		latestByDate[sb.bar.TradeDate.Format(time.DateOnly)] = sb
		return nil
	}, `SELECT DISTINCT ON (trade_date)
	           trade_date, open, high, low, close, prev_close, volume, turnover, revision, fetched_at
	    FROM md_daily_bars
	    WHERE security_id = ? AND trade_date = ANY(?::date[])
	    ORDER BY trade_date, revision DESC`, id.String(), dates)
	return latestByDate, err
}

func mergeBarForStorage(latest storedBar, incoming security.Bar, fetchedAt, confirmedAt time.Time) (security.Bar, time.Time) {
	if fetchedAt.Before(confirmedAt) {
		// Delayed fetch: preserve already-confirmed OHLCV, fill only absent optional fields, and never backdate the
		// synthesized row earlier than either the delayed fill or the latest stored revision.
		merged := latest.bar
		if merged.PrevClose == nil {
			merged.PrevClose = incoming.PrevClose
		}
		if merged.Turnover == nil {
			merged.Turnover = incoming.Turnover
		}
		return merged, maxTime(fetchedAt, latest.fetchedAt)
	}
	candidate := incoming
	candidate.TradeDate = latest.bar.TradeDate
	if candidate.PrevClose == nil {
		candidate.PrevClose = latest.bar.PrevClose
	}
	if candidate.Turnover == nil {
		candidate.Turnover = latest.bar.Turnover
	}
	return candidate, fetchedAt
}

func storeFoundationBars(tx *gorm.DB, id security.ID, bars []security.Bar, source string, fetchedAt time.Time, watermarks []model.CoverageWatermark) (int, error) {
	if len(bars) == 0 {
		return 0, nil
	}
	latestByDate, err := loadLatestBars(tx, id, bars)
	if err != nil {
		return 0, err
	}

	// Process bars in deterministic date order.
	ordered := make([]security.Bar, len(bars))
	copy(ordered, bars)
	sort.SliceStable(ordered, func(i, j int) bool {
		return dayUTC(ordered[i].TradeDate).Before(dayUTC(ordered[j].TradeDate))
	})

	written := 0
	for _, incoming := range ordered {
		td := dayUTC(incoming.TradeDate)
		key := td.Format(time.DateOnly)
		latest, exists := latestByDate[key]
		if exists {
			confirmedAt := maxTime(latest.fetchedAt, watermarkAt(watermarks, security.GapBars, td))
			candidate, writeTime := mergeBarForStorage(latest, incoming, fetchedAt, confirmedAt)
			if sameFoundationBar(latest.bar, candidate) {
				continue
			}
			nextRev := latest.revision + 1
			if err := insertFoundationBar(tx, id, candidate, nextRev, source, writeTime); err != nil {
				return written, err
			}
			latestByDate[key] = storedBar{bar: candidate, revision: nextRev, fetchedAt: writeTime}
			written++
			continue
		}

		candidate := incoming
		candidate.TradeDate = td
		if err := insertFoundationBar(tx, id, candidate, 1, source, fetchedAt); err != nil {
			return written, err
		}
		latestByDate[key] = storedBar{bar: candidate, revision: 1, fetchedAt: fetchedAt}
		written++
	}
	return written, nil
}

func sameFoundationBar(a, b security.Bar) bool {
	same6 := func(x, y decimal.Decimal) bool { return x.Round(6).Equal(y.Round(6)) }
	return same6(a.Open, b.Open) &&
		same6(a.High, b.High) &&
		same6(a.Low, b.Low) &&
		same6(a.Close, b.Close) &&
		a.Volume == b.Volume &&
		decimalPtrEqual(a.PrevClose, b.PrevClose, 6) &&
		decimalPtrEqual(a.Turnover, b.Turnover, 4)
}

func decimalPtrEqual(a, b *decimal.Decimal, places int32) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Round(places).Equal(b.Round(places))
}

func insertFoundationBar(tx *gorm.DB, id security.ID, b security.Bar, revision int, source string, fetchedAt time.Time) error {
	return tx.Exec(`INSERT INTO md_daily_bars (
		security_id, trade_date, open, high, low, close, prev_close, volume, turnover,
		revision, source, fetched_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id.String(), b.TradeDate, b.Open, b.High, b.Low, b.Close, b.PrevClose, b.Volume, b.Turnover,
		revision, source, fetchedAt,
	).Error
}
