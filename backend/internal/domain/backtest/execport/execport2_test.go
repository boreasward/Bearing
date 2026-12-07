package execport_test

// Ported from tests/test_plan_line.py, test_account.py and the hypothetical() cases of test_retrospect.py.

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/backtest/execport"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
)

func ip(n int) *int             { return &n }
func sp(s string) *string       { return &s }
func at(t time.Time) *time.Time { return &t }

func str(s *string) string {
	if s == nil {
		return "-"
	}
	return *s
}

// num renders an optional decimal by value, "-" for None.
func num(d *decimal.Decimal) string {
	if d == nil {
		return "-"
	}
	return d.String()
}

func count(n *int) int {
	if n == nil {
		return -1
	}
	return *n
}

// ohlc is a day with the prices the checks read.
func ohlc(on time.Time, open, high, low, close string) indicators.Bar {
	return indicators.Bar{Date: on, Open: d(open), High: d(high), Low: d(low), Close: d(close)}
}

func lhc(low, high, close string) *indicators.Bar {
	b := ohlc(time.Time{}, close, high, low, close)
	return &b
}

// ---------------------------------------------------------------- pending review

func pendingPlan() execport.Plan {
	return execport.Plan{Stop: pd("31.20"), ValidFrom: day(11, 3), ValidUntil: day(11, 9)}
}

func event(e *execport.Event) string {
	if e == nil {
		return "-"
	}
	return e.Event + "|" + e.Reason
}

func TestPendingCheck(t *testing.T) {
	soon := day(11, 5)
	earnings := &execport.Earnings{Status: "known", Date: &soon}
	check := func(bar *indicators.Bar, row *execport.Earnings, on time.Time) string {
		return event(execport.PendingCheck(pendingPlan(), bar, row, on))
	}
	below := lhc("30.80", "31.50", "30.95")
	want(t, check(below, nil, day(11, 3)), "invalidated|收盘 30.95 跌破止损 31.20，未买入")
	want(t, check(lhc("32", "32", "32"), nil, day(11, 9)), "expired|5 个交易日未买入")
	want(t, check(lhc("32", "32", "32"), earnings, day(11, 3)), "invalidated|财报进入有效期")
	want(t, check(below, earnings, day(11, 3)), "invalidated|收盘 30.95 跌破止损 31.20，未买入")
	want(t, check(nil, earnings, day(11, 3)), "invalidated|财报进入有效期")
	want(t, check(nil, nil, day(11, 3)), "-")
}

// The day's bar still carries the stored floats here, and Python compares a float with a Decimal exactly: a close of
// 31.2 is below a stop of 31.20, one of 0.5 is not below a stop of 0.5.
func TestPendingCheckComparesTheStoredFloatExactly(t *testing.T) {
	check := func(close float64, stop string) bool {
		plan := execport.Plan{Stop: pd(stop), ValidFrom: day(11, 3), ValidUntil: day(11, 9)}
		bar := &indicators.Bar{Close: indicators.FromFloat(close)}
		return execport.PendingCheck(plan, bar, nil, day(11, 3)) != nil
	}
	want(t, []bool{check(31.2, "31.20"), check(30.95, "30.950000"), check(0.1, "0.1"), check(0.5, "0.5")},
		[]bool{true, true, false, false})
}

// ---------------------------------------------------------------- holding checks

var (
	yesterday = day(11, 9)
	today     = day(11, 10)
)

func staged() execport.Plan {
	return execport.Plan{Stop: pd("95"), Target1: pd("110"), Target2: pd("120"), Target3: pd("130"),
		StartSession: at(yesterday)}
}

type held struct {
	plan     execport.Plan
	bar      *indicators.Bar
	session  time.Time
	quantity int
	trend    *string
	swing    *decimal.Decimal
	atr      *decimal.Decimal
}

func check(h held) execport.Holding {
	if h.session.IsZero() {
		h.session = today
	}
	if h.quantity == 0 {
		h.quantity = 9
	}
	return execport.HoldingCheck(execport.HoldingInput{Plan: h.plan, Bar: h.bar, Session: h.session,
		AvgCost: d("100"), Quantity: h.quantity, TrendBreak: h.trend, SwingLow: h.swing, ATR: h.atr})
}

func names(r execport.Holding) string {
	var out []string
	for _, e := range r.Events {
		out = append(out, e.Event)
	}
	return strings.Join(out, ",")
}

