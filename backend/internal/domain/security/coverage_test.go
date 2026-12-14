package security

import (
	"reflect"
	"testing"
	"time"
)

func TestInitialSpan(t *testing.T) {
	e := day(2024, 12, 18)
	listed := func(d time.Time) *time.Time { return &d }
	cases := []struct {
		name   string
		req    Span
		listed *time.Time
		want   Span
		ok     bool
	}{
		{"one day request, no listing date", Span{e, e}, nil, Span{e.AddDate(0, 0, -420), e}, true},
		{"unset request start", Span{End: e}, nil, Span{e.AddDate(0, 0, -420), e}, true},
		{"request starts inside the window", Span{day(2024, 12, 1), e}, nil, Span{e.AddDate(0, 0, -420), e}, true},
		{"explicit earlier start deepens history", Span{day(2022, 3, 1), e}, nil, Span{day(2022, 3, 1), e}, true},
		{"listing date inside the window", Span{e, e}, listed(day(2024, 6, 3)), Span{day(2024, 6, 3), e}, true},
		{"listing date before the window", Span{e, e}, listed(day(2010, 1, 4)), Span{e.AddDate(0, 0, -420), e}, true},
		{"listing date caps an earlier request", Span{day(2022, 3, 1), e}, listed(day(2023, 9, 1)), Span{day(2023, 9, 1), e}, true},
		{"listed on E", Span{e, e}, listed(e), Span{e, e}, true},
		{"not yet listed at E", Span{e, e}, listed(day(2024, 12, 19)), Span{}, false},
	}
	for _, c := range cases {
		got, ok := InitialSpan(c.req, e, c.listed)
		if ok != c.ok || got != c.want {
			t.Errorf("%s: InitialSpan = %v, %v; want %v, %v", c.name, got, ok, c.want, c.ok)
		}
	}
	got, ok := InitialSpan(Span{e, e}, e, nil)
	if !ok || !got.Start.Equal(e.AddDate(0, 0, -420)) || !got.End.Equal(e) {
		t.Fatal(got)
	}
	if _, ok := InitialSpan(Span{e, e}, time.Time{}, nil); ok {
		t.Error("no E, no span")
	}
}

func TestMergeSpans(t *testing.T) {
	in := []Span{
		{day(2024, 3, 10), day(2024, 3, 12)},
		{day(2024, 3, 1), day(2024, 3, 5)},
		{day(2024, 3, 6), day(2024, 3, 8)},   // adjacent to the previous one
		{day(2024, 3, 4), day(2024, 3, 4)},   // inside
		{day(2024, 3, 12), day(2024, 3, 15)}, // overlaps the first
		{day(2024, 4, 1), day(2024, 3, 1)},   // inverted, dropped
		{day(2024, 4, 3), day(2024, 4, 3)},
	}
	snapshot := append([]Span(nil), in...)
	want := []Span{
		{day(2024, 3, 1), day(2024, 3, 8)},
		{day(2024, 3, 10), day(2024, 3, 15)},
		{day(2024, 4, 3), day(2024, 4, 3)},
	}
	if got := MergeSpans(in); !reflect.DeepEqual(got, want) {
		t.Errorf("MergeSpans = %v, want %v", got, want)
	}
	if !reflect.DeepEqual(in, snapshot) {
		t.Error("MergeSpans modified its input")
	}
	if got := MergeSpans(nil); len(got) != 0 {
		t.Errorf("MergeSpans(nil) = %v", got)
	}
}

