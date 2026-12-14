package repository

import (
	"database/sql"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/security"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
)

const (
	actionColumns       = "ex_date, split_factor, cash_dividend, dividend_currency, rights_ratio, rights_price, active"
	dateShiftWindowDays = 14
)

var decimalOne = decimal.NewFromInt(1)

type storedAction struct {
	security.Action
	rawNote   string
	revision  int
	source    string
	fetchedAt time.Time
}

func scanAction(r *sql.Rows, action *security.Action, extra ...any) error {
	var currency *string
	fields := []any{&action.ExDate, &action.SplitFactor, &action.CashDividend, &currency,
		&action.RightsRatio, &action.RightsPrice, &action.Active}
	if err := r.Scan(append(fields, extra...)...); err != nil {
		return err
	}
	if currency != nil {
		action.DividendCurrency = *currency
	}
	action.ExDate = dayUTC(action.ExDate)
	return nil
}

func loadActionsAtCutoff(conn *gorm.DB, id security.ID, span security.Span, cutoff time.Time) ([]security.Action, error) {
	query := `SELECT ` + actionColumns + ` FROM (
		SELECT DISTINCT ON (ex_date) ` + actionColumns + `
		FROM md_corporate_actions WHERE security_id = ? AND fetched_at <= ?`
	args := []any{id.String(), cutoff}
	if !span.Start.IsZero() {
		query += " AND ex_date >= ?"
		args = append(args, dayUTC(span.Start))
	}
	if !span.End.IsZero() {
		query += " AND ex_date <= ?"
		args = append(args, dayUTC(span.End))
	}
	query += " ORDER BY ex_date, revision DESC) latest WHERE active ORDER BY ex_date"

	var out []security.Action
	err := each(conn, func(r *sql.Rows) error {
		var action security.Action
		if err := scanAction(r, &action); err != nil {
			return err
		}
		out = append(out, action)
		return nil
	}, query, args...)
	return out, err
}

func loadLatestActions(tx *gorm.DB, id security.ID) (map[time.Time]storedAction, error) {
	out := map[time.Time]storedAction{}
	err := each(tx, func(r *sql.Rows) error {
		var action storedAction
		var rawNote *string
		if err := scanAction(r, &action.Action, &rawNote, &action.revision, &action.source, &action.fetchedAt); err != nil {
			return err
		}
		if rawNote != nil {
			action.rawNote = *rawNote
		}
		action.fetchedAt = action.fetchedAt.UTC()
		out[action.ExDate] = action
		return nil
	}, `SELECT DISTINCT ON (ex_date) `+actionColumns+`, raw_note, revision, source, fetched_at
		FROM md_corporate_actions WHERE security_id = ? ORDER BY ex_date, revision DESC`, id.String())
	return out, err
}

func actionGapSpans(gaps []security.Gap) []security.Span {
	var out []security.Span
	for _, g := range gaps {
		if g.Kind == security.GapActions {
			out = append(out, g.Span)
		}
	}
	return security.MergeSpans(out)
}

func dateInSpans(d time.Time, spans []security.Span) bool {
	return slices.ContainsFunc(spans, func(s security.Span) bool { return containsDay(s, d) })
}

func storeFoundationActions(tx *gorm.DB, id security.ID, existingReviews []model.ActionReview,
	batch model.Batch, source string, fetchedAt time.Time, watermarks []model.CoverageWatermark,
) (int, []model.ActionReview, bool, error) {
	if id.AssetType == security.AssetIndex || (batch.IsBackup && !batch.ActionsComplete) {
		return 0, existingReviews, false, nil
	}
	span := security.Span{Start: dayUTC(batch.Span.Start), End: dayUTC(batch.Span.End)}
	checkMissing := !batch.IsBackup && batch.ActionsComplete && validSpan(span)
	if len(batch.Actions) == 0 && !checkMissing {
		return 0, existingReviews, false, nil
	}

	latest, err := loadLatestActions(tx, id)
	if err != nil {
		return 0, nil, false, err
	}
	beforeBatch := maps.Clone(latest)
	reviews := make(map[time.Time]model.ActionReview, len(existingReviews))
	for _, review := range existingReviews {
		review.ExDate = dayUTC(review.ExDate)
		reviews[review.ExDate] = review
	}
	actionGaps := actionGapSpans(batch.Gaps)

	ordered := slices.Clone(batch.Actions)
	slices.SortStableFunc(ordered, func(a, b security.Action) int {
		return dayUTC(a.ExDate).Compare(dayUTC(b.ExDate))
	})

	present := make(map[time.Time]security.Action, len(ordered))
	written := 0
	for _, incoming := range ordered {
		n, err := applyIncomingAction(tx, id, incoming, batch, span, actionGaps, source, fetchedAt, watermarks, beforeBatch, latest, present, reviews)
		if err != nil {
			return 0, nil, false, err
		}
		written += n
	}

	if checkMissing {
		withdrawn, err := reviewMissingActions(tx, id, batch, span, actionGaps, source, fetchedAt, watermarks, beforeBatch, latest, present, reviews)
		if err != nil {
			return 0, nil, false, err
		}
		written += withdrawn
	}

	var updated []model.ActionReview
	for _, review := range reviews {
		updated = append(updated, review)
	}
	slices.SortFunc(updated, func(a, b model.ActionReview) int { return a.ExDate.Compare(b.ExDate) })
	return written, updated, !reflect.DeepEqual(existingReviews, updated), nil
}