// state is (stage, stop, tranche, instruction, sell quantity).
func state(r execport.Holding) []any {
	return []any{r.Stage, num(r.Stop), count(r.TrancheShares), str(r.SellInstruction), num(r.SellQuantity)}
}

func carry(plan execport.Plan, r execport.Holding) execport.Plan {
	plan.Stop, plan.Stage, plan.TrancheShares = r.Stop, r.Stage, r.TrancheShares
	plan.SellInstruction, plan.SellQuantity = r.SellInstruction, r.SellQuantity
	return plan
}

func with(change func(*execport.Plan)) execport.Plan {
	p := staged()
	change(&p)
	return p
}

func TestStopAndTargetOnOneBarIsAStopOut(t *testing.T) {
	r := check(held{plan: staged(), bar: lhc("94", "111", "100")})
	want(t, []any{names(r), r.Unchecked}, []any{"stop_hit", false})
	want(t, state(r), []any{0, "95", -1, "-", "-"})
	want(t, r.Events[0].Reason, "最低 94.00 触及止损 95.00")
}

func TestFirstTargetSellsAThirdAndMovesTheStopToCost(t *testing.T) {
	r := check(held{plan: staged(), bar: lhc("99", "111", "108")})
	want(t, names(r), "target_hit,stop_raised")
	want(t, state(r), []any{1, "100", 3, "target", "3"})
	want(t, r.Events[0].Reason, "最高 111.00 触及第 1 目标位 110.00")
	want(t, []any{r.Events[0].Before["stage"], r.Events[0].After["stage"], r.Events[0].After["sell_shares"]}, []any{0, 1, 3})
	want(t, r.Events[1].Reason, "止损 95.00 → 100.00")
}

func TestStopWaitsWhileCostIsNotBelowTheClose(t *testing.T) {
	first := check(held{plan: staged(), bar: lhc("99", "111", "99.5")})
	want(t, []any{first.Stage, num(first.Stop), names(first)}, []any{1, "95", "target_hit"})
	second := check(held{plan: carry(staged(), first), bar: lhc("100", "104", "103"), session: day(11, 11)})
	want(t, []any{num(second.Stop), names(second)}, []any{"100", "stop_raised"})
}

func TestTwoTargetsInOneDay(t *testing.T) {
	r := check(held{plan: staged(), bar: lhc("109", "121", "120")})
	want(t, names(r), "target_hit,target2_hit,stop_raised")
	want(t, state(r), []any{2, "110", 3, "target", "6"})
	r = check(held{plan: staged(), bar: lhc("99", "121", "105")}) // closing between cost and target 1
	want(t, []any{r.Stage, num(r.Stop)}, []any{2, "100"})
}

func TestThirdTargetDoesNotSellAndThenTrails(t *testing.T) {
	base := with(func(p *execport.Plan) { p.Stage, p.Stop, p.TrancheShares = 2, pd("110"), ip(3) })
	first := check(held{plan: base, bar: lhc("121", "131", "129"), quantity: 3})
	want(t, names(first), "target3_hit,stop_raised")
	want(t, state(first), []any{3, "120", 3, "-", "-"})
	second := check(held{plan: carry(base, first), bar: lhc("127", "130", "129"), quantity: 3, swing: pd("125"),
		atr: pd("2"), session: day(11, 11)})
	want(t, []any{num(second.Stop), names(second)}, []any{"124.5", "stop_raised"})
	above := check(held{plan: base, bar: lhc("121", "131", "129"), quantity: 3, swing: pd("130"), atr: pd("2")})
	want(t, []any{above.Stage, num(above.Stop), names(above)}, []any{3, "120", "target3_hit,stop_raised"})
}

func TestSmallPositions(t *testing.T) {
	one := check(held{plan: staged(), bar: lhc("99", "121", "119"), quantity: 1})
	want(t, state(one), []any{2, "110", 0, "-", "-"})
	first := check(held{plan: staged(), bar: lhc("99", "111", "108"), quantity: 2})
	want(t, []any{num(first.SellQuantity), first.Stage}, []any{"1", 1})
	second := check(held{plan: carry(staged(), first), bar: lhc("108", "121", "120"), quantity: 2, session: day(11, 11)})
	want(t, []any{num(second.SellQuantity), second.Stage}, []any{"1", 2})
	both := check(held{plan: staged(), bar: lhc("99", "121", "120"), quantity: 2})
	want(t, []any{num(both.SellQuantity), both.Stage}, []any{"1", 2})
}

