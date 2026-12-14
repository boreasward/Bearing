package security

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func dec(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func decPtr(s string) *decimal.Decimal { d := dec(s); return &d }

// flat is a bar whose four prices are all close.
func flat(d time.Time, close string, volume int64) Bar {
	c := dec(close)
	return Bar{TradeDate: d, Open: c, High: c, Low: c, Close: c, Volume: volume}
}

func action(ex time.Time, split string) Action {
	return Action{ExDate: ex, SplitFactor: dec(split), Active: true}
}

func mustAdjust(t *testing.T, bars []Bar, actions []Action, mode, currency string) ([]Bar, []string) {
	t.Helper()
	out, warnings, err := Adjust(bars, actions, mode, currency)
	if err != nil {
		t.Fatal(mode, err)
	}
	return out, warnings
}

// PrevClose is a per-day optional column and can go stale when the prior session's close is revised. When the
// immediately preceding trading session is in the series, its raw close from the same input decides; only a bar
// missing from the series may fall back to PrevClose. Stale prev_close must never mask the revised close (qfq, hfq).
func TestAdjustedPreviousClosePrefersInSeriesClose(t *testing.T) {
	tue, wed := day(2024, 3, 5), day(2024, 3, 6) // ex-date wed, previous weekday tue in series
	cash := action(wed, "1")
	cash.CashDividend, cash.DividendCurrency = dec("2"), "USD"
	for _, mode := range []string{ModeQFQ, ModeHFQ} {
		// Tuesday revised 100→80 while the ex-date row still carries the stale prev_close 100: the in-series close wins.
		// f = (80−2)/80 = 0.975, so qfq tuesday = 80·0.975 = 78 and hfq wednesday = 78/0.975 = 80.
		bars := []Bar{flat(tue, "80", 1), flat(wed, "78", 1)}
		bars[1].PrevClose = decPtr("100")
		got, _ := mustAdjust(t, bars, []Action{cash}, mode, "USD")
		at, want := 1, dec("80")
		if mode == ModeQFQ {
			at, want = 0, dec("78")
		}
		if !got[at].Close.Equal(want) {
			t.Errorf("%s after revision: bar %d close %s, want %s", mode, at, got[at].Close, want)
		}
	}
	// The old cutoff (Tuesday still 100): f = (100−2)/100 = 0.98, qfq tuesday = 98.
	old := []Bar{flat(tue, "100", 1), flat(wed, "78", 1)}
	old[1].PrevClose = decPtr("100")
	gotOld, _ := mustAdjust(t, old, []Action{cash}, ModeQFQ, "USD")
	if !gotOld[0].Close.Equal(dec("98")) {
		t.Errorf("before revision: qfq first bar %s, want 98", gotOld[0].Close)
	}

	// Previous weekday absent from the series (wed not stored): only PrevClose may fill the gap.
	thu := day(2024, 3, 7)
	cashThu := action(thu, "1")
	cashThu.CashDividend, cashThu.DividendCurrency = dec("2"), "USD"
	sparse := []Bar{flat(tue, "80", 1), flat(thu, "78", 1)}
	sparse[1].PrevClose = nil
	if _, _, err := Adjust(sparse, []Action{cashThu}, ModeQFQ, "USD"); !errors.Is(err, ErrIncomplete) {
		t.Errorf("gap without prev_close should stay incomplete, got %v", err)
	}
	sparse[1].PrevClose = decPtr("100")
	got, _ := mustAdjust(t, sparse, []Action{cashThu}, ModeQFQ, "USD")
	if !got[0].Close.Equal(dec("78.4")) { // f = 98/100
		t.Errorf("fallback to prev_close with wed missing: %s, want 78.4", got[0].Close)
	}
}

// AdjustWithCalendar follows the same precedence across weekends and verified full-session suspensions: the in-series
// close wins over a stale PrevClose, and only a missing prior session may use the stored value.
func TestAdjustedWithCalendarPreviousClosePrecedence(t *testing.T) {
	cal := usFixture()
	cash := func(ex time.Time) Action {
		a := action(ex, "1")
		a.CashDividend, a.DividendCurrency = dec("2"), "USD"
		return a
	}
	type step struct {
		name       string
		bars       []Bar
		ex         time.Time
		suspended  []time.Time
		wantQFQ    map[int]string
		wantHFQ    map[int]string
		incomplete bool
	}
	fri, mon, tue, thu := day(2024, 3, 8), day(2024, 3, 11), day(2024, 3, 12), day(2024, 3, 7)
	steps := []step{
		// Fri→Mon across a weekend: Monday is the ex-date and the previous session (Friday) is in the series at 80;
		// stale PrevClose 100 loses. f = 0.975.
		{name: "fri-to-mon in-series wins", bars: []Bar{flat(fri, "80", 1), flat(mon, "78", 1)}, ex: mon,
			wantQFQ: map[int]string{0: "78"}, wantHFQ: map[int]string{1: "80"}},
		// Missing previous session: Monday (the session before the Tuesday ex-date) is absent from the series, so only
		// the stored PrevClose 96 (Monday's close) may fill the gap; the in-series Friday 100 must NOT be used as the
		// previous close. f = 94/96.
		{name: "missing Monday falls back to PrevClose", bars: []Bar{flat(fri, "100", 1), flat(tue, "98", 1)}, ex: tue,
			wantQFQ: map[int]string{0: "97.916667"}, wantHFQ: map[int]string{1: "100.085106"}},
		// Genuine suspended-only fallback: Monday stays a calendar trading day and is confirmed closed only via the
		// suspended argument. Thursday and the Tuesday ex-date are in the series, Friday is missing, so the only
		// evidence for the previous session is the stored PrevClose 100. f = 0.98.
		{name: "suspended-only uses PrevClose", bars: []Bar{flat(thu, "80", 1), flat(tue, "78", 1)}, ex: tue,
			suspended: []time.Time{mon},
			wantQFQ:   map[int]string{0: "78.4"},
			wantHFQ:   map[int]string{1: "79.591837"}},
		// Same gap without the stored PrevClose: the suspension cannot be bridged.
		{name: "suspended-only without PrevClose stays incomplete", bars: []Bar{flat(thu, "80", 1), flat(tue, "78", 1)}, ex: tue,
			suspended: []time.Time{mon}, incomplete: true},
		// Missing Friday without any PrevClose: the gap cannot be bridged either.
		{name: "missing Friday without PrevClose stays incomplete", bars: []Bar{flat(thu, "80", 1), flat(tue, "78", 1)}, ex: tue,
			incomplete: true},
		// Adding Friday 80 to the suspended gap: the in-series revised close wins over the stored 100. f = 0.975.
		{name: "suspension with in-series close wins", bars: []Bar{flat(thu, "80", 1), flat(fri, "80", 1), flat(tue, "78", 1)}, ex: tue,
			suspended: []time.Time{mon},
			wantQFQ:   map[int]string{1: "78"},
			wantHFQ:   map[int]string{2: "80"}},
	}
	for _, tc := range steps {
		for _, mode := range []string{ModeQFQ, ModeHFQ} {
			want := tc.wantQFQ
			if mode == ModeHFQ {
				want = tc.wantHFQ
			}
			bars := cloneBars(tc.bars)
			if !tc.incomplete {
				for i := range bars {
					if bars[i].TradeDate.Equal(tc.ex) {
						bars[i].PrevClose = decPtr("100")
					}
				}
			}
			if tc.name == "missing Monday falls back to PrevClose" && !tc.incomplete {
				bars[len(bars)-1].PrevClose = decPtr("96")
			}
			if tc.incomplete {
				for i := range bars {
					bars[i].PrevClose = nil
				}
			}
			got, _, err := AdjustWithCalendar(bars, []Action{cash(tc.ex)}, mode, "USD", cal, tc.suspended)
			if tc.incomplete {
				if !errors.Is(err, ErrIncomplete) {
					t.Errorf("%s %s: expected ErrIncomplete, got %v", tc.name, mode, err)
				}
				continue
			}
			if err != nil {
				t.Errorf("%s %s: %v", tc.name, mode, err)
				continue
			}
			if len(got) != len(tc.bars) {
				t.Errorf("%s %s: output length %d, want %d", tc.name, mode, len(got), len(tc.bars))
				continue
			}
			for at, wantClose := range want {
				if !got[at].Close.Equal(dec(wantClose)) {
					t.Errorf("%s %s: bar %d close %s, want %s", tc.name, mode, at, got[at].Close, wantClose)
				}
			}
		}
	}
}

func TestSplitAfterWindow(t *testing.T) {
	// Yahoo returned a window that ends before the 2024-06-10 10-for-1 split, already scaled by the split.
	bars := []Bar{flat(day(2024, 6, 7), "120", 1000)}
	splits := []Action{action(day(2024, 6, 10), "10")}
	raw, err := RestoreRaw(bars, splits, Span{day(2024, 6, 3), day(2024, 6, 7)})
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) != 1 || !raw[0].Close.Equal(decimal.NewFromInt(1200)) || raw[0].Volume != 100 {
		t.Fatal(raw)
	}
	if !raw[0].Open.Equal(decimal.NewFromInt(1200)) || !raw[0].TradeDate.Equal(day(2024, 6, 7)) {
		t.Fatal(raw[0])
	}
	if !bars[0].Close.Equal(decimal.NewFromInt(120)) || bars[0].Volume != 1000 {
		t.Fatal("RestoreRaw modified its input", bars)
	}
}