func applyIncomingAction(
	tx *gorm.DB, id security.ID, incoming security.Action, batch model.Batch,
	span security.Span, actionGaps []security.Span, source string, fetchedAt time.Time,
	watermarks []model.CoverageWatermark, beforeBatch, latest map[time.Time]storedAction,
	present map[time.Time]security.Action, reviews map[time.Time]model.ActionReview,
) (int, error) {
	incoming.ExDate = dayUTC(incoming.ExDate)
	date := incoming.ExDate
	if validSpan(span) && !containsDay(span, date) {
		return 0, nil
	}
	if incoming.Active && isNoOpAction(incoming) {
		return 0, nil
	}
	prev := latest[date]
	confirmedAt := maxTime(prev.fetchedAt, watermarkAt(watermarks, security.GapActions, date))
	if !confirmedAt.IsZero() && fetchedAt.Before(confirmedAt) {
		return 0, nil
	}
	present[date] = incoming
	note := batch.ActionNotes[date.Format(time.DateOnly)]
	if note == "" {
		note = prev.rawNote
	}

	// A complete backup can add an unknown event. A stored active or retracted date already has an authoritative revision.
	if batch.IsBackup && (prev.revision != 0 || !incoming.Active) {
		return 0, nil
	}
	if !incoming.Active {
		if !prev.Active || prev.source != source {
			return 0, nil
		}
		retracted := prev.Action
		retracted.Active = false
		if err := insertFoundationAction(tx, id, retracted, note, prev.revision+1, source, fetchedAt); err != nil {
			return 0, err
		}
		latest[date] = storedAction{Action: retracted, rawNote: note, revision: prev.revision + 1, source: source, fetchedAt: fetchedAt}
		delete(reviews, date)
		return 1, nil
	}

	// Without completeness evidence for this ex-date, never overwrite or degrade an existing action or clear its review.
	dayComplete := batch.ActionsComplete && !dateInSpans(date, actionGaps)
	if !batch.IsBackup && prev.revision != 0 && !dayComplete {
		return 0, nil
	}
	if prev.source == source || (!batch.IsBackup && !sameActionEconomics(prev.Action, incoming)) {
		delete(reviews, date)
	}
	if prev.revision != 0 && prev.Active && sameActionEconomics(prev.Action, incoming) {
		return 0, nil
	}
	if err := insertFoundationAction(tx, id, incoming, note, prev.revision+1, source, fetchedAt); err != nil {
		return 0, err
	}
	latest[date] = storedAction{Action: incoming, rawNote: note, revision: prev.revision + 1, source: source, fetchedAt: fetchedAt}
	if !batch.IsBackup {
		recordShiftCandidateInReviews(reviews, beforeBatch, date, incoming, source, fetchedAt)
	}
	return 1, nil
}

func reviewMissingActions(
	tx *gorm.DB, id security.ID, batch model.Batch, span security.Span, actionGaps []security.Span,
	source string, fetchedAt time.Time, watermarks []model.CoverageWatermark,
	beforeBatch, latest map[time.Time]storedAction, present map[time.Time]security.Action,
	reviews map[time.Time]model.ActionReview,
) (int, error) {
	dates := make([]time.Time, 0, len(beforeBatch))
	for d := range beforeBatch {
		dates = append(dates, d)
	}
	slices.SortFunc(dates, time.Time.Compare)

	written := 0
	for _, date := range dates {
		prev := beforeBatch[date]
		if !prev.Active || prev.source != source || !containsDay(span, date) {
			continue
		}
		confirmedAt := maxTime(prev.fetchedAt, watermarkAt(watermarks, security.GapActions, date))
		if fetchedAt.Before(confirmedAt) {
			continue
		}
		if _, found := present[date]; found || dateInSpans(date, actionGaps) {
			continue
		}
		review := reviews[date]
		if review.Source != source || review.Revision != prev.revision {
			review = model.ActionReview{ExDate: date, Source: source, Revision: prev.revision, Reason: "missing_once"}
		}
		review.CandidateDates = dateShiftCandidates(prev, beforeBatch, latest, present, review.CandidateDates)
		if len(review.CandidateDates) > 0 {
			review.Reason = "date_shift"
		} else if review.FirstMissingRun != "" && batch.RunID != "" && batch.RunID != review.FirstMissingRun {
			retracted := prev.Action
			retracted.Active = false
			if err := insertFoundationAction(tx, id, retracted, prev.rawNote, prev.revision+1, source, fetchedAt); err != nil {
				return written, err
			}
			delete(reviews, date)
			written++
			continue
		}
		if review.FirstMissingRun == "" {
			review.FirstMissingRun = batch.RunID
		}
		reviews[date] = review
	}
	return written, nil
}