func TestExpectedTradingDays(t *testing.T) {
	us := usFixture()
	days, unknown := ExpectedTradingDays(us, Span{day(2024, 11, 25), day(2024, 12, 2)})
	want := []time.Time{day(2024, 11, 25), day(2024, 11, 26), day(2024, 11, 27), day(2024, 11, 29), day(2024, 12, 2)}
	if !reflect.DeepEqual(days, want) || len(unknown) != 0 {
		t.Errorf("days = %v, unknown = %v", days, unknown)
	}

	days, unknown = ExpectedTradingDays(us, Span{day(2023, 12, 30), day(2024, 1, 3)})
	if !reflect.DeepEqual(days, []time.Time{day(2024, 1, 1), day(2024, 1, 2), day(2024, 1, 3)}) ||
		!reflect.DeepEqual(unknown, []Span{{day(2023, 12, 30), day(2023, 12, 31)}}) {
		t.Errorf("days = %v, unknown = %v", days, unknown)
	}

	days, unknown = ExpectedTradingDays(Calendar{}, Span{day(2024, 1, 2), day(2024, 1, 5)})
	if len(days) != 0 || !reflect.DeepEqual(unknown, []Span{{day(2024, 1, 2), day(2024, 1, 5)}}) {
		t.Errorf("zero calendar: days = %v, unknown = %v", days, unknown)
	}
	if days, unknown := ExpectedTradingDays(us, Span{day(2024, 1, 5), day(2024, 1, 2)}); len(days) != 0 || len(unknown) != 0 {
		t.Errorf("empty span invented rows: %v %v", days, unknown)
	}
}

func TestMissingGaps(t *testing.T) {
	us := usFixture()
	span := Span{day(2024, 11, 25), day(2024, 12, 6)}
	have := []time.Time{
		day(2024, 11, 25), day(2024, 11, 26), day(2024, 11, 27), day(2024, 12, 4),
		day(2024, 11, 28), // a bar on a holiday is not expected, and is ignored
		day(2024, 12, 20), // outside the span
	}
	excused := []time.Time{day(2024, 12, 5)} // a confirmed suspension
	got := MissingGaps(us, span, have, excused)
	want := []Gap{
		{Span{day(2024, 11, 29), day(2024, 12, 3)}, GapBars, "no bar for expected trading days"},
		{Span{day(2024, 12, 6), day(2024, 12, 6)}, GapBars, "no bar for expected trading days"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("MissingGaps = %v\nwant %v", got, want)
	}

	// Complete coverage leaves nothing; unknown calendar days stay as calendar gaps and are never filled in.
	full := []time.Time{day(2024, 1, 1), day(2024, 1, 2), day(2024, 1, 3)}
	got = MissingGaps(us, Span{day(2023, 12, 30), day(2024, 1, 3)}, full, nil)
	wantCal := []Gap{{Span{day(2023, 12, 30), day(2023, 12, 31)}, GapCalendar, "trading calendar does not cover this range"}}
	if !reflect.DeepEqual(got, wantCal) {
		t.Errorf("calendar gap = %v, want %v", got, wantCal)
	}
	if got := MissingGaps(us, Span{day(2024, 11, 25), day(2024, 11, 27)}, []time.Time{day(2024, 11, 25), day(2024, 11, 26), day(2024, 11, 27)}, nil); len(got) != 0 {
		t.Errorf("complete span reported %v", got)
	}
}

func TestMergeGaps(t *testing.T) {
	in := []Gap{
		{Span{day(2024, 3, 8), day(2024, 3, 12)}, GapBars, "a"},
		{Span{day(2024, 3, 1), day(2024, 3, 7)}, GapBars, "a"},    // adjacent, same kind and reason
		{Span{day(2024, 3, 2), day(2024, 3, 3)}, GapActions, "a"}, // other kind stays separate
		{Span{day(2024, 3, 9), day(2024, 3, 9)}, GapBars, "b"},    // other reason stays separate
		{Span{day(2024, 5, 1), day(2024, 5, 2)}, GapCalendar, "c"},
		{Span{day(2024, 5, 2), day(2024, 5, 6)}, GapCalendar, "c"}, // overlap
	}
	want := []Gap{
		{Span{day(2024, 3, 1), day(2024, 3, 12)}, GapBars, "a"},
		{Span{day(2024, 3, 2), day(2024, 3, 3)}, GapActions, "a"},
		{Span{day(2024, 3, 9), day(2024, 3, 9)}, GapBars, "b"},
		{Span{day(2024, 5, 1), day(2024, 5, 6)}, GapCalendar, "c"},
	}
	if got := MergeGaps(in); !reflect.DeepEqual(got, want) {
		t.Errorf("MergeGaps = %v\nwant %v", got, want)
	}
}
