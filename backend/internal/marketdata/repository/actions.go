package repository

import (
	"database/sql"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/security"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
)

const actionColumns = "ex_date, split_factor, cash_dividend, dividend_currency, rights_ratio, rights_price, active"

// This checkpoint tracks affirmative confirmations from the source of an active revision. The actions coverage
// checkpoint can advance even when an event is absent, so it cannot serve as the date-shift baseline.
const actionPresenceKind = "action_presence"
const cashPresenceKind = "cash_presence"

var decimalOne = decimal.NewFromInt(1)

type actionEvidence struct {
	watermarks   []model.CoverageWatermark
	observations []model.ActionObservation
}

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

func storeFoundationActions(tx *gorm.DB, profile *model.Profile, batch model.Batch, source string, fetchedAt time.Time) (int, error) {
	id := profile.ID
	if id.AssetType == security.AssetIndex || (batch.IsBackup && !batch.ActionsComplete) {
		return 0, nil
	}
	span := security.Span{Start: dayUTC(batch.Span.Start), End: dayUTC(batch.Span.End)}
	checkMissing := !batch.IsBackup && batch.ActionsComplete && validSpan(span)
	if len(batch.Actions) == 0 && !checkMissing {
		return 0, nil
	}

	latest, err := loadLatestActions(tx, id)
	if err != nil {
		return 0, err
	}
	beforeBatch := maps.Clone(latest)
	evidence := actionEvidence{profile.CoverageWatermarks, profile.ActionObservations}
	reviews := make(map[time.Time]model.ActionReview, len(profile.ActionReviews))
	for _, review := range profile.ActionReviews {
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
		n, err := applyIncomingAction(tx, id, profile.Currency, incoming, batch, span, actionGaps, source, fetchedAt, evidence, beforeBatch, latest, present, reviews)
		if err != nil {
			return 0, err
		}
		written += n
	}

	if checkMissing {
		withdrawn, err := reviewMissingActions(tx, id, batch, span, actionGaps, source, fetchedAt, evidence, beforeBatch, latest, present, reviews)
		if err != nil {
			return 0, err
		}
		written += withdrawn
	}

	if !batch.IsBackup && batch.ActionsComplete {
		confirmed := confirmedActionPresence(source, actionGaps, latest, present)
		profile.CoverageWatermarks = mergeCoverageWatermarks(evidence.watermarks, actionPresenceKind, confirmed, fetchedAt)
		profile.ActionObservations = mergeActionObservations(evidence.observations, confirmed, latest)
	}
	if !batch.IsBackup && len(batch.ConfirmedCash) > 0 {
		var cash []security.Span
		for d, a := range present {
			if batch.ConfirmedCash[d] && a.Active && a.CashDividend.IsPositive() && latest[d].Active && latest[d].source == source {
				cash = append(cash, security.Span{Start: d, End: d})
			}
		}
		profile.CoverageWatermarks = mergeCoverageWatermarks(profile.CoverageWatermarks, cashPresenceKind, cash, fetchedAt)
	}
	var updated []model.ActionReview
	for _, review := range reviews {
		updated = append(updated, review)
	}
	slices.SortFunc(updated, func(a, b model.ActionReview) int { return a.ExDate.Compare(b.ExDate) })
	profile.ActionReviews = updated
	return written, nil
}

func confirmedActionPresence(source string, gaps []security.Span, latest map[time.Time]storedAction,
	present map[time.Time]security.Action,
) []security.Span {
	var confirmed []security.Span
	for date, action := range present {
		if action.Active && latest[date].source == source && !dateInSpans(date, gaps) {
			confirmed = append(confirmed, security.Span{Start: date, End: date})
		}
	}
	return confirmed
}

// Keep one set per response, never the union of overlapping responses. Only unchanged
// revisions retain their evidence, and a replay or subset adds no new information.
func mergeActionObservations(previous []model.ActionObservation, confirmed []security.Span, latest map[time.Time]storedAction) []model.ActionObservation {
	current := make(model.ActionObservation, len(confirmed))
	for _, day := range confirmed {
		current[day.Start] = latest[day.Start].revision
	}
	var kept []model.ActionObservation
	for _, group := range previous {
		live := maps.Clone(group)
		maps.DeleteFunc(live, func(date time.Time, revision int) bool {
			return !latest[date].Active || latest[date].revision != revision
		})
		if len(live) < 2 {
			continue
		}
		if observationContains(live, current) {
			current = nil
		} else if observationContains(current, live) {
			continue
		}
		kept = append(kept, live)
	}
	if len(current) >= 2 {
		kept = append(kept, current)
	}
	return kept
}

func observationContains(group, subset model.ActionObservation) bool {
	for date, revision := range subset {
		if group[date] != revision {
			return false
		}
	}
	return true
}