func TestTrendBreakSellsEverything(t *testing.T) {
	r := check(held{plan: staged(), bar: lhc("99", "111", "100"), trend: sp("收盘跌破波段低点 101.20")})
	want(t, []any{names(r), r.Events[0].Reason}, []any{"sell_instruction", "收盘跌破波段低点 101.20"})
	want(t, state(r), []any{0, "95", -1, "trend_broken", "-"})

	pending := with(func(p *execport.Plan) { p.SellInstruction, p.SellQuantity = sp("target"), pd("3.000000") })
	r = check(held{plan: pending, bar: lhc("99", "100", "100"), trend: sp("x")})
	want(t, []any{r.Events[0].Before["sell_instruction"], r.Events[0].Before["sell_quantity"], str(r.SellInstruction)},
		[]any{"target", 3, "trend_broken"})

	for _, kept := range []string{"thesis_broken", "trend_broken"} {
		r = check(held{plan: with(func(p *execport.Plan) { p.SellInstruction = sp(kept) }),
			bar: lhc("99", "100", "100"), trend: sp("趋势破坏")})
		want(t, []any{str(r.SellInstruction), names(r)}, []any{kept, ""})
	}
}

func TestEntryDayIgnoresTargetsAndJudgesTheStopOnTheClose(t *testing.T) {
	plan := with(func(p *execport.Plan) { p.StartSession = at(today) })
	r := check(held{plan: plan, bar: lhc("94", "111", "96")})
	want(t, []any{names(r), r.Stage, num(r.Stop)}, []any{"", 0, "95"})
	r = check(held{plan: plan, bar: lhc("94", "111", "94")})
	want(t, []any{names(r), r.Events[0].Reason}, []any{"stop_hit", "收盘 94.00 跌破止损 95.00"})
}

func TestStopNeverMovesDownAndAMissingBarChangesNothing(t *testing.T) {
	r := check(held{plan: with(func(p *execport.Plan) { p.Stage, p.Stop = 1, pd("105") }), bar: lhc("105.5", "108", "107")})
	want(t, []any{num(r.Stop), names(r)}, []any{"105", ""})
	base := with(func(p *execport.Plan) {
		p.Stage, p.Stop, p.TrancheShares, p.SellInstruction, p.SellQuantity = 1, pd("100"), ip(3), sp("target"), pd("3")
	})
	r = check(held{plan: base})
	want(t, []any{r.Unchecked, len(r.Events)}, []any{true, 0})
	want(t, state(r), []any{1, "100", 3, "target", "3"})
}

func TestTargetSellsAccumulateButNeverTheLastShare(t *testing.T) {
	r := check(held{plan: with(func(p *execport.Plan) { p.SellInstruction = sp("thesis_broken") }), bar: lhc("99", "111", "108")})
	want(t, []any{str(r.SellInstruction), num(r.SellQuantity), r.Stage, names(r)},
		[]any{"thesis_broken", "-", 1, "target_hit,stop_raised"})
	base := with(func(p *execport.Plan) {
		p.Stage, p.Stop, p.TrancheShares, p.SellInstruction, p.SellQuantity = 1, pd("100"), ip(3), sp("target"), pd("3")
	})
	r = check(held{plan: base, bar: lhc("110", "121", "120")})
	want(t, []any{r.Stage, num(r.SellQuantity)}, []any{2, "6"})
	r = check(held{plan: base, bar: lhc("110", "121", "120"), quantity: 4})
	want(t, num(r.SellQuantity), "3")
}

func TestTrancheBaseAndSharesAlreadySold(t *testing.T) {
	run := func(base *execport.Base, sold int) execport.Holding {
		return execport.HoldingCheck(execport.HoldingInput{Plan: staged(), Bar: lhc("99", "111", "108"), Session: today,
			AvgCost: d("100"), Quantity: 9, Base: base, SoldSince: sold})
	}
	r := run(&execport.Base{Unknown: true}, 0)
	want(t, []any{r.TrancheUnknown, count(r.TrancheShares), str(r.SellInstruction), r.Stage}, []any{true, -1, "-", 1})
	r = run(&execport.Base{Shares: 30}, 0)
	want(t, []any{count(r.TrancheShares), num(r.SellQuantity)}, []any{10, "8"})
	r = run(nil, 2)
	want(t, []any{count(r.TrancheShares), num(r.SellQuantity), r.Events[0].After["sell_shares"]}, []any{3, "1", 1})
	r = run(nil, 9)
	want(t, []any{str(r.SellInstruction), r.Events[0].After["sell_shares"]}, []any{"-", 0})
}

