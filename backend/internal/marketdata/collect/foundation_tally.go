package collect

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/security"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

type foundationSpan struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

func wireFoundationSpan(s security.Span) foundationSpan {
	return foundationSpan{s.Start.Format(time.DateOnly), s.End.Format(time.DateOnly)}
}

type foundationWindow struct {
	foundationSpan
	Source    string `json:"source,omitempty"`
	Attempts  int    `json:"attempts"`
	ErrorKind string `json:"error_kind,omitempty"`
}

type foundationGap struct {
	foundationSpan
	Kind   string `json:"kind"`
	Reason string `json:"reason"`
}

func wireFoundationGaps(gaps []security.Gap) []foundationGap {
	out := make([]foundationGap, 0, len(gaps))
	for _, g := range gaps {
		out = append(out, foundationGap{wireFoundationSpan(g.Span), g.Kind, httpx.SanitizeReason(g.Reason)})
	}
	return out
}

type foundationProgress struct {
	Start  string          `json:"initial_start,omitempty"`
	End    string          `json:"initial_end,omitempty"`
	Status string          `json:"initial_status"`
	Gaps   []foundationGap `json:"initial_gaps"`
}

func wireFoundationProgress(progress model.Progress) *foundationProgress {
	out := &foundationProgress{Status: progress.InitialStatus, Gaps: wireFoundationGaps(progress.InitialGaps)}
	if progress.InitialStart != nil {
		out.Start = progress.InitialStart.Format(time.DateOnly)
	}
	if progress.InitialEnd != nil {
		out.End = progress.InitialEnd.Format(time.DateOnly)
	}
	return out
}

type foundationTarget struct {
	ID                 string              `json:"-"`
	Requested          foundationSpan      `json:"requested"`
	Actual             []foundationWindow  `json:"actual,omitempty"`
	Cause              string              `json:"cause,omitempty"`
	First              string              `json:"first_valid_day,omitempty"`
	Last               string              `json:"last_valid_day,omitempty"`
	Gaps               []foundationGap     `json:"gaps,omitempty"`
	ActionsComplete    *bool               `json:"actions_complete,omitempty"`
	ActionsSkipped     bool                `json:"-"`
	Rows               int                 `json:"-"`
	ActionsWritten     int                 `json:"actions_written,omitempty"`
	Progress           *foundationProgress `json:"progress,omitempty"`
	Source             string              `json:"-"`
	Parity             []foundationParity  `json:"-"`
	attempts           []httpx.Attempt
	parityAttempts     int
	fallback           Fallback
	elapsed            int
	usable, incomplete bool
	err                error
}

func (r *foundationTarget) addFetch(source string, attempts []httpx.Attempt, fallback Fallback, elapsed int) {
	if source != "" {
		r.Source = source
	}
	if fallback.Tried && !r.fallback.Tried {
		r.fallback = fallback
	}
	r.attempts = appendFoundationAttempts(r.attempts, attempts, source)
	r.elapsed += elapsed
}

func (r *foundationTarget) recordWindow(span security.Span, result foundationFetch[foundationHistory]) {
	window := foundationWindow{foundationSpan: wireFoundationSpan(span), Source: result.source, Attempts: len(result.attempts)}
	if result.err != nil {
		kind, _ := httpx.Classify(result.err)
		window.ErrorKind = string(kind)
	}
	r.Actual = append(r.Actual, window)
	r.addFetch(result.source, result.attempts, result.fallback, result.elapsed)
}

func (r *foundationTarget) addParityAttempts(attempts []httpx.Attempt, elapsed int) {
	r.parityAttempts += len(attempts)
	r.elapsed += elapsed
}

func (r *foundationTarget) observe(batch model.Batch) {
	r.Gaps = append(r.Gaps, wireFoundationGaps(batch.Gaps)...)
	r.incomplete = r.incomplete || slices.ContainsFunc(batch.Gaps, func(g security.Gap) bool { return g.Kind != security.GapBasis })
	if batch.Profile.ID.AssetType == security.AssetStock {
		complete := batch.ActionsComplete
		for _, g := range batch.Gaps {
			complete = complete && g.Kind != security.GapActions
		}
		if r.ActionsComplete != nil {
			complete = complete && *r.ActionsComplete
		}
		r.ActionsComplete = &complete
		r.ActionsSkipped = r.ActionsSkipped || batch.IsBackup && !batch.ActionsComplete
	}
	if len(batch.Bars) == 0 {
		return
	}
	r.usable = true
	first, last := batch.Bars[0].TradeDate.Format(time.DateOnly), batch.Bars[len(batch.Bars)-1].TradeDate.Format(time.DateOnly)
	if r.First == "" || first < r.First {
		r.First = first
	}
	if last > r.Last {
		r.Last = last
	}
}