func applyIncomingAction(
	tx *gorm.DB, id security.ID, currency string, incoming security.Action, batch model.Batch,
	span security.Span, actionGaps []security.Span, source string, fetchedAt time.Time,
	evidence actionEvidence, beforeBatch, latest map[time.Time]storedAction,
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
	confirmedAt := maxTime(prev.fetchedAt, watermarkAt(evidence.watermarks, security.GapActions, date))
	confirmedAt = maxTime(confirmedAt, watermarkAt(evidence.watermarks, cashPresenceKind, date))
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

	// A positive dividend confirmation can revise only cash on the same
	// primary's active date. It cannot withdraw capital or resolve a date review.
	dayComplete := batch.ActionsComplete && !dateInSpans(date, actionGaps)
	if !batch.IsBackup && prev.revision != 0 && !dayComplete {
		if !prev.Active || prev.source != source || !batch.ConfirmedCash[date] || !incoming.CashDividend.IsPositive() || !fetchedAt.After(confirmedAt) {
			return 0, nil
		}
		// A stored positive cash in the trading currency is a confirmed actual payment: a response that only re-states
		// the declared (non-trading) currency carries the previous payment forward, with amount, currency and note, and
		// no new revision.
		revised := prev.Action
		carriesCash := currency != "" && prev.Active && incoming.CashDividend.IsPositive() &&
			prev.Action.DividendCurrency == currency && incoming.DividendCurrency != currency
		if !carriesCash {
			revised.CashDividend, revised.DividendCurrency = incoming.CashDividend, incoming.DividendCurrency
		}
		if sameActionEconomics(prev.Action, revised) {
			return 0, nil
		}
		if err := insertFoundationAction(tx, id, revised, note, prev.revision+1, source, fetchedAt); err != nil {
			return 0, err
		}
		latest[date] = storedAction{Action: revised, rawNote: note, revision: prev.revision + 1, source: source, fetchedAt: fetchedAt}
		return 1, nil
	}
	// A complete primary day may apply full stock and rights corrections. It must not drop a confirmed actual cash
	// payment in the trading currency either: when the response only restates declared cash in another currency, the
	// previous cash, currency and note carry into the otherwise updated action.
	if currency != "" && prev.revision != 0 && prev.Active && batch.ConfirmedCash[date] &&
		incoming.CashDividend.IsPositive() && prev.Action.DividendCurrency == currency && incoming.DividendCurrency != currency {
		incoming.CashDividend, incoming.DividendCurrency = prev.Action.CashDividend, prev.Action.DividendCurrency
		if batch.ActionNotes[date.Format(time.DateOnly)] == "" {
			note = prev.rawNote
		}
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
	candidate := storedAction{Action: incoming, rawNote: note, revision: prev.revision + 1, source: source, fetchedAt: fetchedAt}
	latest[date] = candidate
	if !batch.IsBackup {
		recordShiftCandidateInReviews(reviews, beforeBatch, candidate, evidence)
	}
	return 1, nil
}

func reviewMissingActions(
	tx *gorm.DB, id security.ID, batch model.Batch, span security.Span, actionGaps []security.Span,
	source string, fetchedAt time.Time, evidence actionEvidence,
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
		confirmedAt := maxTime(prev.fetchedAt, watermarkAt(evidence.watermarks, security.GapActions, date))
		confirmedAt = maxTime(confirmedAt, watermarkAt(evidence.watermarks, cashPresenceKind, date))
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
		review.CandidateDates = dateShiftCandidates(prev, latest, evidence, review.CandidateDates)
		if len(review.CandidateDates) > 0 {
			review.Reason = "date_shift"
		} else if review.FirstMissingRun != "" && batch.RunID != "" && batch.RunID != review.FirstMissingRun {
			retracted := prev.Action
			retracted.Active = false
			if err := insertFoundationAction(tx, id, retracted, prev.rawNote, prev.revision+1, source, fetchedAt); err != nil {
				return written, err
			}
			latest[date] = storedAction{Action: retracted, rawNote: prev.rawNote, revision: prev.revision + 1, source: source, fetchedAt: fetchedAt}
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
	candidate storedAction, evidence actionEvidence,
) {
	for revDate, rev := range reviews {
		missing := beforeBatch[revDate]
		if !missing.Active || missing.revision != rev.Revision || rev.Source != missing.source {
			continue
		}
		confirmedAt := lastPositiveActionAt(missing, evidence.watermarks)
		if !evidence.isDateShiftCandidate(missing, candidate, confirmedAt) {
			continue
		}
		rev.CandidateDates = appendUniqueDate(rev.CandidateDates, candidate.ExDate)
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

// The latest revisions include events written by this query and those found in separate queries.
func dateShiftCandidates(missing storedAction, latest map[time.Time]storedAction,
	evidence actionEvidence, known []time.Time,
) []time.Time {
	confirmedAt := lastPositiveActionAt(missing, evidence.watermarks)
	candidates := slices.Clone(known)
	for date, candidate := range latest {
		if evidence.isDateShiftCandidate(missing, candidate, confirmedAt) {
			candidates = append(candidates, date)
		}
	}
	slices.SortFunc(candidates, time.Time.Compare)
	return slices.Compact(candidates)
}

func lastPositiveActionAt(action storedAction, watermarks []model.CoverageWatermark) time.Time {
	return maxTime(action.fetchedAt, watermarkAt(watermarks, actionPresenceKind, action.ExDate))
}

// Requests can share a timestamp. Only a positive observation of both exact revisions
// rules out a move at that instant. PostgreSQL stores fetched_at to microsecond precision.
func (e actionEvidence) isDateShiftCandidate(missing, candidate storedAction, confirmedAt time.Time) bool {
	if !candidate.Active || candidate.ExDate.Equal(missing.ExDate) || candidate.source != missing.source ||
		!sharesActionCategory(missing.Action, candidate.Action) {
		return false
	}
	if cmp := candidate.fetchedAt.Truncate(time.Microsecond).Compare(confirmedAt.Truncate(time.Microsecond)); cmp != 0 {
		return cmp > 0
	}
	for _, group := range e.observations {
		if group[missing.ExDate] == missing.revision && group[candidate.ExDate] == candidate.revision {
			return false
		}
	}
	return true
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