func TestStopsAreMonotoneOverARun(t *testing.T) {
	plan, session, stop := staged(), today, d("95")
	for _, step := range []struct {
		bar   *indicators.Bar
		swing *decimal.Decimal
	}{
		{lhc("99", "111", "108"), nil}, {lhc("106", "121", "120"), nil}, {lhc("115", "131", "129"), nil},
		{lhc("122", "130", "126"), pd("121")}, {lhc("121", "130", "127"), pd("110")},
	} {
		r := check(held{plan: plan, bar: step.bar, swing: step.swing, atr: pd("2"), session: session})
		if r.Stop.LessThan(stop) {
			t.Fatalf("stop went down on %s", session)
		}
		stop, plan, session = *r.Stop, carry(plan, r), session.AddDate(0, 0, 1)
	}
	want(t, []any{plan.Stage, stop.String()}, []any{3, "120.5"})
}

// ---------------------------------------------------------------- next action, split adjustment

func TestNextAction(t *testing.T) {
	position := &execport.Position{Quantity: d("151.000000")}
	open := execport.Plan{Stop: pd("100"), ConfirmedStopOrder: pd("100")}
	action := func(change func(*execport.Plan), held *execport.Position, unchecked bool) execport.Action {
		p := open
		change(&p)
		return execport.NextAction(p, held, unchecked)
	}
	line := func(a execport.Action) []any { return []any{a.Kind, a.Text, num(a.Stop), str(a.Reason)} }
	same := func(*execport.Plan) {}

	want(t, line(action(same, position, false)), []any{"hold", "继续持有", "100", "-"})
	want(t, line(action(func(p *execport.Plan) { p.StopQuantityStale = true }, position, false)),
		[]any{"stop_order", "止损单数量需改为 151 股", "100", "-"})
	want(t, action(func(p *execport.Plan) { p.StopQuantityStale, p.Stop = true, pd("104") }, position, false).Text,
		"止损单需上调至 104.00（当前挂单 100.00）")
	want(t, action(func(p *execport.Plan) { p.Stop, p.ConfirmedStopOrder = pd("100.500000"), pd("95.000000") }, position, false).Text,
		"止损单需上调至 100.50（当前挂单 95.00）")
	want(t, line(action(func(p *execport.Plan) { p.ConfirmedStopOrder = nil }, position, false)),
		[]any{"stop_order", "未确认止损单", "100", "-"})
	want(t, line(action(same, position, true)), []any{"unchecked", "缺日线，无法检查止损", "-", "-"})
	want(t, line(action(func(p *execport.Plan) { p.StopHitSession = at(today) }, position, true)),
		[]any{"stop_hit_unresolved", "止损已触及，未见卖出记录", "100", "-"})
	want(t, action(func(p *execport.Plan) { p.StopHitSession = at(today) }, nil, false).Kind, "hold")
	want(t, line(action(func(p *execport.Plan) { p.SellInstruction = sp("trend_broken") }, position, false)),
		[]any{"sell_next_open", "下次开盘卖出", "-", "趋势破坏"})
	sell := action(func(p *execport.Plan) { p.SellInstruction, p.SellQuantity, p.Stage = sp("target"), pd("30.000000"), 3 }, position, false)
	want(t, line(sell), []any{"target_sell", "下次开盘卖出 30 股（第 2 目标位）", "-", "目标位"})
	want(t, num(sell.SellQuantity), "30")
}

func TestSplitAdjust(t *testing.T) {
	plan := execport.Plan{EntryLow: pd("31.80"), EntryHigh: pd("32.10"), Stop: pd("30.00"), Target1: pd("36.00"),
		InitialStop: pd("30.00"), ConfirmedStopOrder: pd("30.00"), ATR: pd("2.00"), Shares: ip(100), SellQuantity: pd("150")}
	before, after := execport.SplitAdjust(plan, d("2"))
	text := func(m map[string]any, key string) string {
		switch v := m[key].(type) {
		case decimal.Decimal:
			return indicators.Text(v)
		case int:
			return "int " + decimal.NewFromInt(int64(v)).String()
		}
		return "-"
	}
	var got []string
	for _, key := range []string{"entry_low", "entry_high", "stop", "target1", "initial_stop", "confirmed_stop_order",
		"atr", "shares", "sell_quantity", "target2", "tranche_shares"} {
		got = append(got, text(after, key))
	}
	want(t, got, []string{"15.90", "16.05", "15.00", "18.00", "15.00", "15.00", "1.00", "200", "300", "-", "-"})
	want(t, []string{text(before, "stop"), text(before, "shares"), text(before, "sell_quantity")},
		[]string{"30.00", "int 100", "150"})
	want(t, indicators.Text(*plan.Stop), "30.00")
	if _, ok := before["target2"]; ok {
		t.Error("an absent level is not adjusted")
	}
}

