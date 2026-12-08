package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/portfolio"
)

type app struct {
	t    *testing.T
	conn *gorm.DB
	http http.Handler
	last []byte // the body of the latest post
}

func newApp(t *testing.T, conn *gorm.DB) *app {
	t.Helper()
	return &app{t: t, conn: conn, http: portfolio.New(portfolio.Deps{
		DB: conn, Now: func() time.Time { return contracttest.SeedNow },
		Assistant: func() (config.Assistant, error) { return config.DefaultAssistant(), nil },
	})}
}

// post sends a write and returns the status and the decoded body (nil when it is not JSON).
func (a *app) post(path, body string) (int, map[string]any) {
	a.t.Helper()
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	a.http.ServeHTTP(recorder, request)
	a.last = recorder.Body.Bytes()
	var out map[string]any
	_ = json.Unmarshal(recorder.Body.Bytes(), &out)
	return recorder.Code, out
}

// ok sends a write that must succeed.
func (a *app) ok(path, body string) map[string]any {
	a.t.Helper()
	status, out := a.post(path, body)
	if status != http.StatusOK {
		a.t.Fatalf("POST %s %s: %d %v", path, body, status, out)
	}
	return out
}

// refused sends a write that must be refused with exactly this status, error and detail ("" for none).
func (a *app) refused(path, body string, status int, code, detail string) {
	a.t.Helper()
	got, out := a.post(path, body)
	want := map[string]any{"error": code}
	if detail != "" {
		want["detail"] = detail
	}
	if got != status || fmt.Sprint(out) != fmt.Sprint(want) {
		a.t.Errorf("POST %s %s: %d %v, want %d %v", path, body, got, out, status, want)
	}
}

// dump is the rows of the six tables the writes may touch.
func (a *app) dump() string {
	a.t.Helper()
	var out strings.Builder
	for _, table := range []string{"v3_trades", "v3_cash_flows", "v3_equity", "v3_voids", "v3_plans", "v3_plan_events"} {
		var text string
		err := a.conn.Raw("SELECT coalesce(string_agg(t::text, E'\\n' ORDER BY t.id), '') FROM " + table + " t").Scan(&text).Error
		if err != nil {
			a.t.Fatal(err)
		}
		fmt.Fprintf(&out, "== %s\n%s\n", table, text)
	}
	return out.String()
}

func (a *app) unchanged(before string) {
	a.t.Helper()
	if after := a.dump(); after != before {
		a.t.Errorf("the tables changed:\n%s\n--- was ---\n%s", after, before)
	}
}

func field(t *testing.T, value any, path string) string {
	t.Helper()
	for _, key := range strings.Split(path, ".") {
		object, ok := value.(map[string]any)
		if !ok {
			t.Fatalf("no %s in %v", path, value)
		}
		value = object[key]
	}
	return fmt.Sprint(value)
}

func expect(t *testing.T, body map[string]any, pairs ...string) {
	t.Helper()
	for i := 0; i < len(pairs); i += 2 {
		if got := field(t, body, pairs[i]); got != pairs[i+1] {
			t.Errorf("%s = %s, want %s", pairs[i], got, pairs[i+1])
		}
	}
}

func TestRequestShape(t *testing.T) {
	a := newApp(t, contracttest.SeededDB(t))
	before := a.dump()
	for _, path := range []string{"/api/cash-flows", "/api/reconcile", "/api/voids", "/api/plans/1/cancel"} {
		for _, body := range []string{"", "[1]", "{", "null"} {
			status, out := a.post(path, body)
			if status != http.StatusBadRequest || !strings.HasPrefix(fmt.Sprint(out["error"]), "invalid request: 1 validation error:") {
				t.Errorf("POST %s %q: %d %v", path, body, status, out)
			}
		}
	}
	status, out := a.post("/api/plans/abc/cancel", "[]")
	if status != http.StatusBadRequest || !strings.HasPrefix(fmt.Sprint(out["error"]), "invalid request: 2 validation errors:") {
		t.Errorf("bad plan id and body: %d %v", status, out)
	}
	a.refused("/api/cash-flows", `{"kind":"deposit","zzz":1,"yyy":2}`, 400, "unknown_argument", "zzz")
	a.refused("/api/cash-flows", `{"kind":"deposit","confirmed":true}`, 400, "missing_argument", "amount")
	a.refused("/api/plans/1/cancel", `{"confirmed":true,"price":1}`, 400, "unknown_argument", "price")
	a.refused("/api/plans/1/stop-order", `{}`, 400, "missing_argument", "price")
	a.unchanged(before)

	empty := newApp(t, contracttest.EmptyDB(t))
	empty.refused("/api/cash-flows", `{"bad":1}`, 404, "no_run", "")
}