type foundationTally struct {
	tally   *Tally
	results map[string]foundationTarget
}

func newFoundationTally(family string) *foundationTally {
	return &foundationTally{tally: NewTally(family, "foundation"), results: make(map[string]foundationTarget)}
}

func (t *foundationTally) add(r foundationTarget) {
	t.results[r.ID] = r
	book := Booking{Rows: &r.Rows, Source: r.Source, Fallback: &r.fallback, ActionsSkippedOnBackup: r.ActionsSkipped}
	if r.Last != "" {
		book.Latest = &r.Last
	}
	if r.usable && r.err == nil {
		t.tally.OK(r.ID, r.attempts, r.elapsed, book)
	} else {
		if r.err == nil {
			r.err = httpx.NewError("no usable closed daily bars", httpx.Empty)
		}
		kind, status := httpx.Classify(r.err)
		t.tally.Fail(r.ID, &httpx.Error{Kind: kind, Status: status, Message: r.err.Error(), Attempts: r.attempts, TotalMS: &r.elapsed}, book)
	}
	// A retained partial result is usable. Parity contributes to the attempts count but has its own HTTP status.
	record := t.tally.records[r.ID]
	record.OK = r.usable
	if r.parityAttempts > 0 {
		count := len(r.attempts) + r.parityAttempts
		record.Attempts, record.ElapsedMS = &count, &r.elapsed
	}
	t.tally.records[r.ID] = record
}

func (t *foundationTally) row(params RowParams) model.FetchRun {
	row := t.tally.Row(params)
	partial, skipped := false, 0
	for _, result := range t.results {
		partial = partial || result.incomplete || result.err != nil
		if result.ActionsSkipped {
			skipped++
		}
	}
	switch {
	case row.OKCount == 0:
		row.Status = "failed"
	case partial || row.OKCount < len(t.results):
		row.Status = "partial"
	}
	if skipped > 0 {
		row.Detail["actions_skipped_on_backup"] = skipped
	}
	if records, ok := row.Detail["targets"].([]Record); ok {
		type record struct {
			Record
			foundationTarget
		}
		detail := make([]record, 0, len(records))
		for _, base := range records {
			detail = append(detail, record{base, t.results[base.Target]})
		}
		row.Detail["targets"] = detail
	}
	t.addParityDetail(row.Detail)
	return row
}

func (t *foundationTally) addParityDetail(detail map[string]any) {
	// Count all comparisons, then retain exceptional targets ahead of matches when the detail must be truncated.
	counts := make(map[string]int)
	priority := make(map[string]int)
	var targets []string
	for id, r := range t.results {
		if len(r.Parity) == 0 {
			continue
		}
		targets = append(targets, id)
		for _, entry := range r.Parity {
			counts[entry.Status]++
			switch entry.Status {
			case "difference":
				priority[id] = 2
			case "unverifiable":
				priority[id] = max(1, priority[id])
			}
		}
	}
	if len(targets) == 0 {
		return
	}
	slices.SortFunc(targets, func(a, b string) int {
		if priority[a] != priority[b] {
			return priority[b] - priority[a]
		}
		return strings.Compare(a, b)
	})
	if len(targets) > targetsMax {
		detail["parity_targets_truncated"] = len(targets) - targetsMax
		targets = targets[:targetsMax]
	}
	parity := make(map[string][]foundationParity, len(targets))
	for _, id := range targets {
		parity[id] = t.results[id].Parity
	}
	detail["parity"], detail["parity_counts"] = parity, counts
}