func TestHeldSessions(t *testing.T) {
	want(t, []int{execport.HeldSessions(day(11, 6), day(11, 9)), execport.HeldSessions(day(11, 2), day(11, 6))}, []int{1, 4})
}

// ---------------------------------------------------------------- account

func jan(n, hour int) time.Time { return time.Date(2026, 1, n, hour, 0, 0, 0, time.UTC) }

func flow(id int64, kind, amount string, on int) execport.CashFlow {
	return execport.CashFlow{ID: id, Kind: kind, Amount: d(amount), EffectiveAt: jan(on, 15)}
}

func deal(id int64, side, qty, price string, on int, fees string) execport.Trade {
	return execport.Trade{ID: id, Ticker: "AAPL", Side: side, Quantity: d(qty), Price: d(price), Fee: d(fees),
		ExecutedAt: jan(on, 20)}
}

func ledger(t *testing.T, flows []execport.CashFlow, trades []execport.Trade, close string) execport.Ledger {
	t.Helper()
	l, err := execport.BuildLedger(flows, trades, map[string]decimal.Decimal{"AAPL": d(close)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestLedger(t *testing.T) {
	l := ledger(t, []execport.CashFlow{flow(1, "opening", "10000", 1), flow(2, "deposit", "2000", 5)},
		[]execport.Trade{deal(3, "buy", "100", "50", 10, "1"), deal(4, "sell", "40", "60", 15, "1")}, "55")
	want(t, []string{l.Opening.Amount.String(), num(l.Cash), l.MarketValue.String(), num(l.Equity), l.RealizedPnL.String()},
		[]string{"10000", "9398", "3300", "12698", "398.6"})
	p := l.Positions[0]
	want(t, []string{p.Ticker, p.Quantity.String(), p.AvgCost.String(), num(p.LastClose), num(p.MarketValue), num(p.UnrealizedPnL)},
		[]string{"AAPL", "60", "50.01", "55", "3300", "299.4"})
	want(t, num(p.UnrealizedPct), indicators.Sub(indicators.Div(d("55"), d("50.01")), d("1")).String())
	want(t, []any{l.CashNegative, len(l.Notes), l.Notes != nil}, []any{false, 0, true})
}

func TestLedgerEdges(t *testing.T) {
	early := ledger(t, []execport.CashFlow{flow(1, "opening", "10000", 10)},
		[]execport.Trade{deal(2, "buy", "100", "50", 5, "0")}, "55")
	want(t, []any{num(early.Cash), early.Positions[0].Ticker, early.RealizedPnL.String()}, []any{"10000", "AAPL", "0"})

	void := jan(6, 12)
	dead, later := flow(2, "deposit", "2000", 5), flow(3, "opening", "20000", 8)
	dead.VoidedAt, later.VoidedAt = &void, &void
	bought := deal(4, "buy", "100", "50", 10, "0")
	bought.VoidedAt = &void
	voided := ledger(t, []execport.CashFlow{flow(1, "opening", "10000", 1), dead, later}, []execport.Trade{bought}, "55")
	want(t, []any{voided.Opening.ID, num(voided.Cash), len(voided.Positions), num(voided.Equity)},
		[]any{int64(1), "10000", 0, "10000"})

	short := ledger(t, []execport.CashFlow{flow(1, "opening", "100", 1)},
		[]execport.Trade{deal(2, "buy", "200", "1", 5, "0")}, "1")
	want(t, []any{num(short.Cash), short.CashNegative, short.Notes, num(short.Equity)},
		[]any{"-100", true, []string{"现金为负，可能漏记入金"}, "100"})

	unopened := ledger(t, []execport.CashFlow{flow(2, "deposit", "2000", 1)},
		[]execport.Trade{deal(1, "buy", "100", "50", 5, "0")}, "55")
	want(t, []any{unopened.Opening == nil, num(unopened.Cash), num(unopened.Equity), unopened.MarketValue.String(), unopened.CashNegative},
		[]any{true, "-", "-", "5500", false})

	taken := ledger(t, []execport.CashFlow{flow(1, "opening", "1000", 1), flow(2, "withdrawal", "300", 2),
		flow(3, "adjustment", "-5", 3)}, nil, "1")
	want(t, num(taken.Cash), "695")

	unpriced, err := execport.BuildLedger(nil, []execport.Trade{deal(1, "buy", "1", "50", 5, "0")}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := unpriced.Positions[0]
	want(t, []string{num(p.LastClose), num(p.MarketValue), num(p.UnrealizedPnL), num(p.UnrealizedPct), unpriced.MarketValue.String()},
		[]string{"-", "-", "-", "-", "0"})
}

func TestSizingSnapshotAndReconcile(t *testing.T) {
	asOf := day(11, 4)
	latest := &execport.EquityRecord{ID: 5, AsOf: day(11, 3), Equity: d("12300")}
	opened := execport.Ledger{Opening: &execport.CashFlow{ID: 1}, Equity: pd("12698")}
	s := execport.SizingSnapshot(opened, latest, asOf)
	want(t, []any{s.ID == nil, s.AsOf, s.Equity.String(), s.Source}, []any{true, asOf, "12698", "ledger"})
	s = execport.SizingSnapshot(execport.Ledger{}, latest, asOf)
	want(t, []any{*s.ID, s.AsOf, s.Equity.String(), s.Source}, []any{int64(5), day(11, 3), "12300", "reconciliation"})
	if execport.SizingSnapshot(execport.Ledger{}, nil, asOf) != nil {
		t.Error("no opening and no reconciliation means no snapshot")
	}
	r := execport.Reconcile(d("1000"), pd("990"))
	want(t, []string{r.Reported.D().String(), amount(r.Computed), amount(r.Difference)}, []string{"1000", "990", "10"})
	want(t, amount(execport.Reconcile(d("1000"), nil).Difference), "-")
}

// ---------------------------------------------------------------- hypothetical

func simPlan(change ...func(*execport.SimPlan)) execport.SimPlan {
	p := execport.SimPlan{Session: day(11, 2), ValidUntil: day(11, 9), EntryLow: d("31.80"), EntryHigh: d("32.10"),
		Stop: pd("31.20"), InitialStop: d("31.20"), Target1: pd("34.00"), Shares: ip(100)}
	for _, c := range change {
		c(&p)
	}
	return p
}

func stagedSim(change ...func(*execport.SimPlan)) execport.SimPlan {
	three := func(p *execport.SimPlan) {
		p.Target2, p.Target3, p.Shares = pd("35.00"), pd("36.00"), ip(90)
	}
	return simPlan(append([]func(*execport.SimPlan){three}, change...)...)
}

func quiet([]indicators.Bar, *time.Time, time.Time) execport.Reading {
	return execport.Reading{ATR: pd("1.00")}
}

func run(plan execport.SimPlan, bars []indicators.Bar, opt ...func(*execport.SimInput)) execport.Simulation {
	in := execport.SimInput{Plan: plan, Bars: bars, Context: quiet}
	for _, o := range opt {
		o(&in)
	}
	return execport.Hypothetical(in)
}

func zoneFill(in *execport.SimInput) { in.ZoneFill = true }

func when(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return t.Format("01-02")
}

// outcome is (status, reason, fill day, fill price, exit day, exit price, exit reason, sessions, R).
func outcome(s execport.Simulation) []any {
	return []any{s.Status, str(s.Reason), when(s.FillSession), num(s.FillPrice), when(s.ExitSession), num(s.ExitPrice),
		str(s.ExitReason), count(s.SessionsHeld), num(s.RMultiple)}
}

func sells(s execport.Simulation) []string {
	var out []string
	for _, leg := range s.Sells {
		out = append(out, strings.Join([]string{leg.Session.Format("01-02"), leg.Price.String(),
			decimal.NewFromInt(int64(leg.Shares)).String(), str(leg.Reason)}, " "))
	}
	return out
}

func TestFillThenInitialStopGapExit(t *testing.T) {
	s := run(simPlan(), []indicators.Bar{ohlc(day(11, 3), "32.00", "32.50", "31.90", "32.00"),
		ohlc(day(11, 4), "31.00", "31.10", "30.80", "30.90")})
	want(t, outcome(s), []any{"exited", "-", "11-03", "32", "11-04", "31", "initial_stop", 1, "-1.25"})
	want(t, []any{sells(s), s.Stage, when(s.VoidSession)}, []any{[]string{"11-04 31 100 initial_stop"}, 0, "-"})
}

func TestFillRules(t *testing.T) {
	fill := func(bar indicators.Bar, opt ...func(*execport.SimInput)) execport.Simulation {
		return run(simPlan(), []indicators.Bar{bar}, opt...)
	}
	want(t, num(fill(ohlc(day(11, 3), "31.40", "31.70", "31.30", "31.50")).FillPrice), "31.4")
	want(t, num(fill(ohlc(day(11, 3), "31.40", "31.90", "31.30", "31.80"), zoneFill).FillPrice), "31.8")
	want(t, num(fill(ohlc(day(11, 3), "31.95", "32.30", "31.70", "32.00"), zoneFill).FillPrice), "31.95")
	want(t, num(fill(ohlc(day(11, 3), "32.60", "32.70", "32.00", "32.20"), zoneFill).FillPrice), "32.1")

	var below []indicators.Bar
	for n := 3; n <= 6; n++ {
		below = append(below, ohlc(day(11, n), "31.40", "31.70", "31.30", "31.50"))
	}
	s := run(simPlan(), below, zoneFill)
	want(t, []any{s.Status, str(s.Reason), when(s.FillSession), when(s.VoidSession)},
		[]any{"not_filled", "never_in_zone", "-", "-"})

	s = run(simPlan(), []indicators.Bar{ohlc(day(11, 3), "32.50", "32.80", "32.30", "32.60"),
		ohlc(day(11, 4), "31.10", "31.50", "30.80", "31.00")}, zoneFill)
	want(t, []any{s.Status, str(s.Reason), when(s.FillSession), when(s.VoidSession), num(s.RMultiple)},
		[]any{"not_filled", "close_below_stop", "-", "11-04", "-"})
}

func TestCloseBelowStopBeforeTheFillVoids(t *testing.T) {
	s := run(simPlan(), []indicators.Bar{ohlc(day(11, 3), "32.50", "32.60", "32.40", "31.00")})
	want(t, []any{str(s.Reason), when(s.VoidSession), s.Sells != nil, len(s.Sells)}, []any{"close_below_stop", "11-03", true, 0})
	filled := run(simPlan(), []indicators.Bar{ohlc(day(11, 3), "32.00", "32.50", "31.90", "32.00"),
		ohlc(day(11, 4), "32.00", "32.10", "31.00", "31.05")})
	want(t, []any{when(filled.FillSession), when(filled.VoidSession)}, []any{"11-03", "-"})
}

func stagedStopAtCost() []indicators.Bar {
	return []indicators.Bar{ohlc(day(11, 3), "32.00", "32.50", "31.90", "32.00"),
		ohlc(day(11, 4), "32.50", "34.20", "32.40", "34.00"), ohlc(day(11, 5), "34.30", "34.50", "33.00", "34.00"),
		ohlc(day(11, 6), "33.00", "33.20", "31.90", "32.10")}
}

func TestStagedExitSellsAThirdThenStopsAtCost(t *testing.T) {
	s := run(stagedSim(), stagedStopAtCost())
	want(t, outcome(s), []any{"exited", "-", "11-03", "32", "11-06", "32", "trailing_stop", 3, "0.96"})
}

func TestAllThreeTargetsThenTheTrailFollowsTheSwingLow(t *testing.T) {
	var seen []string
	var starts []string
	context := func(_ []indicators.Bar, since *time.Time, start time.Time) execport.Reading {
		seen, starts = append(seen, when(since)), append(starts, start.Format("01-02"))
		r := execport.Reading{ATR: pd("1.00")}
		if since != nil {
			r.SwingLow = pd("36.50")
		}
		return r
	}
	s := execport.Hypothetical(execport.SimInput{Plan: stagedSim(), Context: context, Bars: []indicators.Bar{
		ohlc(day(11, 3), "32.00", "32.50", "31.90", "32.00"), ohlc(day(11, 4), "32.50", "36.50", "32.40", "36.40"),
		ohlc(day(11, 5), "36.40", "36.90", "36.30", "36.80"), ohlc(day(11, 6), "36.80", "37.00", "36.20", "37.00")}})
	want(t, seen[:3], []string{"-", "-", "11-04"})
	want(t, starts[:3], []string{"11-03", "11-03", "11-03"})
	// 60 × (36.40 − 32.00) + 30 × (36.25 − 32.00) = 391.50; / (90 × 0.80) = 5.4375
	want(t, []any{s.Status, str(s.ExitReason), num(s.ExitPrice), num(s.RMultiple)},
		[]any{"exited", "trailing_stop", "36.25", "5.44"})
}

func TestTrendBreakSellsTheRestAtTheNextOpen(t *testing.T) {
	context := func(history []indicators.Bar, _ *time.Time, _ time.Time) execport.Reading {
		r := execport.Reading{ATR: pd("1.00")}
		if history[len(history)-1].Date.Equal(day(11, 4)) {
			r.TrendBreak = sp("趋势破坏：x")
		}
		return r
	}
	bars := []indicators.Bar{ohlc(day(11, 3), "32.00", "32.50", "31.90", "32.00"),
		ohlc(day(11, 4), "32.20", "32.60", "32.00", "32.30"), ohlc(day(11, 5), "32.80", "33.00", "32.70", "32.90")}
	s := execport.Hypothetical(execport.SimInput{Plan: stagedSim(), Bars: bars, Context: context})
	want(t, []any{s.Status, str(s.ExitReason), when(s.ExitSession), num(s.ExitPrice), num(s.RMultiple)},
		[]any{"exited", "trend_broken", "11-05", "32.8", "1"})
	s = execport.Hypothetical(execport.SimInput{Plan: stagedSim(), Bars: bars[:2], Context: context})
	want(t, []any{s.Status, str(s.ExitReason)}, []any{"unfinished", "-"})
}

func TestSmallPositionsInTheSimulation(t *testing.T) {
	bars := []indicators.Bar{ohlc(day(11, 3), "32.00", "32.50", "31.90", "32.00"),
		ohlc(day(11, 4), "32.50", "35.20", "32.40", "35.00"), ohlc(day(11, 5), "35.10", "35.30", "34.90", "35.20")}
	one := run(stagedSim(func(p *execport.SimPlan) { p.Shares = ip(1) }), bars)
	want(t, []any{one.Status, num(one.RMultiple)}, []any{"unfinished", "4"})
	two := run(stagedSim(func(p *execport.SimPlan) { p.Shares = ip(2) }), bars)
	want(t, num(two.RMultiple), "3.94")
}

func TestUnfinishedMarksToTheLastClose(t *testing.T) {
	s := run(simPlan(), []indicators.Bar{ohlc(day(11, 3), "32.00", "32.50", "31.90", "32.00"),
		ohlc(day(11, 4), "32.30", "32.80", "32.20", "32.80"), ohlc(day(11, 5), "32.80", "33.10", "32.70", "33.00")})
	want(t, outcome(s), []any{"unfinished", "-", "11-03", "32", "11-05", "33", "-", 2, "1.25"})
}

func TestEachSellAndTheStage(t *testing.T) {
	s := run(stagedSim(), []indicators.Bar{ohlc(day(11, 3), "32.00", "32.50", "31.90", "32.00"),
		ohlc(day(11, 4), "32.50", "34.20", "32.40", "34.00"), ohlc(day(11, 5), "34.30", "35.20", "33.00", "35.00"),
		ohlc(day(11, 6), "35.10", "35.30", "33.90", "34.50")})
	want(t, sells(s), []string{"11-05 34.3 30 target1", "11-06 35.1 30 target2", "11-06 34 30 trailing_stop"})
	// 30 × 2.30 + 30 × 3.10 + 30 × 2.00 = 222; / 72 = 3.0833…
	want(t, []any{s.Stage, str(s.ExitReason), num(s.RMultiple)}, []any{2, "trailing_stop", "3.08"})
}

func TestMaxSessions(t *testing.T) {
	var bars []indicators.Bar
	for _, n := range []int{3, 4, 5, 6, 9, 10, 11, 12} {
		close := "32.00"
		if n == 10 {
			close = "32.05"
		}
		bars = append(bars, ohlc(day(11, n), "32.00", "32.30", "31.80", close))
	}
	s := run(stagedSim(), bars, func(in *execport.SimInput) { in.MaxSessions = ip(5) })
	want(t, []any{s.Status, str(s.ExitReason), count(s.SessionsHeld), when(s.ExitSession), num(s.ExitPrice), sells(s)},
		[]any{"exited", "cap", 5, "11-10", "32.05", []string{"11-10 32.05 90 cap"}})
	s = run(stagedSim(), bars)
	want(t, []any{s.Status, count(s.SessionsHeld)}, []any{"unfinished", 7})
}

func TestBarsAreWalkedInDateOrderAndNoSharesMeansThree(t *testing.T) {
	bars := stagedStopAtCost()
	reflect.Swapper(bars)(0, 3)
	s := run(stagedSim(func(p *execport.SimPlan) { p.Shares = nil }), bars)
	want(t, sells(s), []string{"11-05 34.3 1 target1", "11-06 32 2 trailing_stop"})
}
