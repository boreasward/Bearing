package execport_test

// Ported from tests/test_workbench_plans.py, test_targets.py, test_execution_basis.py and test_workbench_positions.py.

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/backtest/execport"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
)

func d(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func pd(s string) *decimal.Decimal { v := d(s); return &v }

func day(m time.Month, n int) time.Time { return time.Date(2026, m, n, 0, 0, 0, 0, time.UTC) }

func texts(values ...decimal.Decimal) []string {
	var out []string
	for _, v := range values {
		out = append(out, indicators.Text(v))
	}
	return out
}

func want[T any](t *testing.T, got, expected T) {
	t.Helper()
	if !reflect.DeepEqual(got, expected) {
		t.Errorf("got %v, want %v", got, expected)
	}
}

// ---------------------------------------------------------------- plan levels

func TestRuleLevelsRoundHalfUp(t *testing.T) {
	l := execport.RuleLevels(d("100"), d("3"))
	want(t, texts(l.EntryLow, l.EntryHigh, l.Stop, l.Target1), []string{"98.50", "101.50", "94.00", "112.00"})
	l = execport.RuleLevels(d("10.005"), d("0.01"))
	want(t, texts(l.EntryLow, l.EntryHigh, l.Stop, l.Target1), []string{"10.00", "10.01", "9.99", "10.05"})
}

func TestValidity(t *testing.T) {
	from, until := execport.Validity(day(11, 25), execport.ValidSessions)
	want(t, []time.Time{from, until}, []time.Time{day(11, 27), day(12, 1)})
	from, until = execport.Validity(day(11, 25), 5)
	want(t, []time.Time{from, until}, []time.Time{day(11, 27), day(12, 3)})
}

func TestEarningsFlags(t *testing.T) {
	known := func(on time.Time) *execport.Earnings { return &execport.Earnings{Status: "known", Date: &on} }
	farAway := day(12, 25)
	for name, c := range map[string]struct {
		row               *execport.Earnings
		invalid, warnings []string
	}{
		"in validity":      {known(day(10, 23)), []string{"earnings_in_validity"}, []string{}},
		"within ten":       {known(day(11, 2)), []string{}, []string{"earnings_within_10d"}},
		"the tenth":        {known(day(11, 4)), []string{}, []string{"earnings_within_10d"}},
		"no row":           {nil, []string{}, []string{"earnings_unknown"}},
		"unknown":          {&execport.Earnings{Status: "unknown"}, []string{}, []string{"earnings_unknown"}},
		"already reported": {known(day(10, 15)), []string{}, []string{"earnings_unknown"}},
		"far away":         {&execport.Earnings{Status: "known", Date: &farAway}, []string{}, []string{}},
	} {
		invalid, warnings := execport.EarningsFlags(c.row, day(10, 21), day(10, 22), day(10, 26))
		if !reflect.DeepEqual(invalid, c.invalid) || !reflect.DeepEqual(warnings, c.warnings) {
			t.Errorf("%s: %v %v", name, invalid, warnings)
		}
	}
}

var params = execport.SizingParams{RiskPct: 0.01, SingleCap: 0.25, TotalCap: 0.8}

func size(equity string, change func(*execport.SizeInput)) (execport.Sizing, []string) {
	in := execport.SizeInput{RefPrice: d("100"), Stop: d("94"), EntryHigh: d("101.5"), TickerValue: d("0"),
		TotalValue: d("0"), Params: params}
	if equity != "" {
		in.Snapshot = &execport.Snapshot{AsOf: day(10, 20), Equity: d(equity)}
	}
	if change != nil {
		change(&in)
	}
	return execport.Size(in)
}

// capped is the CAPPED fixture: equity 10000, stop 96, entry high 101, total cap 0.8.
func capped(change func(*execport.SizeInput)) (execport.Sizing, []string) {
	return size("10000", func(in *execport.SizeInput) {
		in.Stop, in.EntryHigh = d("96"), d("101")
		if change != nil {
			change(in)
		}
	})
}

func shares(s execport.Sizing) int {
	if s.Shares == nil {
		return -1
	}
	return *s.Shares
}

func amount(v *indicators.Dec) string {
	if v == nil {
		return "-"
	}
	return v.D().String()
}

func TestSize(t *testing.T) {
	s, invalid := size("100000", nil)
	want(t, []any{shares(s), s.Status, len(invalid), s.Short, amount(s.ShortAmount), s.PerShareRisk.D().String()},
		[]any{166, "sized", 0, false, "-", "6"})

	s, _ = size("10000", func(in *execport.SizeInput) { in.Stop, in.EntryHigh = d("99.9"), d("100.1") })
	want(t, []any{shares(s), s.Status, *s.AppliedCap}, []any{24, "capped", "single"})

	s, invalid = capped(func(in *execport.SizeInput) { in.TotalValue = d("7800") })
	want(t, []any{shares(s), len(invalid), s.Short, amount(s.ShortAmount)}, []any{24, 0, true, "2224"})

	s, _ = capped(func(in *execport.SizeInput) { in.Cash = pd("1000") })
	want(t, []any{s.Short, amount(s.ShortAmount)}, []any{true, "1424"})

	s, _ = capped(nil)
	want(t, []any{shares(s), s.Short, amount(s.ShortAmount)}, []any{24, false, "-"})

	s, _ = capped(func(in *execport.SizeInput) { in.TotalValue, in.Cash = d("7800"), pd("100") })
	want(t, amount(s.ShortAmount), "2324")

	s, invalid = capped(func(in *execport.SizeInput) { in.TickerValue = d("2500") })
	want(t, []any{invalid, s.Status, s.Short, amount(s.ShortAmount)}, []any{[]string{"no_room"}, "no_room", false, "-"})

	s, invalid = size("100000", func(in *execport.SizeInput) { in.TotalValue = d("100000") })
	want(t, []any{shares(s), len(invalid), s.Short}, []any{166, 0, true})

	s, invalid = size("", nil)
	want(t, []any{s.Status, shares(s), len(invalid), s.PerShareRisk.D().String(), s.Short},
		[]any{"no_equity", -1, 0, "6", false})
}

// ---------------------------------------------------------------- targets

var levelText = map[string]string{"swing_high": "波段高点", "gap_top": "缺口上沿", "ma20": "20 日线"}

func levels(pairs ...string) []execport.Level {
	var out []execport.Level
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, execport.Level{Price: d(pairs[i]), Kind: pairs[i+1]})
	}
	return out
}