func TestCashFlows(t *testing.T) {
	a := newApp(t, contracttest.SeededDB(t))
	before := a.dump()
	preview := a.ok("/api/cash-flows", `{"kind":"deposit","amount":500,"request_id":"c1","confirmed":false}`)
	expect(t, preview, "write", "false", "preview", "将记录入金 500（生效 2026-11-05T03:30:00+00:00）。确认后写入。")
	preview = a.ok("/api/cash-flows", `{"kind":"adjustment","amount":-1.5e1,"request_id":"c1","confirmed":false,"effective_at":"2026-11-04T10:00:00+08:00"}`)
	expect(t, preview, "preview", "将记录调整 -15.0（生效 2026-11-04T10:00:00+08:00）。确认后写入。")
	a.refused("/api/cash-flows", `{"kind":"gift","amount":1,"request_id":"c","confirmed":true}`, 400, "invalid_kind", "kind 需为 opening / deposit / withdrawal / adjustment")
	a.refused("/api/cash-flows", `{"kind":"deposit","amount":"5","request_id":"c","confirmed":true}`, 400, "invalid_argument", "amount 必须是数字")
	a.refused("/api/cash-flows", `{"kind":"deposit","amount":true,"request_id":"c","confirmed":true}`, 400, "invalid_argument", "amount 必须是数字")
	a.refused("/api/cash-flows", `{"kind":"deposit","amount":-5,"request_id":"c","confirmed":true}`, 400, "invalid_argument", "amount 必须大于零")
	a.refused("/api/cash-flows", `{"kind":"adjustment","amount":0,"request_id":"c","confirmed":true}`, 400, "invalid_argument", "amount 不能为零")
	a.refused("/api/cash-flows", `{"kind":"deposit","amount":5,"request_id":"","confirmed":true}`, 400, "invalid_argument", "request_id 必须是非空字符串")
	a.refused("/api/cash-flows", `{"kind":"deposit","amount":5,"request_id":"c","confirmed":1}`, 400, "invalid_argument", "confirmed 必须是布尔值")
	a.refused("/api/cash-flows", `{"kind":"deposit","amount":5,"request_id":"c","confirmed":true,"note":null}`, 400, "invalid_argument", "note 必须是字符串")
	a.refused("/api/cash-flows", `{"kind":"deposit","amount":5,"request_id":"c","confirmed":true,"effective_at":"yesterday"}`, 400, "invalid_argument", "effective_at 必须是 ISO 时间")
	a.refused("/api/cash-flows", `{"kind":"deposit","amount":5,"request_id":"c","confirmed":true,"effective_at":"2026-11-04"}`, 400, "invalid_argument", "effective_at 需带时区")
	a.refused("/api/cash-flows", `{"kind":"opening","amount":5,"request_id":"c","confirmed":true}`, 400, "opening_exists", "已有有效期初现金，要重记先作废旧的")
	a.unchanged(before)

	row := a.ok("/api/cash-flows", `{"kind":"deposit","amount":500.25,"request_id":"c1","confirmed":true,"note":"补"}`)
	expect(t, row, "kind", "deposit", "note", "补", "request_id", "c1", "effective_at", "2026-11-05T03:30:00+00:00")
	if _, listed := row["voided_at"]; listed || !strings.HasPrefix(field(t, row, "amount"), "500.25") || row["write"] != nil {
		t.Errorf("row = %v", row)
	}
	after := a.dump()
	again := a.ok("/api/cash-flows", `{"kind":"withdrawal","amount":9,"request_id":"c1","confirmed":true}`)
	expect(t, again, "id", field(t, row, "id"), "kind", "deposit")
	a.unchanged(after)
}

