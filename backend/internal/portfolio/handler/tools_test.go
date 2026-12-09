package handler_test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/platform/toolapi"
)

// toolCtx is the context the tool surface cases of testdata/mcp are run in.
func toolCtx(mode string) toolapi.Ctx {
	return toolapi.Ctx{Session: "2026-11-04", CutoffAt: "2026-11-05T03:30:00Z", Mode: mode, Origin: mode, AgentSession: "parity-" + mode}
}

// tool sends one tool request and returns the answer.
func (a *app) tool(name string, ctx toolapi.Ctx, args string) toolapi.Result {
	a.t.Helper()
	if ctx.KnownRefs == nil {
		ctx.KnownRefs = []string{}
	}
	body, err := json.Marshal(toolapi.Request{Ctx: ctx, Args: json.RawMessage(args)})
	if err != nil {
		a.t.Fatal(err)
	}
	status, _ := a.post("/internal/tools/"+name, string(body))
	if status != http.StatusOK {
		a.t.Fatalf("tool %s %s: status %d", name, args, status)
	}
	var out toolapi.Result
	if err := json.Unmarshal(a.last, &out); err != nil {
		a.t.Fatalf("tool %s: %v (%s)", name, err, a.last)
	}
	return out
}

func repoFile(t *testing.T, parts ...string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(append([]string{contracttest.Root(t)}, parts...)...))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestPortfolioToolsMatchFixtures(t *testing.T) {
	a := newApp(t, contracttest.MCPSeededDB(t))
	for _, tc := range []struct{ tool, args string }{
		{"get_plans", `{}`},
		{"get_account", `{}`},
		{"compute_plan_levels", `{"ticker":"msft"}`},
	} {
		out := a.tool(tc.tool, toolCtx("chat"), tc.args)
		if out.Error != "" {
			t.Fatalf("%s: %s", tc.tool, out.Error)
		}
		if err := contracttest.Equivalent(repoFile(t, "backend", "testdata", "fixtures", "tool_results", tc.tool+".json"), out.Data); err != nil {
			t.Errorf("%s differs from the fixture:\n%v", tc.tool, err)
		}
	}
	// the other filters of get_plans, and a plan id that is not there
	for args, want := range map[string]string{
		`{"ticker":"nvda"}`: "NVDA", `{"status":"open"}`: "AAPL", `{"plan_id":2}`: "NVDA",
		`{"ticker":"NVDA","status":"open"}`: "", `{"plan_id":999999}`: "", `{"status":null,"ticker":null}`: "NVDA AAPL",
	} {
		var data struct {
			Plans []struct {
				Ticker string `json:"ticker"`
				Events []any  `json:"events"`
			} `json:"plans"`
		}
		if err := json.Unmarshal(a.tool("get_plans", toolCtx("chat"), args).Data, &data); err != nil || data.Plans == nil {
			t.Fatalf("get_plans %s: %v", args, err)
		}
		var got []string
		for _, plan := range data.Plans {
			got = append(got, plan.Ticker)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("get_plans %s: %v, want %s", args, got, want)
		}
	}
	for args, want := range map[string]string{
		`{"status":"done"}`: "invalid_status: 需为 pending、open、closed、expired、invalidated、replaced、cancelled 之一",
		`{"ticker":"1"}`:    "invalid_ticker",
	} {
		if got := a.tool("get_plans", toolCtx("chat"), args).Error; got != want {
			t.Errorf("get_plans %s: %q, want %q", args, got, want)
		}
	}
}

// portfolioTools are the tools this service answers.
var portfolioTools = map[string]bool{
	"get_plans": true, "get_account": true, "compute_plan_levels": true, "save_plan": true, "save_holding_review": true,
	"record_trade": true, "record_cash_flow": true, "record_equity": true, "confirm_stop_order": true, "raise_stop": true,
	"cancel_plan": true, "void_record": true,
}

func TestPortfolioWriteToolsRefusals(t *testing.T) {
	var cases []struct {
		Mode     string          `json:"mode"`
		Tool     string          `json:"tool"`
		Args     json.RawMessage `json:"args"`
		Envelope struct {
			Error  string          `json:"error"`
			Detail json.RawMessage `json:"detail"`
		} `json:"envelope"`
	}
	if err := json.Unmarshal(repoFile(t, "backend", "testdata", "mcp", "refusals.json"), &cases); err != nil {
		t.Fatal(err)
	}
	a := newApp(t, contracttest.MCPSeededDB(t))
	ran := 0
	for _, tc := range cases {
		code, _, _ := strings.Cut(tc.Envelope.Error, ":")
		// the argument names and types and the mode are checked by the agent before it calls this service
		surface := code == "not_available_in_mode" || code == "unknown_argument" || code == "missing_argument" ||
			strings.Contains(tc.Envelope.Error, "的类型需为") || strings.Contains(tc.Envelope.Error, "由宿主计算")
		if !portfolioTools[tc.Tool] || surface {
			continue
		}
		ran++
		before := a.dump()
		out := a.tool(tc.Tool, toolCtx(tc.Mode), string(tc.Args))
		if out.Error != tc.Envelope.Error {
			t.Errorf("%s %s: error %q, want %q", tc.Tool, tc.Args, out.Error, tc.Envelope.Error)
		}
		if (len(out.Detail) == 0) != (len(tc.Envelope.Detail) == 0) {
			t.Errorf("%s %s: detail %s, want %s", tc.Tool, tc.Args, out.Detail, tc.Envelope.Detail)
		}
		if a.dump() != before {
			t.Errorf("%s %s: the refusal wrote rows", tc.Tool, tc.Args)
		}
	}
	if ran < 20 {
		t.Fatalf("only %d refusal cases ran", ran)
	}
}

