package repository

import (
	"database/sql"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/security"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
)

const actionColumns = "ex_date, split_factor, cash_dividend, dividend_currency, rights_ratio, rights_price, active"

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
		out[action.ExDate] = action
		return nil
	}, `SELECT DISTINCT ON (ex_date) `+actionColumns+`, raw_note, revision, source, fetched_at
		FROM md_corporate_actions WHERE security_id = ? ORDER BY ex_date, revision DESC`, id.String())
	return out, err
}

func storeFoundationActions(tx *gorm.DB, id security.ID, existingReviews []model.ActionReview,
	batch model.Batch, source string, fetchedAt time.Time, stale bool,
) (int, []model.ActionReview, bool, error) {
	if id.AssetType == security.AssetIndex || (batch.IsBackup && !batch.ActionsComplete) {
		return 0, existingReviews, false, nil
	}
	span := security.Span{Start: dayUTC(batch.Span.Start), End: dayUTC(batch.Span.End)}
	checkMissing := !batch.IsBackup && !stale && batch.ActionsComplete && validSpan(span)
	if len(batch.Actions) == 0 && !checkMissing {
		return 0, existingReviews, false, nil
	}
	latest, err := loadLatestActions(tx, id)
	if err != nil {
		return 0, nil, false, err
	}
	reviews := make(map[time.Time]model.ActionReview, len(existingReviews))
	for _, review := range existingReviews {
		reviews[review.ExDate] = review
	}

	present := make(map[time.Time]security.Action, len(batch.Actions))
	written := 0
	for _, incoming := range batch.Actions {
		incoming.ExDate = dayUTC(incoming.ExDate)
		date := incoming.ExDate
		if validSpan(span) && !containsDay(span, date) {
			continue
		}
		if incoming.Active && incoming.SplitFactor.Equal(decimalOne) && incoming.CashDividend.IsZero() && incoming.RightsRatio.IsZero() {
			continue
		}
		prev := latest[date]
		if prev.revision != 0 && (stale || fetchedAt.Before(prev.fetchedAt)) {
			continue
		}
		present[date] = incoming
		note := batch.ActionNotes[date.Format(time.DateOnly)]
		if note == "" {
			note = prev.rawNote
		}

		// A complete backup can add an unknown event. A retracted date already has an authoritative revision.
		if batch.IsBackup && (prev.revision != 0 || !incoming.Active) {
			continue
		}
		if !incoming.Active {
			if !prev.Active || prev.source != source {
				continue
			}
			incoming = prev.Action
			incoming.Active = false
		}
		if prev.source == source || (!batch.IsBackup && incoming.Active && !sameActionEconomics(prev.Action, incoming)) {
			delete(reviews, date)
		}
		if prev.revision != 0 && prev.Active == incoming.Active && sameActionEconomics(prev.Action, incoming) {
			continue
		}
		if err := insertFoundationAction(tx, id, incoming, note, prev.revision+1, source, fetchedAt); err != nil {
			return 0, nil, false, err
		}
		written++
	}
	if checkMissing {
		withdrawn, err := reviewMissingActions(tx, id, batch, span, source, fetchedAt, latest, present, reviews)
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

func reviewMissingActions(tx *gorm.DB, id security.ID, batch model.Batch, span security.Span, source string, fetchedAt time.Time,
	latest map[time.Time]storedAction, present map[time.Time]security.Action, reviews map[time.Time]model.ActionReview,
) (int, error) {
	var gaps []security.Span
	for _, gap := range batch.Gaps {
		if gap.Kind == security.GapActions {
			gaps = append(gaps, gap.Span)
		}
	}
	gaps = security.MergeSpans(gaps)

	written := 0
	for date, prev := range latest {
		if !prev.Active || prev.source != source || fetchedAt.Before(prev.fetchedAt) || !containsDay(span, date) {
			continue
		}
		if _, found := present[date]; found || slices.ContainsFunc(gaps, func(gap security.Span) bool { return containsDay(gap, date) }) {
			continue
		}
		review := reviews[date]
		if review.Source != source || review.Revision != prev.revision {
			review = model.ActionReview{ExDate: date, Source: source, Revision: prev.revision, Reason: "missing_once"}
		}
		review.CandidateDates = dateShiftCandidates(prev, latest, present, review.CandidateDates)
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

func containsDay(span security.Span, date time.Time) bool {
	return !date.Before(span.Start) && !date.After(span.End)
}

func validSpan(span security.Span) bool {
	return !span.Start.IsZero() && !span.End.IsZero() && !span.End.Before(span.Start)
}

func sameActionEconomics(a, b security.Action) bool {
	return a.SplitFactor.Round(8).Equal(b.SplitFactor.Round(8)) &&
		a.CashDividend.Round(6).Equal(b.CashDividend.Round(6)) && a.DividendCurrency == b.DividendCurrency &&
		a.RightsRatio.Round(8).Equal(b.RightsRatio.Round(8)) && decimalPtrEqual(a.RightsPrice, b.RightsPrice, 6)
}

// A new or changed event of the same kind could be a moved ex-date. Once observed, retain the
// evidence across rechecks, including rechecks whose interval does not cover the candidate date.
func dateShiftCandidates(missing storedAction, latest map[time.Time]storedAction, present map[time.Time]security.Action, known []time.Time) []time.Time {
	candidates := slices.Clone(known)
	for date, action := range present {
		if date.Equal(missing.ExDate) || !action.Active || !sharesActionCategory(missing.Action, action) {
			continue
		}
		old := latest[date]
		if old.Active && sameActionEconomics(old.Action, action) && !old.fetchedAt.After(missing.fetchedAt) {
			continue
		}
		candidates = append(candidates, date)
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