func TestReconcile(t *testing.T) {
	a := newApp(t, contracttest.SeededDB(t))
	before := a.dump()
	preview := a.ok("/api/reconcile", `{"equity":100200,"request_id":"e1","confirmed":false}`)
	expect(t, preview, "preview", "将记录账户对账：券商总资产 100200（截至 2026-11-04）。确认后写入。")
	a.refused("/api/reconcile", `{"equity":0,"request_id":"e1","confirmed":true}`, 400, "invalid_argument", "equity 必须大于零")
	a.refused("/api/reconcile", `{"equity":1,"request_id":"e1","confirmed":true,"as_of":"2026/11/04"}`, 400, "invalid_argument", "as_of 必须是 YYYY-MM-DD")
	a.unchanged(before)
	row := a.ok("/api/reconcile", `{"equity":100200,"request_id":"e1","confirmed":true,"as_of":"20261103"}`)
	expect(t, row, "as_of", "2026-11-03", "equity", "100200.00", "reconciliation.reported", "100200")
	if !strings.HasPrefix(field(t, row, "reconciliation.computed"), "100160.5") ||
		!strings.HasPrefix(field(t, row, "reconciliation.difference"), "39.5") {
		t.Errorf("reconciliation = %v", row["reconciliation"])
	}
}

func TestVoids(t *testing.T) {
	a := newApp(t, contracttest.SeededDB(t))
	before := a.dump()
	preview := a.ok("/api/voids", `{"kind":"trade","target_id":1,"request_id":"v1","confirmed":false,"reason":"录错"}`)
	expect(t, preview, "preview", "将作废成交记录 1（原因：录错）。确认后写入。")
	a.refused("/api/voids", `{"kind":"x","target_id":1,"request_id":"v","confirmed":true}`, 400, "invalid_kind", "kind 需为 trade 或 cash_flow")
	a.refused("/api/voids", `{"kind":"trade","target_id":1.0,"request_id":"v","confirmed":true}`, 400, "invalid_argument", "target_id 必须是整数")
	a.refused("/api/voids", `{"kind":"trade","target_id":999999,"request_id":"v","confirmed":true}`, 404, "unknown_target", "")
	a.refused("/api/voids", `{"kind":"cash_flow","target_id":999999,"request_id":"v","confirmed":true}`, 404, "unknown_target", "")
	a.unchanged(before)

	flow := a.ok("/api/cash-flows", `{"kind":"deposit","amount":5,"request_id":"c1","confirmed":true}`)
	body := fmt.Sprintf(`{"kind":"cash_flow","target_id":%s,"request_id":"v1","confirmed":true}`, field(t, flow, "id"))
	voided := a.ok("/api/voids", body)
	expect(t, voided, "void.kind", "cash_flow", "void.target_id", field(t, flow, "id"), "plan", "<nil>")
	after := a.dump()
	expect(t, a.ok("/api/voids", body), "replay", "true", "void.id", field(t, voided, "void.id"))
	a.refused("/api/voids", strings.Replace(body, `"v1"`, `"v2"`, 1), 400, "already_voided", "这条记录已被另一个请求作废")
	a.unchanged(after)

	// voiding the only buy of a holding cancels its plan
	voided = a.ok("/api/voids", `{"kind":"trade","target_id":1,"request_id":"v3","confirmed":true}`)
	expect(t, voided, "plan.ticker", "AAA", "plan.status", "cancelled", "plan.end_reason", "成交作废", "plan.ended_session", "2026-11-04")
	if plan := voided["plan"].(map[string]any); len(plan) == 0 || plan["research_id"] != nil {
		t.Errorf("plan view = %v", plan)
	} else if _, retired := plan["max_hold_sessions"]; retired {
		t.Error("plan view keeps a retired column")
	}
	replay := a.ok("/api/voids", `{"kind":"trade","target_id":1,"request_id":"v3","confirmed":true}`)
	expect(t, replay, "replay", "true", "plan", "<nil>")
}

func TestStopOrder(t *testing.T) {
	a := newApp(t, contracttest.SeededDB(t))
	before := a.dump()
	preview := a.ok("/api/plans/1/stop-order", `{"price":1,"request_id":"s1","confirmed":false}`)
	expect(t, preview, "preview", "将确认 AAA 的止损单挂单价 36.000000，持仓 301 股。确认后写入。")
	a.refused("/api/plans/999999/stop-order", `{"price":1,"request_id":"s","confirmed":false}`, 404, "unknown_plan", "")
	a.refused("/api/plans/3/stop-order", `{"price":1,"request_id":"s","confirmed":true}`, 400, "not_open", "")
	a.refused("/api/plans/1/stop-order", `{"price":35,"request_id":"s","confirmed":true}`, 400, "stop_mismatch", "挂单价需等于当前止损 36.000000")
	a.unchanged(before)
	done := a.ok("/api/plans/1/stop-order", `{"price":36,"request_id":"s1","confirmed":true}`)
	expect(t, done, "plan.confirmed_stop_order", "36.000000", "plan.stop_quantity_stale", "false",
		"event.event", "stop_order_confirmed", "event.reason", "已确认挂单，价位 36，数量 301 股",
		"event.after.confirmed_stop_order", "36", "event.source", "user")
	after := a.dump()
	// a replay answers before the price is looked at
	expect(t, a.ok("/api/plans/1/stop-order", `{"price":"x","request_id":"s1","confirmed":true}`), "replay", "true", "event.id", field(t, done, "event.id"))
	a.unchanged(after)
}