func TestRestoreRaw(t *testing.T) {
	span := Span{day(2024, 6, 5), day(2024, 6, 12)}
	bars := []Bar{
		flat(day(2024, 6, 3), "10", 10), // before the target span, only used for nothing
		flat(day(2024, 6, 6), "12", 1000),
		flat(day(2024, 6, 11), "120", 1000), // after the split already: nothing to restore
		flat(day(2024, 6, 13), "125", 1000), // after the span
	}
	bars[1].PrevClose = decPtr("11.5")
	bars[1].Turnover = decPtr("12000.5")
	raw, err := RestoreRaw(bars, []Action{
		action(day(2024, 6, 10), "10"),
		{ExDate: day(2024, 6, 12), SplitFactor: dec("1"), CashDividend: dec("1"), DividendCurrency: "USD", Active: true},
		{ExDate: day(2024, 6, 8), SplitFactor: dec("100"), Active: false}, // retracted
	}, span)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) != 2 {
		t.Fatalf("rows outside the span must be dropped: %v", raw)
	}
	if !raw[0].Close.Equal(dec("120")) || raw[0].Volume != 100 || !raw[0].PrevClose.Equal(dec("115")) ||
		!raw[0].Turnover.Equal(dec("12000.5")) {
		t.Errorf("restored bar: %+v", raw[0])
	}
	if !raw[1].Close.Equal(dec("120")) || raw[1].Volume != 1000 {
		t.Errorf("bar after the split must be untouched: %+v", raw[1])
	}

	// A reverse split restores in the other direction, and the rounding comes last.
	rev, err := RestoreRaw([]Bar{flat(day(2024, 6, 7), "5", 1000)}, []Action{action(day(2024, 6, 10), "0.1")}, span)
	if err != nil {
		t.Fatalf("reverse split: %v", err)
	}
	if len(rev) != 1 || !rev[0].Close.Equal(dec("0.5")) || rev[0].Volume != 10000 {
		t.Errorf("reverse split: %v", rev)
	}
	three, err := RestoreRaw([]Bar{flat(day(2024, 6, 7), "33.333333", 5)}, []Action{action(day(2024, 6, 10), "3")}, span)
	if err != nil {
		t.Fatalf("rounding: %v", err)
	}
	if len(three) != 1 || !three[0].Close.Equal(dec("99.999999")) || three[0].Volume != 2 {
		// 5 / 3 = 1.67 -> 2
		t.Errorf("rounding: %v", three)
	}
	half, err := RestoreRaw([]Bar{flat(day(2024, 6, 7), "1", 5)}, []Action{action(day(2024, 6, 10), "2")}, span)
	if err != nil {
		t.Fatalf("half rounding: %v", err)
	}
	if len(half) != 1 || half[0].Volume != 3 { // 2.5 rounds away from zero
		t.Errorf("half rounding: %v", half)
	}
	// Two splits multiply before anything is rounded.
	chain, err := RestoreRaw([]Bar{flat(day(2024, 6, 5), "7", 1200)},
		[]Action{action(day(2024, 6, 6), "2"), action(day(2024, 6, 10), "3")}, span)
	if err != nil {
		t.Fatalf("chain: %v", err)
	}
	if len(chain) != 1 || !chain[0].Close.Equal(dec("42")) || chain[0].Volume != 200 {
		t.Errorf("chain: %v", chain)
	}

	// Volume that cannot be held in an int64 is an error, not a wrapped number.
	_, err = RestoreRaw([]Bar{flat(day(2024, 6, 7), "1", math.MaxInt64/2)}, []Action{action(day(2024, 6, 10), "0.001")}, span)
	if !errors.Is(err, ErrOverflow) {
		t.Errorf("overflow err = %v", err)
	}
	// Broken chains are refused.
	for name, bad := range map[string][]Action{
		"zero factor": {{ExDate: day(2024, 6, 10), SplitFactor: decimal.Zero, Active: true}},
		"duplicate":   {action(day(2024, 6, 10), "2"), action(day(2024, 6, 10), "3")},
	} {
		if _, err := RestoreRaw([]Bar{flat(day(2024, 6, 7), "1", 1)}, bad, span); !errors.Is(err, ErrInvalidAction) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestActionModes(t *testing.T) {
	d1, d2 := day(2024, 3, 4), day(2024, 3, 5)
	bars := []Bar{flat(d1, "100", 1000), flat(d2, "49", 2000)}
	bars[0].PrevClose = decPtr("98")
	bars[0].Turnover = decPtr("100000")
	// Previous close 100, cash 2, split 2 on d2.
	actions := []Action{{ExDate: d2, SplitFactor: dec("2"), CashDividend: dec("2"), DividendCurrency: "USD", Active: true}}

	raw, warnings := mustAdjust(t, bars, actions, ModeRaw, "USD")
	if len(warnings) != 0 || !raw[0].Close.Equal(dec("100")) || !raw[1].Close.Equal(dec("49")) {
		t.Errorf("raw: %v %v", raw, warnings)
	}
	raw[0].Close = dec("1")
	if !bars[0].Close.Equal(dec("100")) {
		t.Error("raw output aliases the input")
	}

	qfq, warnings := mustAdjust(t, bars, actions, ModeQFQ, "USD")
	if len(warnings) != 0 || !qfq[0].Close.Equal(dec("49")) || !qfq[1].Close.Equal(dec("49")) {
		t.Errorf("qfq: %v %v", qfq, warnings)
	}
	if !qfq[0].Open.Equal(dec("49")) || !qfq[0].PrevClose.Equal(dec("48.02")) || qfq[0].Volume != 1000 || !qfq[0].Turnover.Equal(dec("100000")) {
		t.Errorf("qfq day before: %+v", qfq[0])
	}

	split, _ := mustAdjust(t, bars, actions, ModeSplitOnly, "USD")
	if !split[0].Close.Equal(dec("50")) || split[0].Volume != 2000 || !split[1].Close.Equal(dec("49")) || split[1].Volume != 2000 {
		t.Errorf("split_only: %v", split)
	}

	hfq, _ := mustAdjust(t, bars, actions, ModeHFQ, "USD")
	if !hfq[0].Close.Equal(dec("100")) || !hfq[1].Close.Equal(dec("100")) || hfq[1].Volume != 2000 {
		t.Errorf("hfq: %v", hfq)
	}

	// An ex-date beyond the last bar has no real previous close in the series: a cash dividend or rights issue there
	// is incomplete for qfq (never computed against a stale close), while a pure split still scales every bar by 1/S.
	later := []Action{{ExDate: day(2024, 3, 6), SplitFactor: dec("1"), CashDividend: dec("4.9"), DividendCurrency: "USD", Active: true}}
	if _, _, err := Adjust(bars, later, ModeQFQ, "USD"); !errors.Is(err, ErrIncomplete) || !strings.Contains(err.Error(), "前收") {
		t.Errorf("qfq with a later cash ex-date: err = %v", err)
	}
	laterRights := []Action{{ExDate: day(2024, 3, 6), SplitFactor: dec("1"), RightsRatio: dec("0.3"), RightsPrice: decPtr("10"), Active: true}}
	if _, _, err := Adjust(bars, laterRights, ModeQFQ, "USD"); !errors.Is(err, ErrIncomplete) {
		t.Errorf("qfq with a later rights ex-date: err = %v", err)
	}
	// Even a distant ex-date (the natural full action list of a repository read) is never computed from the last close.
	far := []Action{{ExDate: day(2025, 6, 2), SplitFactor: dec("1"), CashDividend: dec("1"), DividendCurrency: "USD", Active: true}}
	if _, _, err := Adjust(bars, far, ModeQFQ, "USD"); !errors.Is(err, ErrIncomplete) {
		t.Errorf("qfq with a distant cash ex-date: err = %v", err)
	}
	// The other modes are unaffected: hfq never reaches past the last bar.
	if out, _, err := Adjust(bars, far, ModeHFQ, "USD"); err != nil || !out[1].Close.Equal(dec("49")) {
		t.Errorf("hfq with a distant ex-date: %v %v", out, err)
	}
	// A pure split after the last bar needs no previous close and still adjusts.
	laterSplit := []Action{action(day(2024, 3, 6), "2")}
	qfq, w0 := mustAdjust(t, bars, laterSplit, ModeQFQ, "USD")
	if len(w0) != 0 || !qfq[0].Close.Equal(dec("50")) || !qfq[1].Close.Equal(dec("24.5")) || qfq[1].Volume != 2000 {
		t.Errorf("qfq with a later pure split: %v %v", qfq, w0)
	}
	// An action on or before the first bar scales nothing in qfq / split_only.
	early := []Action{{ExDate: d1, SplitFactor: dec("2"), CashDividend: dec("1"), DividendCurrency: "USD", Active: true}}
	qfq, w := mustAdjust(t, bars, early, ModeQFQ, "USD")
	if len(w) != 0 || !qfq[0].Close.Equal(dec("100")) || !qfq[1].Close.Equal(dec("49")) {
		t.Errorf("early action: %v %v", qfq, w)
	}

	if _, _, err := Adjust(bars, actions, "total_return", "USD"); !errors.Is(err, ErrUnknownMode) {
		t.Errorf("unknown mode err = %v", err)
	}
	if out, _, err := Adjust(nil, actions, ModeQFQ, "USD"); err != nil || len(out) != 0 {
		t.Errorf("empty input: %v %v", out, err)
	}
	if _, _, err := Adjust([]Bar{bars[1], bars[0]}, actions, ModeQFQ, "USD"); !errors.Is(err, ErrUnsortedBars) {
		t.Errorf("unsorted err = %v", err)
	}
	if _, _, err := Adjust([]Bar{bars[0], bars[0]}, actions, ModeQFQ, "USD"); !errors.Is(err, ErrUnsortedBars) {
		t.Errorf("duplicate day err = %v", err)
	}
}

func TestRightsAndCurrency(t *testing.T) {
	// 10 for 3 rights at 10 against a close of 100: (100 + 10*0.3) / (100 * 1.3) = 103/130.
	rights := Action{ExDate: day(2024, 3, 5), SplitFactor: dec("1"), RightsRatio: dec("0.3"), RightsPrice: decPtr("10"), Active: true}
	f, warnings, err := ExRightsFactor(decPtr("100"), rights, "USD")
	want := decimal.NewFromInt(103).DivRound(decimal.NewFromInt(130), 16)
	if err != nil || len(warnings) != 0 || !f.Equal(want) {
		t.Fatalf("rights factor = %s, %v, %v; want %s", f, warnings, err, want)
	}
	bars := []Bar{flat(day(2024, 3, 4), "100", 100), flat(day(2024, 3, 5), "80", 100)}
	out, _ := mustAdjust(t, bars, []Action{rights}, ModeQFQ, "USD")
	if !out[0].Close.Equal(dec("79.230769")) { // 100 * 103/130
		t.Errorf("qfq with rights: %v", out)
	}

	// A dividend declared in another currency, or one that would leave a non-positive price, is dropped with a
	// warning and only the share-capital term 1/(S+R) remains.
	cases := []struct {
		name     string
		a        Action
		currency string
		want     string
		warn     string
	}{
		{"other currency", Action{SplitFactor: dec("2"), CashDividend: dec("2"), DividendCurrency: "CNY", Active: true}, "USD", "0.5", "CNY"},
		{"no currency", Action{SplitFactor: dec("2"), CashDividend: dec("2"), Active: true}, "HKD", "0.5", "币种"},
		{"non-positive numerator", Action{SplitFactor: dec("2"), CashDividend: dec("100"), DividendCurrency: "USD", Active: true}, "USD", "0.5", "非正"},
		{"dividend above price", Action{SplitFactor: dec("1"), CashDividend: dec("150"), DividendCurrency: "USD", Active: true}, "USD", "1", "非正"},
		{"other currency with rights", Action{SplitFactor: dec("1"), CashDividend: dec("2"), DividendCurrency: "CNY", RightsRatio: dec("0.3"), RightsPrice: decPtr("10"), Active: true}, "USD",
			decimal.NewFromInt(1).DivRound(dec("1.3"), 16).String(), "CNY"},
	}
	for _, c := range cases {
		f, warnings, err := ExRightsFactor(decPtr("100"), c.a, c.currency)
		if err != nil || !f.Equal(dec(c.want)) || len(warnings) != 1 || !strings.Contains(warnings[0], c.warn) {
			t.Errorf("%s: factor = %s, warnings = %v, err = %v; want %s", c.name, f, warnings, err, c.want)
		}
		if f.Sign() <= 0 {
			t.Errorf("%s: factor must stay positive", c.name)
		}
	}

	// The same through Adjust, with the warning naming the ex-date.
	bars = []Bar{flat(day(2024, 3, 4), "100", 100), flat(day(2024, 3, 5), "49", 100)}
	out, warnings = mustAdjust(t, bars, []Action{{ExDate: day(2024, 3, 5), SplitFactor: dec("2"), CashDividend: dec("2"), DividendCurrency: "CNY", Active: true}}, ModeQFQ, "USD")
	if len(warnings) != 1 || !strings.Contains(warnings[0], "2024-03-05") || !out[0].Close.Equal(dec("50")) {
		t.Errorf("adjust with currency mismatch: %v %v", out, warnings)
	}
}

func TestInactiveAndIncomplete(t *testing.T) {
	d1, d2, d3 := day(2024, 3, 4), day(2024, 3, 5), day(2024, 3, 6)
	bars := []Bar{flat(d1, "100", 100), flat(d2, "98", 100), flat(d3, "99", 100)}

	// A retracted event is removed first, even when it carries values that would fail validation.
	retracted := []Action{{ExDate: d2, SplitFactor: decimal.Zero, Active: false}}
	for _, mode := range []string{ModeQFQ, ModeHFQ, ModeSplitOnly} {
		out, warnings := mustAdjust(t, bars, retracted, mode, "USD")
		if len(warnings) != 0 || !out[0].Close.Equal(dec("100")) || !out[2].Close.Equal(dec("99")) {
			t.Errorf("%s with a retracted action: %v %v", mode, out, warnings)
		}
	}

	// Same-day split and cash are one action and one factor: (100-1)/(100*2).
	merged := []Action{{ExDate: d2, SplitFactor: dec("2"), CashDividend: dec("1"), DividendCurrency: "USD", Active: true}}
	out, _ := mustAdjust(t, bars, merged, ModeQFQ, "USD")
	if !out[0].Close.Equal(dec("49.5")) {
		t.Errorf("merged split and cash: %v", out)
	}
	// Input order does not matter; two active actions on one ex-date are ambiguous.
	later := Action{ExDate: d3, SplitFactor: dec("2"), Active: true}
	out, _ = mustAdjust(t, bars, []Action{later, action(d2, "2")}, ModeSplitOnly, "USD")
	if !out[0].Close.Equal(dec("25")) || out[0].Volume != 400 || !out[1].Close.Equal(dec("49")) || !out[2].Close.Equal(dec("99")) {
		t.Errorf("unordered actions: %v", out)
	}
	if _, _, err := Adjust(bars, []Action{action(d2, "2"), action(d2, "3")}, ModeQFQ, "USD"); !errors.Is(err, ErrInvalidAction) {
		t.Errorf("duplicate ex-date err = %v", err)
	}
	for name, bad := range map[string]Action{
		"zero factor":     {ExDate: d2, SplitFactor: decimal.Zero, Active: true},
		"negative cash":   {ExDate: d2, SplitFactor: dec("1"), CashDividend: dec("-1"), DividendCurrency: "USD", Active: true},
		"negative rights": {ExDate: d2, SplitFactor: dec("1"), RightsRatio: dec("-0.1"), RightsPrice: decPtr("1"), Active: true},
		"negative price":  {ExDate: d2, SplitFactor: dec("1"), RightsRatio: dec("0.1"), RightsPrice: decPtr("-1"), Active: true},
	} {
		if _, _, err := Adjust(bars, []Action{bad}, ModeQFQ, "USD"); !errors.Is(err, ErrInvalidAction) {
			t.Errorf("%s: err = %v", name, err)
		}
	}

	// Missing rights price: incomplete, with the reason spelled out.
	noPrice := []Action{{ExDate: d2, SplitFactor: dec("1"), RightsRatio: dec("0.3"), Active: true}}
	_, _, err := Adjust(bars, noPrice, ModeQFQ, "USD")
	if !errors.Is(err, ErrIncomplete) || !strings.Contains(err.Error(), "配股价") {
		t.Errorf("missing rights price err = %v", err)
	}

	// Missing previous close: a cash dividend on the first bar's day under hfq has no close before it.
	first := []Action{{ExDate: d1, SplitFactor: dec("1"), CashDividend: dec("1"), DividendCurrency: "USD", Active: true}}
	_, _, err = Adjust(bars, first, ModeHFQ, "USD")
	if !errors.Is(err, ErrIncomplete) || !strings.Contains(err.Error(), "前收") {
		t.Errorf("missing previous close err = %v", err)
	}
	// ...but a pure split needs no previous close at all.
	out, _ = mustAdjust(t, bars, []Action{action(d1, "2")}, ModeHFQ, "USD")
	if !out[0].Close.Equal(dec("200")) || !out[2].Close.Equal(dec("198")) {
		t.Errorf("hfq with a split on the first day: %v", out)
	}
	if _, _, err := ExRightsFactor(nil, merged[0], "USD"); !errors.Is(err, ErrIncomplete) {
		t.Errorf("nil previous close err = %v", err)
	}

	// The int64 volume of split_only is range checked as well.
	huge := []Bar{flat(d1, "100", math.MaxInt64/2), flat(d2, "100", 1)}
	if _, _, err := Adjust(huge, []Action{action(d2, "4")}, ModeSplitOnly, "USD"); !errors.Is(err, ErrOverflow) {
		t.Errorf("overflow err = %v", err)
	}
}

func TestAdjustmentVerifiedPreviousClose(t *testing.T) {
	mon, wed := day(2024, 3, 4), day(2024, 3, 6)
	cash := action(wed, "1")
	cash.CashDividend, cash.DividendCurrency = dec("2"), "USD"
	for _, mode := range []string{ModeQFQ, ModeHFQ} {
		for _, next := range []time.Time{wed, wed.AddDate(0, 0, 1)} {
			bars := []Bar{flat(mon, "100", 1), flat(next, "78", 1)}
			if _, _, err := Adjust(bars, []Action{cash}, mode, "USD"); !errors.Is(err, ErrIncomplete) {
				t.Errorf("%s accepted missing prior session, next %s: %v", mode, next, err)
			}
		}
		for _, prev := range []time.Time{mon, mon.AddDate(0, 0, -10)} {
			bars := []Bar{flat(prev, "100", 1), flat(wed, "78", 1)}
			bars[1].PrevClose = decPtr("80") // independently verified, including after holidays or confirmed suspension
			got, _ := mustAdjust(t, bars, []Action{cash}, mode, "USD")
			if mode == ModeQFQ && !got[0].Close.Equal(dec("97.5")) || mode == ModeHFQ && !got[1].Close.Equal(dec("80")) {
				t.Errorf("%s ignored certified close: %v", mode, got)
			}
		}
		cash.ExDate = mon
		mustAdjust(t, []Bar{flat(mon.AddDate(0, 0, -3), "80", 1), flat(mon, "78", 1)}, []Action{cash}, mode, "USD")
		cash.ExDate = wed
	}
}
func TestSplitOnlyReverseHalfAndOverflow(t *testing.T) {
	bars := []Bar{flat(day(2024, 3, 4), "12", 5)}
	ex := day(2024, 3, 5)
	got, _ := mustAdjust(t, bars, []Action{action(ex, "0.5")}, ModeSplitOnly, "USD")
	if got[0].Volume != 3 || !got[0].Close.Equal(dec("24")) {
		t.Fatal(got)
	}
	bars[0].Volume = math.MaxInt64
	if _, _, err := Adjust(bars, []Action{action(ex, "0.5"), action(ex.AddDate(0, 0, 1), "3")}, ModeSplitOnly, "USD"); !errors.Is(err, ErrOverflow) {
		t.Fatal(err)
	}
}
func TestStrictJSONAndStableOHLC(t *testing.T) {
	for _, doc := range []string{"{}]", "{}}", "{}{}"} {
		var v struct{}
		if decodeStrict([]byte(doc), &v) == nil {
			t.Errorf("accepted %q", doc)
		}
	}
	for i := 0; i < 64; i++ {
		err := Validate(ID{Market: MarketUS}, Bar{TradeDate: day(2024, 3, 4)}, day(2024, 3, 5))
		if err == nil || !strings.Contains(err.Error(), "open") {
			t.Fatalf("non-deterministic error: %v", err)
		}
	}
}
func BenchmarkAdjustmentLongHistory(b *testing.B) {
	var bars []Bar
	var events []Action
	for i := 0; i < 5000; i++ {
		d := day(2000, 1, 1).AddDate(0, 0, i)
		bars = append(bars, flat(d, "100", 100))
		if i%25 == 0 {
			events = append(events, action(d, "1"))
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := Adjust(bars, events, ModeHFQ, "USD"); err != nil {
			b.Fatal(err)
		}
	}
}
