package security

import (
	"sort"
	"time"
)

// InitialDays is the first look-back of a newly profiled security, in calendar days (collect.historyDays).
const InitialDays = 420

// Gap kinds: the data category an uncovered range belongs to.
const (
	GapCalendar   = "calendar"   // the trading calendar cannot say whether the days are sessions
	GapBars       = "bars"       // expected sessions without a daily bar
	GapActions    = "actions"    // corporate actions of the range could not be confirmed
	GapPagination = "pagination" // price pagination was not confirmed, independently of observed dates
	GapBasis      = "basis"      // adjustment-tail diagnostic, never part of the initial checkpoint
)

// Span is an inclusive range of local dates, each written as 00:00 UTC.
type Span struct {
	Start, End time.Time
}

// Gap is a range that is not covered, with its data category and a reason for the ledger.
type Gap struct {
	Span         Span
	Kind, Reason string
}

// InitialSpan is the first backfill window: it ends at e (the latest closed session) and starts at
// max(listed, min(request start, e−420 days)). A request without a start, or with only one day, still reaches back
// 420 days; an explicit earlier start deepens the history; a known listing date caps the start. There is no span
// when e is unknown or the security was not listed yet at e.
func InitialSpan(request Span, e time.Time, listed *time.Time) (Span, bool) {
	if e.IsZero() {
		return Span{}, false
	}
	e = dayOf(e)
	start := e.AddDate(0, 0, -InitialDays)
	if !request.Start.IsZero() {
		if requested := dayOf(request.Start); requested.Before(start) {
			start = requested
		}
	}
	if listed != nil {
		if first := dayOf(*listed); first.After(start) {
			start = first
		}
	}
	if start.After(e) {
		return Span{}, false
	}
	return Span{start, e}, true
}

// MergeSpans sorts spans and joins those that overlap or touch (the next one starts the day after the previous ends).
// Inverted spans are dropped and the input is left alone.
func MergeSpans(spans []Span) []Span {
	sorted := make([]Span, 0, len(spans))
	for _, s := range spans {
		if !s.End.Before(s.Start) {
			sorted = append(sorted, Span{dayOf(s.Start), dayOf(s.End)})
		}
	}
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Start.Before(sorted[j].Start) })
	var merged []Span
	for _, s := range sorted {
		if n := len(merged); n > 0 && !s.Start.After(merged[n-1].End.AddDate(0, 0, 1)) {
			if s.End.After(merged[n-1].End) {
				merged[n-1].End = s.End
			}
			continue
		}
		merged = append(merged, s)
	}
	return merged
}

// MergeGaps joins the overlapping or touching gaps of the same kind and reason and returns them ordered by start,
// kind and reason.
func MergeGaps(gaps []Gap) []Gap {
	type key struct{ kind, reason string }
	groups := map[key][]Span{}
	for _, g := range gaps {
		groups[key{g.Kind, g.Reason}] = append(groups[key{g.Kind, g.Reason}], g.Span)
	}
	var merged []Gap
	for k, spans := range groups {
		for _, s := range MergeSpans(spans) {
			merged = append(merged, Gap{s, k.kind, k.reason})
		}
	}
	sort.Slice(merged, func(i, j int) bool {
		a, b := merged[i], merged[j]
		switch {
		case !a.Span.Start.Equal(b.Span.Start):
			return a.Span.Start.Before(b.Span.Start)
		case a.Kind != b.Kind:
			return a.Kind < b.Kind
		}
		return a.Reason < b.Reason
	})
	return merged
}

// ExpectedTradingDays lists the sessions of s and the sub-ranges the calendar cannot speak for. An empty or inverted
// span expects nothing.
func ExpectedTradingDays(c Calendar, s Span) (days []time.Time, unknown []Span) {
	for d := dayOf(s.Start); !d.After(dayOf(s.End)); d = d.AddDate(0, 0, 1) {
		trading, known := c.IsTradingDay(d)
		switch {
		case !known:
			if n := len(unknown); n > 0 && unknown[n-1].End.AddDate(0, 0, 1).Equal(d) {
				unknown[n-1].End = d
			} else {
				unknown = append(unknown, Span{d, d})
			}
		case trading:
			days = append(days, d)
		}
	}
	return days, unknown
}

const (
	reasonCalendar = "trading calendar does not cover this range"
	reasonBars     = "no bar for expected trading days"
)

// MissingGaps compares the bars held (have, trade dates) with the sessions the calendar expects in s. Days the
// calendar cannot judge become calendar gaps; consecutive expected sessions without a bar become one bars gap. Bars
// on non-sessions or outside s do not count, and excused days (confirmed suspensions) are treated as covered. Nothing
// is ever filled in from a neighbouring day.
func MissingGaps(c Calendar, s Span, have, excused []time.Time) []Gap {
	days, unknown := ExpectedTradingDays(c, s)
	covered := make(map[time.Time]bool, len(have)+len(excused))
	for _, d := range have {
		covered[dayOf(d)] = true
	}
	for _, d := range excused {
		covered[dayOf(d)] = true
	}
	var gaps []Gap
	for _, u := range unknown {
		gaps = append(gaps, Gap{u, GapCalendar, reasonCalendar})
	}
	var run *Span
	for _, d := range days {
		if covered[d] {
			run = nil
			continue
		}
		if run == nil {
			gaps = append(gaps, Gap{Span{d, d}, GapBars, reasonBars})
			run = &gaps[len(gaps)-1].Span
			continue
		}
		run.End = d
	}
	return MergeGaps(gaps)
}