// An open plan whose position cannot be computed: Python leaves the quantity out of the preview and of the record.
func TestStopOrderWithoutPosition(t *testing.T) {
	a := newApp(t, contracttest.SeededDB(t))
	if err := a.conn.Exec("UPDATE v3_plans SET status = 'open' WHERE id = 3").Error; err != nil {
		t.Fatal(err)
	}
	preview := a.ok("/api/plans/3/stop-order", `{"price":96,"request_id":"s2","confirmed":false}`)
	expect(t, preview, "preview", "将确认 NVDA 的止损单挂单价 96.000000。确认后写入。")
	done := a.ok("/api/plans/3/stop-order", `{"price":96,"request_id":"s2","confirmed":true}`)
	expect(t, done, "plan.confirmed_stop_order", "96.000000", "event.reason", "已确认挂单，价位 96")
}

func TestRaiseStop(t *testing.T) {
	a := newApp(t, contracttest.SeededDB(t))
	before := a.dump()
	preview := a.ok("/api/plans/1/raise-stop", `{"stop":"x","request_id":"r1","confirmed":false}`)
	expect(t, preview, "preview", "将把 AAA 的止损从 36.000000 上调。确认后写入。")
	a.refused("/api/plans/999999/raise-stop", `{"stop":"x","request_id":"r","confirmed":true}`, 400, "invalid_argument", "stop 必须是数字")
	a.refused("/api/plans/3/raise-stop", `{"stop":37,"request_id":"r","confirmed":true}`, 400, "not_open", "")
	a.refused("/api/plans/1/raise-stop", `{"stop":36,"request_id":"r","confirmed":true}`, 400, "stop_not_higher", "止损只上调，不下调")
	a.refused("/api/plans/1/raise-stop", `{"stop":40,"request_id":"r","confirmed":true}`, 400, "stop_above_close", "止损需低于最新收盘 40.0")
	a.unchanged(before)
	done := a.ok("/api/plans/1/raise-stop", `{"stop":37.5,"request_id":"r1","confirmed":true}`)
	expect(t, done, "plan.stop", "37.500000", "event.reason", "用户上调止损 36.00 → 37.50", "event.before.stop", "36", "event.after.stop", "37.5")
	after := a.dump()
	expect(t, a.ok("/api/plans/1/raise-stop", `{"stop":39,"request_id":"r1","confirmed":true}`), "replay", "true")
	a.unchanged(after)
}

func TestCancel(t *testing.T) {
	a := newApp(t, contracttest.SeededDB(t))
	before := a.dump()
	preview := a.ok("/api/plans/3/cancel", `{"request_id":"x1","confirmed":false,"reason":"不等了"}`)
	expect(t, preview, "preview", "将取消计划 3（原因：不等了）。确认后写入。")
	a.refused("/api/plans/1/cancel", `{"request_id":"x","confirmed":true}`, 400, "not_pending", "")
	a.refused("/api/plans/999999/cancel", `{"request_id":"x","confirmed":true}`, 404, "unknown_plan", "")
	a.unchanged(before)
	done := a.ok("/api/plans/3/cancel", `{"request_id":"x1","confirmed":true}`)
	expect(t, done, "plan.status", "cancelled", "plan.end_reason", "用户取消", "event.before.status", "pending", "event.after.status", "cancelled")
	after := a.dump()
	expect(t, a.ok("/api/plans/3/cancel", `{"request_id":"x1","confirmed":true}`), "replay", "true")
	a.unchanged(after)
}