type foundationParity struct {
	Span          foundationSpan  `json:"span"`
	Primary       string          `json:"primary"`
	Backup        string          `json:"backup,omitempty"`
	Status        string          `json:"status"`
	Reason        string          `json:"reason,omitempty"`
	Attempts      int             `json:"attempts"`
	HTTPStatus    *int            `json:"http_status,omitempty"`
	Samples       int             `json:"samples"`
	MissingDays   []string        `json:"missing_days"`
	Differences   []string        `json:"differences"`
	MaxCloseError decimal.Decimal `json:"max_close_relative_error"`
	MaxSplitError decimal.Decimal `json:"max_split_factor_error"`
}

func (f Foundation) parity(ctx context.Context, p model.Profile, verified bool, primary model.Batch, now time.Time) (foundationParity, []httpx.Attempt, int) {
	vendors := foundationRoutes(p.ID, false)
	for _, vendor := range vendors[1:] {
		if _, ok := foundationSymbol(p, vendor); !ok || f.Sources.History[vendor] == nil {
			continue
		}
		backup := f.historySource(ctx, p, verified, primary.Span, now, vendor, httpx.Once())
		batch := backup.value.batch
		batch.Source = vendor
		var summary foundationParity
		if backup.err == nil {
			summary = compareFoundation(primary, batch)
		} else {
			kind, _ := httpx.Classify(backup.err)
			summary = foundationParity{Span: wireFoundationSpan(primary.Span), Primary: primary.Source, Backup: vendor,
				Status: "unverifiable", Reason: string(kind)}
		}
		summary.Attempts = len(backup.attempts)
		if summary.Attempts > 0 {
			summary.HTTPStatus = positive(backup.attempts[summary.Attempts-1].Status)
		}
		return summary, backup.attempts, backup.elapsed
	}
	return foundationParity{Span: wireFoundationSpan(primary.Span), Primary: primary.Source, Status: "unverifiable", Reason: "no available backup"}, nil, 0
}

var foundationParityLimit = decimal.New(1, -4)

func compareFoundation(primary, backup model.Batch) foundationParity {
	out := foundationParity{Span: wireFoundationSpan(primary.Span), Primary: primary.Source, Backup: backup.Source,
		Status: "match", MissingDays: []string{}, Differences: []string{}}
	others := make(map[time.Time]security.Bar)
	for _, bar := range backup.Bars {
		others[bar.TradeDate] = bar
	}
	actions := func(batch model.Batch) map[time.Time]decimal.Decimal {
		m := make(map[time.Time]decimal.Decimal)
		for _, a := range batch.Actions {
			if a.Active {
				m[a.ExDate] = a.SplitFactor
			}
		}
		return m
	}
	primarySplits, backupSplits := actions(primary), actions(backup)
	for _, bar := range primary.Bars {
		day := bar.TradeDate.Format(time.DateOnly)
		other, found := others[bar.TradeDate]
		if !found {
			out.MissingDays = append(out.MissingDays, day)
			continue
		}
		delete(others, bar.TradeDate)
		out.Samples++
		value, alternate := primarySplits[bar.TradeDate], backupSplits[bar.TradeDate]
		if value.IsZero() {
			value = foundationOne
		}
		if alternate.IsZero() {
			alternate = foundationOne
		}
		closeDiff, splitDiff := other.Close.Sub(bar.Close).Abs(), alternate.Sub(value).Abs()
		out.MaxCloseError = decimal.Max(out.MaxCloseError, closeDiff.Div(bar.Close))
		out.MaxSplitError = decimal.Max(out.MaxSplitError, splitDiff)
		if closeDiff.GreaterThan(bar.Close.Mul(foundationParityLimit)) || splitDiff.GreaterThan(foundationParityLimit) {
			out.Differences = append(out.Differences, day)
		}
	}
	for day := range others {
		out.MissingDays = append(out.MissingDays, day.Format(time.DateOnly))
	}
	slices.Sort(out.MissingDays)
	slices.Sort(out.Differences)
	switch {
	case out.Samples == 0:
		out.Status, out.Reason = "unverifiable", "no common trading dates"
	case primary.Profile.ID.AssetType == security.AssetStock && (!foundationEventsCovered(primary) || !foundationEventsCovered(backup)):
		out.Status, out.Reason = "unverifiable", "incomplete event coverage"
	case len(out.Differences) > 0:
		out.Status = "difference"
	}
	return out
}

func foundationEventsCovered(batch model.Batch) bool {
	return batch.ActionsComplete && !slices.ContainsFunc(batch.Gaps, func(g security.Gap) bool { return g.Kind == security.GapActions })
}