func recordShiftCandidateInReviews(
	reviews map[time.Time]model.ActionReview, beforeBatch map[time.Time]storedAction,
	candDate time.Time, incoming security.Action, source string, fetchedAt time.Time,
) {
	for revDate, rev := range reviews {
		if revDate.Equal(candDate) || rev.Source != source {
			continue
		}
		missing, ok := beforeBatch[revDate]
		if !ok || !missing.Active || missing.revision != rev.Revision {
			continue
		}
		if !withinShiftWindow(missing.ExDate, candDate) || !sharesActionCategory(missing.Action, incoming) || fetchedAt.Before(missing.fetchedAt) {
			continue
		}
		rev.CandidateDates = appendUniqueDate(rev.CandidateDates, candDate)
		rev.Reason = "date_shift"
		reviews[revDate] = rev
	}
}

func isNoOpAction(a security.Action) bool {
	return a.SplitFactor.Equal(decimalOne) && a.CashDividend.IsZero() && a.RightsRatio.IsZero()
}

func containsDay(span security.Span, date time.Time) bool {
	return !date.Before(span.Start) && !date.After(span.End)
}

func validSpan(span security.Span) bool {
	return !span.Start.IsZero() && !span.End.IsZero() && !span.End.Before(span.Start)
}

func withinShiftWindow(a, b time.Time) bool {
	diff := a.Sub(b)
	if diff < 0 {
		diff = -diff
	}
	return diff <= dateShiftWindowDays*24*time.Hour
}

func appendUniqueDate(dates []time.Time, d time.Time) []time.Time {
	out := append(slices.Clone(dates), dayUTC(d))
	slices.SortFunc(out, time.Time.Compare)
	return slices.Compact(out)
}

func sameActionEconomics(a, b security.Action) bool {
	return a.SplitFactor.Round(8).Equal(b.SplitFactor.Round(8)) &&
		a.CashDividend.Round(6).Equal(b.CashDividend.Round(6)) && a.DividendCurrency == b.DividendCurrency &&
		a.RightsRatio.Round(8).Equal(b.RightsRatio.Round(8)) && decimalPtrEqual(a.RightsPrice, b.RightsPrice, 6)
}

// A new or changed event of the same kind near the missing ex-date could be a moved ex-date, whether observed in the
// same query or recorded by a separate query after the original event was fetched. Retain observed evidence across
// narrow rechecks.
func dateShiftCandidates(
	missing storedAction, beforeBatch, latest map[time.Time]storedAction,
	present map[time.Time]security.Action, known []time.Time,
) []time.Time {
	candidates := slices.Clone(known)
	for date, action := range present {
		if date.Equal(missing.ExDate) || !action.Active || !withinShiftWindow(missing.ExDate, date) ||
			!sharesActionCategory(missing.Action, action) {
			continue
		}
		old := beforeBatch[date]
		if old.Active && sameActionEconomics(old.Action, action) && !old.fetchedAt.After(missing.fetchedAt) {
			continue
		}
		candidates = append(candidates, date)
	}
	for date, stored := range latest {
		if date.Equal(missing.ExDate) || !stored.Active || stored.source != missing.source ||
			!withinShiftWindow(missing.ExDate, date) || !sharesActionCategory(missing.Action, stored.Action) {
			continue
		}
		if stored.fetchedAt.After(missing.fetchedAt) {
			candidates = append(candidates, date)
		}
	}
	slices.SortFunc(candidates, time.Time.Compare)
	return slices.Compact(candidates)
}

func sharesActionCategory(a, b security.Action) bool {
	return (!a.SplitFactor.Equal(decimalOne) && !b.SplitFactor.Equal(decimalOne)) ||
		(a.CashDividend.IsPositive() && b.CashDividend.IsPositive()) ||
		(a.RightsRatio.IsPositive() && b.RightsRatio.IsPositive())
}

func insertFoundationAction(tx *gorm.DB, id security.ID, action security.Action, note string, revision int, source string, fetchedAt time.Time) error {
	return tx.Exec(`INSERT INTO md_corporate_actions (security_id, `+actionColumns+`, raw_note, revision, source, fetched_at)
		VALUES (?, ?, ?, ?, NULLIF(?, ''), ?, ?, ?, NULLIF(?, ''), ?, ?, ?)`, id.String(), action.ExDate,
		action.SplitFactor, action.CashDividend, action.DividendCurrency, action.RightsRatio, action.RightsPrice,
		action.Active, strings.TrimSpace(note), revision, source, fetchedAt).Error
}