// A failure after the first write of a request leaves nothing behind.
func TestWritesRollBack(t *testing.T) {
	a := newApp(t, contracttest.SeededDB(t))
	err := a.conn.Exec(`CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected'; END $$;
	  CREATE TRIGGER refuse BEFORE INSERT ON v3_plan_events FOR EACH ROW EXECUTE FUNCTION refuse()`).Error
	if err != nil {
		t.Fatal(err)
	}
	before := a.dump()
	for path, body := range map[string]string{
		"/api/plans/1/stop-order": `{"price":36,"request_id":"s","confirmed":true}`,
		"/api/plans/1/raise-stop": `{"stop":37,"request_id":"r","confirmed":true}`,
		"/api/plans/3/cancel":     `{"request_id":"x","confirmed":true}`,
		"/api/voids":              `{"kind":"trade","target_id":1,"request_id":"v","confirmed":true}`,
	} {
		if status, _ := a.post(path, body); status != http.StatusInternalServerError {
			t.Errorf("POST %s: %d", path, status)
		}
		a.unchanged(before)
	}
}

func TestVoidingABuyThatLeavesAClosedPosition(t *testing.T) {
	a := newApp(t, contracttest.SeededDB(t))
	err := a.conn.Exec(`INSERT INTO v3_trades (request_id, ticker, side, quantity, price, fee, executed_at) VALUES
	  ('t-buy', 'AAA', 'buy', 100, 40, 0, '2026-10-29T15:00:00+00:00'),
	  ('t-sell', 'AAA', 'sell', 100, 45, 0, '2026-11-02T15:00:00+00:00')`).Error
	if err != nil {
		t.Fatal(err)
	}
	// seed trade 1 bought 301; without any buy the sale cannot be accounted for
	var buy int64
	if err := a.conn.Raw("SELECT id FROM v3_trades WHERE request_id = 't-buy'").Scan(&buy).Error; err != nil {
		t.Fatal(err)
	}
	a.ok("/api/voids", fmt.Sprintf(`{"kind":"trade","target_id":%d,"request_id":"v-buy","confirmed":true}`, buy))
	voided := a.ok("/api/voids", `{"kind":"trade","target_id":1,"request_id":"v-1","confirmed":false}`)
	expect(t, voided, "write", "false")
	before := a.dump()
	status, out := a.post("/api/voids", `{"kind":"trade","target_id":1,"request_id":"v-1","confirmed":true}`)
	if status != 400 || out["error"] != "position_invalid" || !strings.HasPrefix(fmt.Sprint(out["detail"]), "作废后剩余成交无法核算持仓：") {
		t.Errorf("void of the only buy under a sale: %d %v", status, out)
	}
	a.unchanged(before)

	if err := a.conn.Exec(`INSERT INTO v3_trades (request_id, ticker, side, quantity, price, fee, executed_at) VALUES
	  ('t-buy2', 'AAA', 'buy', 100, 40, 0, '2026-10-29T16:00:00+00:00')`).Error; err != nil {
		t.Fatal(err)
	}
	voided = a.ok("/api/voids", `{"kind":"trade","target_id":1,"request_id":"v-2","confirmed":true}`)
	// 100 bought at 40 and sold at 45, risk 40-36 a share
	expect(t, voided, "plan.status", "closed", "plan.end_reason", "成交作废", "plan.outcome.realized_pnl", "500",
		"plan.outcome.realized_pct", "0.125", "plan.outcome.r_multiple", "1.25", "plan.outcome.exit_reason", "manual",
		"plan.outcome.entry_in_zone", "true", "plan.outcome.r_text", "<nil>")
	var reason string
	if err := a.conn.Raw("SELECT reason FROM v3_plan_events WHERE refs ? 'v-2'").Scan(&reason).Error; err != nil {
		t.Fatal(err)
	}
	if reason != "成交作废（买入部分作废后持仓为零）" {
		t.Errorf("reason = %q", reason)
	}
}

// A form or a no-cors fetch on another page can only send these types; none of them may write.
func TestWritesRefuseBodiesThatAreNotDeclaredJSON(t *testing.T) {
	a := newApp(t, contracttest.SeededDB(t))
	before := a.dump()
	body := `{"kind":"deposit","amount":1000,"request_id":"csrf","confirmed":true,"effective_at":"2026-11-04T15:00:00+00:00"}`
	for _, contentType := range []string{"", "text/plain;charset=UTF-8", "application/x-www-form-urlencoded"} {
		for _, path := range []string{"/api/cash-flows", "/api/plans/1/cancel"} {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
			if contentType != "" {
				request.Header.Set("Content-Type", contentType)
			}
			a.http.ServeHTTP(recorder, request)
			if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "dict_type") {
				t.Errorf("%s %q: %d %s", path, contentType, recorder.Code, recorder.Body.String())
			}
		}
	}
	a.unchanged(before)
}