func signal(t *testing.T, stop string, found []execport.Level) execport.SignalPlan {
	t.Helper()
	plan, err := execport.SignalLevels(d("100"), d("2"), d(stop), found, levelText)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func targets(a, b, c indicators.Dec) []string { return texts(a.D(), b.D(), c.D()) }

func TestSignalLevels(t *testing.T) {
	p := signal(t, "96", levels("103", "swing_high", "112", "gap_top", "99", "ma20"))
	want(t, texts(p.EntryLow.D(), p.EntryHigh.D(), p.Stop.D(), p.Risk.D()), []string{"99.00", "101.00", "96.00", "4.00"})
	want(t, targets(p.Target1, p.Target2, p.Target3), []string{"112.00", "116.00", "120.00"})
	want(t, p.TargetSources, []string{"缺口上沿", "风险的 4 倍", "风险的 5 倍"})
	want(t, amount(p.NearResistance), "103")

	p = signal(t, "96", nil)
	want(t, targets(p.Target1, p.Target2, p.Target3), []string{"108.00", "112.00", "116.00"})
	p = signal(t, "98.80", nil)
	want(t, texts(p.Stop.D(), p.Risk.D()), []string{"98.00", "2.00"})
	p = signal(t, "93", nil)
	want(t, []any{p.Warnings, indicators.Text(p.Target1.D())}, []any{[]string{"stop_far"}, "114.00"})
	p = signal(t, "96", levels("105", "swing_high", "105.50", "gap_top", "110", "swing_high"))
	want(t, texts(p.Target1.D(), p.Target2.D()), []string{"105.00", "110.00"})

	if _, err := execport.SignalLevels(d("100"), d("-5"), d("101"), nil, levelText); err == nil {
		t.Error("a stop above the close has no risk and no plan")
	}
}

func TestTrancheShares(t *testing.T) {
	var got []int
	for _, n := range []int{1, 2, 3, 9, 10} {
		got = append(got, execport.TrancheShares(n))
	}
	want(t, got, []int{0, 1, 1, 3, 3})
}

func TestAdoptedTargets(t *testing.T) {
	a := execport.AdoptedTargets(d("100"), d("100"), d("96"), d("2"), levels("103", "swing_high", "112", "gap_top"), levelText)
	want(t, targets(a.Target1, a.Target2, a.Target3), []string{"112.00", "116.00", "120.00"})
	want(t, a.TargetSources, []string{"缺口上沿", "风险的 4 倍", "风险的 5 倍"})
	a = execport.AdoptedTargets(d("100"), d("100"), d("101"), d("2"), nil, levelText)
	want(t, targets(a.Target1, a.Target2, a.Target3), []string{"108.00", "112.00", "116.00"})
	want(t, a.TargetSources, []string{"风险的 2 倍", "风险的 3 倍", "风险的 4 倍"})
	a = execport.AdoptedTargets(d("80"), d("100"), d("96"), d("2"), levels("100", "ma20", "108", "swing_high"), levelText)
	want(t, targets(a.Target1, a.Target2, a.Target3), []string{"108.00", "112.00", "116.00"})
}

// ---------------------------------------------------------------- basis

func bar(on time.Time, close string, volume int64) indicators.Bar {
	c := d(close)
	return indicators.Bar{Date: on, Open: c, High: c.Add(d("0.5")), Low: c.Sub(d("0.5")), Close: c, AdjClose: c,
		Volume: volume, SplitFactor: d("1.0")}
}

func split(on time.Time, factor string) execport.Split {
	return execport.Split{Day: on, Factor: d(factor)}
}

func TestFactorAfter(t *testing.T) {
	splits := []execport.Split{split(day(11, 3), "2"), split(day(11, 5), "3")}
	var got []string
	for n := 2; n <= 5; n++ {
		got = append(got, indicators.Text(execport.FactorAfter(splits, day(11, n))))
	}
	want(t, got, []string{"6", "3", "3", "1"})
	want(t, indicators.Text(execport.FactorAfter(nil, day(11, 2))), "1")
}

func TestBarsAsOf(t *testing.T) {
	bars := []indicators.Bar{bar(day(11, 2), "53.5", 2000), bar(day(11, 3), "52.0", 1000)}
	if got := execport.BarsAsOf(bars, nil, day(11, 2)); &got[0] != &bars[0] {
		t.Error("without a later split the input is returned as is")
	}
	moved := execport.BarsAsOf(bars, []execport.Split{split(day(11, 3), "2")}, day(11, 2))
	want(t, texts(moved[0].Close, moved[1].Close, moved[0].High, moved[0].Low, moved[0].AdjClose),
		[]string{"107.0", "104.0", "108.0", "106.0", "107.0"})
	want(t, []int64{moved[0].Volume, moved[1].Volume}, []int64{1000, 500})
	want(t, indicators.Text(bars[0].Close), "53.5") // the input is not changed

	reverse := execport.BarsAsOf([]indicators.Bar{bar(day(11, 2), "54", 100)},
		[]execport.Split{split(day(11, 3), "0.100000")}, day(11, 2))
	want(t, texts(reverse[0].Close, reverse[0].Low), []string{"5.4", "5.35"})
	want(t, reverse[0].Volume, int64(1000))

	rounded := execport.BarsAsOf([]indicators.Bar{bar(day(11, 2), "36.67", 100)},
		[]execport.Split{split(day(11, 3), "3")}, day(11, 2))
	want(t, indicators.Text(rounded[0].Close), "110.01")
}

func TestPriceAsOf(t *testing.T) {
	splits := []execport.Split{split(day(11, 3), "2")}
	want(t, texts(execport.PriceAsOf(d("50"), splits, day(11, 2)), execport.PriceAsOf(d("50"), splits, day(11, 3)),
		execport.PriceAsOf(d("53.5"), splits, day(11, 2))), []string{"100", "50", "107.0"})
}

// ---------------------------------------------------------------- positions

func trade(id int64, side, quantity, price string, on int) execport.Trade {
	return execport.Trade{ID: id, Ticker: "NVDA", Side: side, Quantity: d(quantity), Price: d(price), Fee: d("0"),
		ExecutedAt: time.Date(2026, 10, on, 15, 0, 0, 0, time.UTC)}
}

func fee(t execport.Trade, amount string) execport.Trade { t.Fee = d(amount); return t }

func build(t *testing.T, trades []execport.Trade, splits ...execport.Split) execport.Book {
	t.Helper()
	book, err := execport.Build(trades, splits)
	if err != nil {
		t.Fatal(err)
	}
	return book
}

func TestFIFO(t *testing.T) {
	book := build(t, []execport.Trade{trade(1, "buy", "10", "100", 1), trade(2, "buy", "10", "110", 2),
		trade(3, "sell", "15", "120", 3)})
	var got []string
	for _, c := range book.Closed {
		got = append(got, texts(decimal.NewFromInt(c.BuyTradeID), c.Quantity, c.RealizedPnL)...)
	}
	want(t, got, []string{"1", "10", "200", "2", "5", "50"})
	want(t, []string{book.Open[0].Quantity.String(), book.Open[0].CostPerShare.String()}, []string{"5", "110"})
	want(t, []string{book.Position.Quantity.String(), book.Position.AvgCost.String()}, []string{"5", "110"})
	want(t, book.Position.OpenedAt, time.Date(2026, 10, 2, 15, 0, 0, 0, time.UTC))
}

func TestFees(t *testing.T) {
	book := build(t, []execport.Trade{fee(trade(1, "buy", "10", "100", 1), "5"), fee(trade(2, "sell", "4", "120", 2), "2")})
	c := book.Closed[0]
	want(t, []string{c.EntryCostPerShare.String(), c.RealizedPnL.String(), book.Position.AvgCost.String()},
		[]string{"100.5", "76", "100.5"})
	book = build(t, []execport.Trade{trade(1, "buy", "1", "10", 1), trade(2, "buy", "3", "10", 2),
		fee(trade(3, "sell", "4", "10", 3), "4")})
	want(t, []string{book.Closed[0].RealizedPnL.String(), book.Closed[1].RealizedPnL.String()}, []string{"-1", "-3"})
}

func TestVoidedOrderAndEmpty(t *testing.T) {
	voided := trade(2, "sell", "10", "90", 2)
	at := time.Date(2026, 10, 30, 0, 0, 0, 0, time.UTC)
	voided.VoidedAt = &at
	book := build(t, []execport.Trade{trade(1, "buy", "10", "100", 1), voided})
	want(t, []any{len(book.Closed), book.Position.Quantity.String()}, []any{0, "10"})

	book = build(t, nil)
	want(t, []any{len(book.Closed), len(book.Open), book.Position == nil}, []any{0, 0, true})

	book = build(t, []execport.Trade{trade(3, "sell", "5", "120", 3), trade(1, "buy", "5", "100", 1)})
	want(t, book.Closed[0].SellTradeID, int64(3))
}

func TestSplits(t *testing.T) {
	four := split(day(10, 5), "4")
	book := build(t, []execport.Trade{trade(1, "buy", "10", "100", 1), trade(2, "sell", "20", "30", 6)}, four)
	c := book.Closed[0]
	want(t, []string{c.Quantity.String(), c.EntryCostPerShare.String(), c.RealizedPnL.String(),
		book.Position.Quantity.String(), book.Position.AvgCost.String()}, []string{"20", "25", "100", "20", "25"})

	book = build(t, []execport.Trade{trade(1, "buy", "10", "100", 1)}, split(day(10, 5), "2"))
	want(t, []string{book.Position.Quantity.String(), book.Position.AvgCost.String()}, []string{"20", "50"})

	book = build(t, []execport.Trade{trade(1, "buy", "10", "100", 1), trade(2, "buy", "1", "30", 5)}, four)
	want(t, book.Position.Quantity.String(), "41")
}

func TestOversoldIsAnError(t *testing.T) {
	_, err := execport.Build([]execport.Trade{trade(1, "buy", "1", "100", 1), trade(2, "sell", "2", "100", 2)}, nil)
	var position *execport.PositionError
	if !errors.As(err, &position) || position.Error() != "sell 2 exceeds the open position" {
		t.Errorf("err = %v", err)
	}
}

// The database gives NUMERIC(18,6) values; the results keep the exponents Python's Decimal arithmetic would.
func TestStoredExponentsAreKept(t *testing.T) {
	book := build(t, []execport.Trade{trade(1, "buy", "10.000000", "100.500000", 1)})
	want(t, texts(book.Position.Quantity, book.Position.AvgCost), []string{"10.000000", "100.500000"})
}
