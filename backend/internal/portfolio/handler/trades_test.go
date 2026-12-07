package handler_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
)

// trade is the body of a confirmed trade; extra is appended inside the object.
func trade(ticker, side, quantity, price, requestID, extra string) string {
	if extra != "" {
		extra = "," + extra
	}
	return fmt.Sprintf(`{"ticker":%q,"side":%q,"quantity":%s,"price":%s,"executed_at":"2026-11-04T15:00:00+00:00","request_id":%q,"confirmed":true%s}`,
		ticker, side, quantity, price, requestID, extra)
}

// events are the change records the request caused, "event|source|reason" in order.
func (a *app) events(requestID string) []string {
	a.t.Helper()
	var out []string
	err := a.conn.Raw("SELECT event || '|' || source || '|' || reason FROM v3_plan_events WHERE jsonb_exists(refs, ?) ORDER BY id", requestID).Scan(&out).Error
	if err != nil {
		a.t.Fatal(err)
	}
	return out
}

func (a *app) recorded(requestID string, want ...string) {
	a.t.Helper()
	if got := a.events(requestID); strings.Join(got, "\n") != strings.Join(want, "\n") {
		a.t.Errorf("records of %s:\n%s\nwant:\n%s", requestID, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestTradeArguments(t *testing.T) {
	a := newApp(t, contracttest.SeededDB(t))
	before := a.dump()
	preview := a.ok("/api/trades", `{"ticker":" msft ","side":"buy","quantity":10,"price":151.5,"executed_at":"2026-11-04T10:00:00-05:00","request_id":"p","confirmed":false}`)
	expect(t, preview, "write", "false", "preview", "将记录成交：MSFT 买入 10 股，价格 151.5，时间 2026-11-04T10:00:00-05:00。确认后写入。")

	a.refused("/api/trades", `{"ticker":"MSFT"}`, 400, "missing_argument", "side")
	a.refused("/api/trades", trade("1X", "buy", "1", "1", "r", ""), 400, "invalid_ticker", "")
	a.refused("/api/trades", trade("MSFT", "hold", "1", "1", "r", ""), 400, "invalid_argument", "side 必须是 buy 或 sell")
	a.refused("/api/trades", trade("MSFT", "buy", `"1"`, "1", "r", ""), 400, "invalid_argument", "quantity 必须是数字")
	a.refused("/api/trades", trade("MSFT", "buy", "1", "0", "r", ""), 400, "invalid_argument", "price 必须大于零")
	a.refused("/api/trades", trade("MSFT", "buy", "1", "1", "r", `"fee":-1`), 400, "invalid_argument", "fee 必须大于零")
	a.refused("/api/trades", trade("MSFT", "buy", "1", "1", "", ""), 400, "invalid_argument", "request_id 必须是非空字符串")
	a.refused("/api/trades", trade("MSFT", "buy", "1", "1", "r", `"note":5`), 400, "invalid_argument", "note 必须是字符串")
	a.refused("/api/trades", trade("MSFT", "buy", "1", "1", "r", `"plan_id":"1"`), 400, "invalid_argument", "plan_id 必须是整数")
	a.refused("/api/trades", trade("MSFT", "buy", "1", "1", "r", `"plan_id":999`), 400, "invalid_argument", "plan_id 999 不存在")
	a.refused("/api/trades", trade("MSFT", "buy", "1", "1", "r", `"plan_id":1`), 400, "plan_ticker_mismatch", "plan_id 1 属于 AAA，与成交标的 MSFT 不符")
	a.refused("/api/trades", `{"ticker":"MSFT","side":"buy","quantity":1,"price":1,"executed_at":"2026-11-04T15:00:00","request_id":"r","confirmed":true}`,
		400, "invalid_argument", "executed_at 需带时区")
	status, out := a.post("/api/trades", trade("MSFT", "sell", "1", "1", "r", ""))
	if status != http.StatusBadRequest || out["error"] != "position_invalid" || out["detail"] == nil {
		t.Errorf("selling what is not held: %d %v", status, out)
	}
	a.unchanged(before)
}

// A buy without a valid plan adopts one, with levels from the latest bars.
func TestBuyAdoptsAPlan(t *testing.T) {
	a := newApp(t, contracttest.SeededDB(t))
	got := a.ok("/api/trades", trade("MSFT", "buy", "10", "151", "b1", ""))
	expect(t, got,
		"trade.ticker", "MSFT", "trade.quantity", "10.000000", "trade.price", "151.000000", "trade.fee", "0.000000",
		"trade.voided_at", "<nil>", "trade.plan_id", "<nil>",
		"plan.status", "open", "plan.kind", "adopted", "plan.origin", "host", "plan.entry_type", "next_open",
		"plan.entry_low", "149.330000", "plan.entry_high", "151.680000", "plan.stop", "145.800000",
		"plan.initial_stop", "145.800000", "plan.atr", "2.350000", "plan.target1", "161.400000", "plan.target2", "166.60",
		"plan.target3", "171.80", "plan.target_sources", "[风险的 2 倍 风险的 3 倍 风险的 4 倍]",
		"plan.valid_from", "2026-11-05", "plan.valid_until", "2026-11-11", "plan.start_session", "2026-11-04",
		"plan.thesis", "补录持仓，没有入场论点", "plan.agent_session", "web", "plan.shares", "<nil>", "plan.signal_kinds", "<nil>",
		"stop_order.price", "145.800000", "stop_order.quantity", "10.000000",
		"outcome", "<nil>", "over_cap", "<nil>", "stop_order_quantity", "<nil>")
	a.recorded("b1", "adopted|host|没有有效计划的买入，补录为已买入持仓")

	after := a.dump()
	replay := a.ok("/api/trades", trade("MSFT", "buy", "99", "1", "b1", ""))
	expect(t, replay, "trade.id", field(t, got, "trade.id"), "trade.quantity", "10.000000", "plan.id", field(t, got, "plan.id"),
		"stop_order.quantity", "10.000000")
	a.unchanged(after)

	// no bars, no levels: the position is adopted all the same
	bare := a.ok("/api/trades", trade("ZZZ", "buy", "1", "10", "b2", ""))
	expect(t, bare, "plan.status", "open", "plan.stop", "<nil>", "plan.target_sources", "<nil>", "plan.atr", "<nil>", "stop_order", "<nil>")
}

func TestBuyFillsThePendingPlanThenAdds(t *testing.T) {
	a := newApp(t, contracttest.SeededDB(t))
	got := a.ok("/api/trades", trade("NVDA", "buy", "5", "105", "n1", `"plan_id":3,"note":"追高"`))
	expect(t, got, "plan.id", "3", "plan.status", "open", "plan.start_session", "2026-11-04", "plan.reviewed_through", "<nil>",
		"trade.plan_id", "3", "trade.note", "追高", "stop_order.price", "96.000000", "stop_order.quantity", "5.000000", "over_cap", "<nil>")
	a.recorded("n1", "bought|user|买入 5.000000 股 @ 105.000000", "deviation|user|成交价 105.000000 不在入场区间 99.000000–101.000000")

	more := a.ok("/api/trades", trade("NVDA", "buy", "300", "100", "n2", ""))
	expect(t, more, "plan.status", "open", "over_cap.cap", "0.8", "stop_order.quantity", "305.000000")
	records := a.events("n2")
	if len(records) != 2 || records[0] != "added|user|加仓 300.000000 股 @ 100.000000" ||
		!strings.HasPrefix(records[1], "deviation|user|买入后仓位占比 ") || !strings.HasSuffix(records[1], "%，高于上限 80%") {
		t.Errorf("records = %v", records)
	}
	var after string
	if err := a.conn.Raw("SELECT after->>'exposure_pct' || ' ' || (after->>'cap') FROM v3_plan_events WHERE refs ? 'n2' AND event = 'deviation'").Scan(&after).Error; err != nil {
		t.Fatal(err)
	}
	if want := strings.TrimRight(field(t, more, "over_cap.pct"), "0") + " 0.8"; after != want {
		t.Errorf("stored exposure = %q, want %q", after, want)
	}
}

func TestPartialAndFinalSell(t *testing.T) {
	a := newApp(t, contracttest.SeededDB(t))
	if err := a.conn.Exec("UPDATE v3_plans SET sell_instruction = 'target', sell_quantity = 100, confirmed_stop_order = 36 WHERE id = 1").Error; err != nil {
		t.Fatal(err)
	}
	got := a.ok("/api/trades", trade("AAA", "sell", "40", "45", "s1", ""))
	expect(t, got, "plan.status", "open", "plan.sell_instruction", "target", "plan.sell_quantity", "60.000000",
		"plan.stop_quantity_stale", "true", "stop_order_quantity", "261.000000", "stop_order", "<nil>", "outcome", "<nil>")
	a.recorded("s1", "sold|user|卖出 40.000000 股 @ 45.000000", "stop_quantity_stale|user|止损单数量需改为 261 股")

	got = a.ok("/api/trades", trade("AAA", "sell", "100", "45", "s2", ""))
	expect(t, got, "plan.sell_instruction", "<nil>", "plan.sell_quantity", "<nil>", "stop_order_quantity", "161.000000")

	got = a.ok("/api/trades", trade("AAA", "sell", "161", "45", "s3", ""))
	expect(t, got, "plan.status", "closed", "plan.end_reason", "用户自行卖出", "plan.ended_session", "2026-11-04",
		"plan.outcome.exit_reason", "manual", "plan.outcome.realized_pnl", "1655.5", "plan.outcome.r_multiple", "1.57",
		"outcome.exit_reason", "manual", "outcome.r_multiple", "1.57", "outcome.entry_in_zone", "true", "stop_order_quantity", "<nil>")
	a.recorded("s3", "sold|user|卖出 161.000000 股 @ 45.000000", "closed|user|已平仓：用户自行卖出")
}

func TestTradeRollsBack(t *testing.T) {
	a := newApp(t, contracttest.SeededDB(t))
	err := a.conn.Exec(`CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected'; END $$;
	  CREATE TRIGGER refuse BEFORE INSERT ON v3_plan_events FOR EACH ROW EXECUTE FUNCTION refuse()`).Error
	if err != nil {
		t.Fatal(err)
	}
	before := a.dump()
	for _, body := range []string{
		trade("MSFT", "buy", "10", "151", "x1", ""), trade("NVDA", "buy", "5", "100", "x2", ""),
		trade("AAA", "sell", "301", "45", "x3", ""),
	} {
		if status, out := a.post("/api/trades", body); status != http.StatusInternalServerError {
			t.Errorf("%s: %d %v", body, status, out)
		}
		a.unchanged(before)
	}
}