// Python fails on such an instant outside any refusal, so the page gets a 500; nothing is booked.
func TestPageWritesRefuseInstantsOutOfRange(t *testing.T) {
	a := newApp(t, contracttest.MCPSeededDB(t))
	before := a.dump()
	for _, at := range []string{"0001-01-01T00:00:00+14:00", "9999-12-31T23:59:59-12:00"} {
		for path, body := range map[string]string{
			"/api/cash-flows": `{"kind":"deposit","amount":5,"effective_at":"` + at + `","request_id":"far","confirmed":true}`,
			"/api/trades":     `{"ticker":"AAPL","side":"buy","quantity":1,"price":100,"executed_at":"` + at + `","request_id":"far","confirmed":true}`,
		} {
			if status, out := a.post(path, body); status != http.StatusInternalServerError {
				t.Errorf("%s %s: %d %v", path, at, status, out)
			}
		}
	}
	if a.dump() != before {
		t.Error("rows were written")
	}
}

// What psycopg can read back depends on the zone of the database session, not on the zone the instant was written in.
func TestInstantRangeFollowsTheSessionTimeZone(t *testing.T) {
	a := newApp(t, contracttest.SeededDBIn(t, "Asia/Shanghai"))
	ctx := toolCtx("chat")
	flow := func(id, at string) string {
		return a.tool("record_cash_flow", ctx, `{"kind":"deposit","amount":5,"effective_at":"`+at+`","request_id":"`+id+`","confirmed":true}`).Error
	}
	const late = "invalid_argument: timestamp too large (after year 10K): '10000-01-01 04:00:00+08'"
	if got := flow("late", "9999-12-31T20:00:00+00:00"); got != late {
		t.Errorf("late flow: %q", got)
	}
	trade := a.tool("record_trade", ctx, `{"ticker":"KO","side":"buy","quantity":1,"price":60,`+
		`"executed_at":"9999-12-31T20:00:00+00:00","request_id":"late","confirmed":true}`)
	if trade.Error != late {
		t.Errorf("late trade: %q", trade.Error)
	}
	if got := flow("bc", "0000-12-31T00:00:00+00:00"); got != "invalid_argument: effective_at 必须是 ISO 时间" {
		t.Errorf("year 0: %q", got)
	}
	if got := flow("early", "0001-01-01T00:00:00+01:00"); got != "" { // still year 1 in Shanghai
		t.Errorf("early flow: %q", got)
	}
}

// On a page write the UnicodeEncodeError reaches app.py's ValueError handler: 400 with the whole text.
func TestPageWritesRefuseLoneSurrogates(t *testing.T) {
	a := newApp(t, contracttest.MCPSeededDB(t))
	before := a.dump()
	const message = "'utf-8' codec can't encode character '\\ud800' in position 1: surrogates not allowed"
	a.refused("/api/cash-flows", `{"kind":"deposit","amount":5,"note":"x\ud800","request_id":"s","confirmed":true}`,
		http.StatusBadRequest, message, "")
	a.refused("/api/trades", `{"ticker":"AAPL","side":"buy","quantity":1,"price":100,"executed_at":"2026-11-04T15:00:00+00:00",`+
		`"request_id":"x\ud800","confirmed":true}`, http.StatusBadRequest, message, "")
	// a preview that quotes one cannot be written either; the position is in the indented answer
	for path, tc := range map[string]struct{ body, at string }{
		"/api/voids":          {`{"kind":"trade","target_id":1,"reason":"x\ud800","request_id":"p","confirmed":false}`, "48"},
		"/api/plans/1/cancel": {`{"reason":"x\ud800","request_id":"p","confirmed":false}`, "46"},
	} {
		a.refused(path, tc.body, http.StatusBadRequest,
			"'utf-8' codec can't encode character '\\ud800' in position "+tc.at+": surrogates not allowed", "")
	}
	if a.dump() != before {
		t.Error("rows were written")
	}
}

// FastAPI fails on a body it cannot parse before it validates anything, the path included.
func TestPlanWritesWithAnUnparsableBody(t *testing.T) {
	a := newApp(t, contracttest.MCPSeededDB(t))
	before := a.dump()
	for _, path := range []string{"/api/plans/1/stop-order", "/api/plans/1/raise-stop", "/api/plans/2/cancel", "/api/plans/x/cancel"} {
		a.refused(path, "{\"request_id\":\"\xff\"}", http.StatusBadRequest, "There was an error parsing the body", "")
	}
	if a.dump() != before {
		t.Error("rows were written")
	}
}