// stepOf is the expected envelope and changed tables of one step of the write sequence.
func stepOf(t *testing.T, name string) (data, detail json.RawMessage, changed map[string][]string) {
	t.Helper()
	var expected struct {
		Steps []struct {
			Name     string              `json:"name"`
			Envelope toolapi.Result      `json:"envelope"`
			Changed  map[string][]string `json:"changed"`
		} `json:"steps"`
	}
	if err := json.Unmarshal(repoFile(t, "backend", "testdata", "mcp", "writes", "expected.json"), &expected); err != nil {
		t.Fatal(err)
	}
	for _, step := range expected.Steps {
		if step.Name == name {
			return step.Envelope.Data, step.Envelope.Detail, step.Changed
		}
	}
	t.Fatalf("no step %s", name)
	return nil, nil, nil
}

// mcpDB is the MCP seed plus what the write sequence has done before it saves the MSFT plan: the KO plan of its setup
// (id 3, so that the saved plan is id 4) and the day's confirm verdict.
func mcpDB(t *testing.T) *gorm.DB {
	t.Helper()
	conn := contracttest.MCPSeededDB(t)
	var sequence struct {
		SetupSQL []string `json:"setup_sql"`
	}
	if err := json.Unmarshal(repoFile(t, "backend", "testdata", "mcp", "writes", "sequence.json"), &sequence); err != nil {
		t.Fatal(err)
	}
	for _, statement := range append(sequence.SetupSQL,
		"INSERT INTO v3_verdicts (session, ticker, verdict, reasons, counter, refs, origin, agent_session) "+
			`VALUES ('2026-11-04', 'MSFT', 'confirm', '形态确认', '', '["call:1"]'::jsonb, 'brief', 'parity-brief')`) {
		if err := conn.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	return conn
}

// rows is a table as the write sequence dumps it: each row as jsonb text without ids and clock columns, sorted.
func rows(t *testing.T, conn *gorm.DB, table string) []string {
	t.Helper()
	var out []string
	if err := conn.Raw("SELECT (to_jsonb(t) - 'id' - 'created_at' - 'updated_at')::text FROM " + table + " t").Scan(&out).Error; err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

func sameRows(t *testing.T, conn *gorm.DB, table string, want []string) {
	t.Helper()
	got := rows(t, conn, table)
	sorted := append([]string{}, want...)
	sort.Strings(sorted)
	if strings.Join(got, "\n") != strings.Join(sorted, "\n") {
		t.Errorf("%s:\n got %s\nwant %s", table, strings.Join(got, "\n"), strings.Join(sorted, "\n"))
	}
}

const savePlanArgs = `{"ticker":"MSFT","thesis":"回调结束入场","invalidation":"收盘跌破止损","counter":"大盘偏弱","refs":["call:1"]}`

var planTables = []string{"v3_plans", "v3_plan_events", "v3_signals"}

func TestSavePlanAtomic(t *testing.T) {
	conn := mcpDB(t)
	a := newApp(t, conn)
	before := map[string]string{}
	for _, table := range planTables {
		before[table] = strings.Join(rows(t, conn, table), "\n")
	}

	// fail after the change record is in: the third write of the plan never happens, and the first two go with it
	injected := false
	if err := conn.Callback().Row().After("gorm:row").Register("test:fail_after_event", func(db *gorm.DB) {
		if strings.HasPrefix(db.Statement.SQL.String(), "INSERT INTO v3_plan_events") {
			injected = true
			if opened, ok := db.Statement.Dest.(*sql.Rows); ok {
				_ = opened.Close() // the insert is done; the connection must be free for the rollback
			}
			_ = db.AddError(errors.New("injected after the change record"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	out := a.tool("save_plan", toolCtx("brief"), savePlanArgs)
	if !injected || out.Error != "invalid_argument: injected after the change record" {
		t.Fatalf("injected %v, answer %q %s", injected, out.Error, out.Data)
	}
	for _, table := range planTables {
		if got := strings.Join(rows(t, conn, table), "\n"); got != before[table] {
			t.Errorf("%s changed although the call failed:\n%s", table, got)
		}
	}

	if err := conn.Callback().Row().Remove("test:fail_after_event"); err != nil {
		t.Fatal(err)
	}
	// the failed insert used up a plan id and an event id, which Python's rollback would use up as well; the sequence
	// of the expected file saved its plan as id 4
	if err := conn.Exec("SELECT setval(pg_get_serial_sequence('v3_plans', 'id'), 3, true)").Error; err != nil {
		t.Fatal(err)
	}
	out = a.tool("save_plan", toolCtx("brief"), savePlanArgs)
	if out.Error != "" {
		t.Fatal(out.Error)
	}
	data, _, changed := stepOf(t, "plan_save")
	if err := contracttest.Equivalent(data, out.Data); err != nil {
		t.Errorf("the saved plan:\n%v", err)
	}
	for _, table := range []string{"v3_plans", "v3_signals"} {
		// the expected file holds the whole table after the step; the two earlier write steps of the sequence changed
		// neither the plans nor the signals
		sameRows(t, conn, table, changed[table])
	}
	var events []string
	for _, row := range changed["v3_plan_events"] {
		if strings.Contains(row, `"plan_id": 4`) {
			events = append(events, row)
		}
	}
	sameRows(t, conn, "v3_plan_events", events)
}

func TestSavePlanRefusalSettlesSignal(t *testing.T) {
	conn := mcpDB(t)
	a := newApp(t, conn)
	if out := a.tool("save_plan", toolCtx("brief"), savePlanArgs); out.Error != "" {
		t.Fatal(out.Error)
	}
	if err := conn.Exec("UPDATE v3_signals SET outcome = NULL, outcome_reason = NULL, plan_id = NULL WHERE ticker = 'MSFT'").Error; err != nil {
		t.Fatal(err)
	}
	plans, events := rows(t, conn, "v3_plans"), rows(t, conn, "v3_plan_events")

	out := a.tool("save_plan", toolCtx("brief"), `{"ticker":"MSFT","thesis":"t","invalidation":"i"}`)
	if out.Error != "active_plan_exists: 该股票已有有效计划" {
		t.Fatalf("error %q", out.Error)
	}
	_, detail, changed := stepOf(t, "plan_refusal_settles_the_signal")
	if err := contracttest.Equivalent(detail, out.Detail); err != nil {
		t.Errorf("detail:\n%v", err)
	}
	sameRows(t, conn, "v3_signals", changed["v3_signals"])
	sameRows(t, conn, "v3_plans", plans)
	sameRows(t, conn, "v3_plan_events", events)
}

func TestSaveHoldingReview(t *testing.T) {
	conn := contracttest.MCPSeededDB(t)
	a := newApp(t, conn)
	ctx := toolCtx("brief")
	ctx.KnownRefs = []string{"call:1"}
	out := a.tool("save_holding_review", ctx, `{"plan_id":1,"verdict":"broken","reasons":"论点已不成立","refs":["call:1"]}`)
	if out.Error != "" {
		t.Fatal(out.Error)
	}
	data, _, changed := stepOf(t, "review_broken")
	var want, got struct {
		Review json.RawMessage `json:"review"`
		Plan   map[string]any  `json:"plan"`
	}
	if err := errors.Join(json.Unmarshal(data, &want), json.Unmarshal(out.Data, &got)); err != nil {
		t.Fatal(err)
	}
	if err := contracttest.Equivalent(want.Review, got.Review); err != nil {
		t.Errorf("review:\n%v", err)
	}
	if got.Plan["sell_instruction"] != "thesis_broken" {
		t.Errorf("plan %v", got.Plan["sell_instruction"])
	}
	sameRows(t, conn, "v3_holding_reviews", changed["v3_holding_reviews"])
	var event struct {
		Reason, Source, After string
	}
	if err := conn.Raw("SELECT reason, source, after::text AS after FROM v3_plan_events WHERE plan_id = 1 AND event = 'sell_instruction'").Scan(&event).Error; err != nil {
		t.Fatal(err)
	}
	if event.Reason != "论点失效" || event.Source != "agent" || event.After != `{"sell_instruction": "thesis_broken"}` {
		t.Errorf("event %+v", event)
	}
}

func TestPageWritesStillWeb(t *testing.T) {
	conn := contracttest.MCPSeededDB(t)
	a := newApp(t, conn)
	a.ok("/api/trades", `{"ticker":"TSLA","side":"buy","quantity":1,"price":100,"executed_at":"2026-11-04T15:00:00+00:00",`+
		`"request_id":"web-1","confirmed":true}`)
	ctx := toolCtx("chat")
	ctx.AgentSession = "chat-session-1"
	if out := a.tool("record_trade", ctx, `{"ticker":"KO","side":"buy","quantity":1,"price":60,"executed_at":"2026-11-04T15:00:00+00:00",`+
		`"request_id":"tool-1","confirmed":true}`); out.Error != "" {
		t.Fatal(out.Error)
	}
	var plans []struct{ Ticker, AgentSession, Origin string }
	if err := conn.Raw("SELECT ticker, agent_session, origin FROM v3_plans WHERE kind = 'adopted' ORDER BY ticker").Scan(&plans).Error; err != nil {
		t.Fatal(err)
	}
	if len(plans) != 2 || plans[0].AgentSession != "chat-session-1" || plans[1].AgentSession != "web" || plans[0].Origin != "host" {
		t.Errorf("adopted plans %+v", plans)
	}
}
