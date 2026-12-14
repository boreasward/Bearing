package collect

// Per-target fetch accounting (data/tally.py): the full final-source totals are taken before the display detail is
// clipped. The row it freezes into is what data_fetch_runs stores.

import (
	"errors"
	"slices"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/pyjson"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

// targetsMax is how many detail.targets items are kept; the excess is counted in detail.targets_truncated.
const targetsMax = 600

// wholeCall is the whole-call failure sentinel, never a target: it enters neither the targets nor the denominator.
const wholeCall = "*"

// Fallback says whether a backup source was tried and why.
type Fallback struct {
	Tried  bool    `json:"tried"`
	Reason *string `json:"reason"`
}

// Record is one detail.targets item.
type Record struct {
	Target                 string   `json:"target"`
	OK                     bool     `json:"ok"`
	Attempts               *int     `json:"attempts"`
	ErrorKind              *string  `json:"error_kind"`
	HTTPStatus             *int     `json:"http_status"`
	Reason                 *string  `json:"reason"`
	Rows                   *int     `json:"rows"`
	Latest                 *string  `json:"latest"`
	ElapsedMS              *int     `json:"elapsed_ms"`
	SourceUsed             *string  `json:"source_used"`
	Fallback               Fallback `json:"fallback"`
	IdentityPending        bool     `json:"identity_pending,omitempty"`
	ActionsSkippedOnBackup bool     `json:"actions_skipped_on_backup,omitempty"`
}

// Booking is what a caller knows about a target besides its outcome. Rows is what the fetch newly wrote; Latest the
// newest point in time it saw, as ISO text; Source the final source id.
type Booking struct {
	Rows                   *int
	Latest                 *string
	Source                 string
	Fallback               *Fallback
	IdentityPending        bool
	ActionsSkippedOnBackup bool
}

// Tally accounts one family's fetch. The last write per target wins. A call failure with no targets is failed, never a
// 0==0 success.
type Tally struct {
	Detail      map[string]any
	family, job string
	targets     []string
	records     map[string]Record
	skipped     *string
	callFailure *string
}

// NewTally starts the accounting of a family; targets freeze the denominator.
func NewTally(family, job string, targets ...string) *Tally {
	t := &Tally{Detail: map[string]any{}, family: family, job: job, records: map[string]Record{}}
	t.SetTargets(targets)
	return t
}

// SetTargets adds to the call's real target set.
func (t *Tally) SetTargets(targets []string) {
	for _, target := range targets {
		t.addTarget(target)
	}
}

func (t *Tally) addTarget(target string) {
	if target != wholeCall && !slices.Contains(t.targets, target) {
		t.targets = append(t.targets, target)
	}
}

// OK books a success. Without attempts the record carries no attempts, status or time.
func (t *Tally) OK(target string, attempts []httpx.Attempt, elapsedMS int, b Booking) {
	record := Record{OK: true, Rows: b.Rows, Latest: b.Latest}
	if n := len(attempts); n > 0 {
		record.Attempts, record.ElapsedMS = &n, &elapsedMS
		record.HTTPStatus = positive(attempts[n-1].Status)
	}
	t.book(target, record, b)
}

// Fail books a failure; reasons are sanitised on the way in (redacted, truncated).
func (t *Tally) Fail(target string, err error, b Booking) {
	reason := httpx.SanitizeReason(err.Error())
	kind, status := httpx.Classify(err)
	record := Record{ErrorKind: (*string)(&kind), HTTPStatus: positive(status), Reason: &reason, Rows: b.Rows,
		Latest: b.Latest}
	var failure *httpx.Error
	if errors.As(err, &failure) && len(failure.Attempts) > 0 {
		n, elapsed := len(failure.Attempts), failure.ElapsedMS()
		record.Attempts, record.ElapsedMS = &n, &elapsed
	}
	t.book(target, record, b)
}

func (t *Tally) book(target string, record Record, b Booking) {
	if target == wholeCall {
		t.callFailure = record.Reason
		return
	}
	record.Target = target
	record.IdentityPending = b.IdentityPending
	record.ActionsSkippedOnBackup = b.ActionsSkippedOnBackup
	if b.Source != "" {
		record.SourceUsed = &b.Source
	}
	if b.Fallback != nil {
		record.Fallback.Tried = b.Fallback.Tried
		if b.Fallback.Reason != nil && *b.Fallback.Reason != "" {
			reason := httpx.SanitizeReason(*b.Fallback.Reason)
			record.Fallback.Reason = &reason
		}
	}
	t.addTarget(target)
	t.records[target] = record
}

func positive(n int) *int {
	if n == 0 {
		return nil
	}
	return &n
}

// RecordFor is what was booked for target (the zero Record when nothing was).
func (t *Tally) RecordFor(target string) Record { return t.records[target] }

// Skip marks the whole call as not run.
func (t *Tally) Skip(reason string) {
	text := httpx.SanitizeReason(reason)
	t.skipped = &text
	t.Detail["reason"] = text
}

// RowParams are the columns of a fetch run the tally does not know.
type RowParams struct {
	Trigger               string
	RunID                 *string
	Scope                 string
	Ticker                *string
	Session               time.Time
	StartedAt, FinishedAt time.Time
}

// Row freezes the tally into a data_fetch_runs row.
func (t *Tally) Row(p RowParams) model.FetchRun {
	detail := map[string]any{}
	for key, value := range t.Detail {
		detail[key] = value
	}
	okCount := 0
	sources := map[string]int{}
	counted := 0
	for _, target := range t.targets {
		if record, found := t.records[target]; found && record.OK {
			okCount++
			if record.SourceUsed != nil && *record.SourceUsed != "" {
				sources[*record.SourceUsed]++
				counted++
			}
		}
	}
	detail["source_counts"] = sources
	detail["source_counts_complete"] = counted == okCount

	names := make([]string, 0, len(t.records))
	for name := range t.records {
		names = append(names, name)
	}
	slices.Sort(names)
	failures := []model.Failure{}
	records := []Record{}
	for _, name := range names {
		record := t.records[name]
		records = append(records, record)
		if record.Reason != nil {
			failures = append(failures, model.Failure{Target: name, Reason: *record.Reason})
		}
	}
	if len(records) > 0 {
		detail["policy"] = httpx.PolicyVersion
		if len(records) > targetsMax {
			detail["targets_truncated"] = len(records) - targetsMax
			records = records[:targetsMax]
		}
		detail["targets"] = records
	}
	if t.callFailure != nil {
		failures = append(failures, model.Failure{Target: wholeCall, Reason: *t.callFailure})
		// a family-scoped '*' failure applies to this call's own targets only
		failed := append([]string{}, t.targets...)
		slices.Sort(failed)
		detail["failed_targets"] = failed
	}

	var status string
	switch {
	case t.skipped != nil:
		status = "skipped"
	case t.callFailure != nil && okCount == 0:
		status = "failed"
	case okCount >= len(t.targets):
		status = "success"
	case okCount == 0:
		status = "failed"
	default:
		status = "partial"
	}
	session := p.Session
	return model.FetchRun{Family: t.family, Job: t.job, Trigger: p.Trigger, RunID: p.RunID, Scope: p.Scope,
		Ticker: p.Ticker, Session: &session, Status: status, TargetCount: len(t.targets), OKCount: okCount,
		Failures: failures, Detail: detail, StartedAt: p.StartedAt, FinishedAt: p.FinishedAt}
}

// RowJSON is a fetch run under the keys of Python's rows, dates as ISO text. id is 0 for a row that was not written.
func RowJSON(row model.FetchRun) map[string]any {
	var session any
	if row.Session != nil {
		session = row.Session.Format(time.DateOnly)
	}
	return map[string]any{"id": row.ID, "family": row.Family, "job": row.Job, "trigger": row.Trigger,
		"run_id": row.RunID, "scope": row.Scope, "ticker": row.Ticker, "session": session, "status": row.Status,
		"target_count": row.TargetCount, "ok_count": row.OKCount, "failures": row.Failures, "detail": row.Detail,
		"started_at":  pyjson.Isoformat(row.StartedAt.UTC()),
		"finished_at": pyjson.Isoformat(row.FinishedAt.UTC())}
}
