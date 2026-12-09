package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/agent"
	"github.com/boreasward/Bearing/backend/internal/agent/mcp"
	"github.com/boreasward/Bearing/backend/internal/agent/runtime"
	"github.com/boreasward/Bearing/backend/internal/clients/marketdata"
	portfolioclient "github.com/boreasward/Bearing/backend/internal/clients/portfolio"
	researchclient "github.com/boreasward/Bearing/backend/internal/clients/research"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/portfolio"
	"github.com/boreasward/Bearing/backend/internal/research"
)

func repoFile(t *testing.T, parts ...string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(append([]string{contracttest.Root(t)}, parts...)...))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// fakeMarketdata answers a collection with one good row per family.
type fakeMarketdata struct{ marketdata.Client }

func (fakeMarketdata) Collect(_ context.Context, req marketdata.CollectRequest) (marketdata.CollectResponse, error) {
	var rows []marketdata.FetchRun
	for _, family := range req.Families {
		rows = append(rows, marketdata.FetchRun{"family": family, "target_count": 1, "ok_count": 1,
			"failures": []any{}, "detail": map[string]any{}})
	}
	return marketdata.CollectResponse{Rows: rows}, nil
}

// stack is the three services of the tool surface in one process, as `agent mcp` reaches them.
type stack struct {
	t    *testing.T
	conn *gorm.DB // the connection of portfolio and research
	own  *gorm.DB // the connection of the tool surface: its writes are watched
	d    *mcp.Dispatcher

	portfolio *httptest.Server
	mu        sync.Mutex
	written   map[string]bool
}

var writeStatement = regexp.MustCompile(`(?i)\b(?:INSERT INTO|UPDATE|DELETE FROM)\s+"?([a-z_0-9]+)"?`)

func newStack(t *testing.T) *stack {
	t.Helper()
	s := &stack{t: t, conn: contracttest.MCPSeededDB(t), written: map[string]bool{}}
	// a second handle on the same pool, with callbacks of its own
	pool, err := s.conn.DB()
	if err != nil {
		t.Fatal(err)
	}
	s.own = openOn(t, pool)
	watch := func(db *gorm.DB) {
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, match := range writeStatement.FindAllStringSubmatch(db.Statement.SQL.String(), -1) {
			if table := strings.ToLower(match[1]); table != "set" { // ON CONFLICT … DO UPDATE SET
				s.written[table] = true
			}
		}
	}
	for _, register := range []func() error{
		func() error { return s.own.Callback().Row().After("gorm:row").Register("test:watch", watch) },
		func() error { return s.own.Callback().Raw().After("gorm:raw").Register("test:watch", watch) },
		func() error { return s.own.Callback().Create().After("gorm:create").Register("test:watch", watch) },
		func() error { return s.own.Callback().Update().After("gorm:update").Register("test:watch", watch) },
		func() error { return s.own.Callback().Delete().After("gorm:delete").Register("test:watch", watch) },
	} {
		if err := register(); err != nil {
			t.Fatal(err)
		}
	}

	now := func() time.Time { return contracttest.SeedNow }
	assistant := func() (config.Assistant, error) { return config.DefaultAssistant(), nil }
	s.portfolio = httptest.NewServer(portfolio.New(portfolio.Deps{DB: s.conn, Now: now, Assistant: assistant}))
	t.Cleanup(s.portfolio.Close)
	plans := portfolioclient.New(s.portfolio.URL, nil)
	facts := httptest.NewServer(research.New(research.Deps{DB: s.conn, Now: now, Assistant: assistant, Portfolio: plans,
		Marketdata: fakeMarketdata{}}))
	t.Cleanup(facts.Close)
	s.d = &mcp.Dispatcher{DB: s.own, Portfolio: plans, Research: researchclient.New(facts.URL, nil),
		KnowledgeDir: filepath.Join(contracttest.Root(t), "docs", "knowledge")}
	return s
}

func surfaceEnv(mode, agentSession string, cfg config.Assistant) mcp.ToolEnv {
	day, err := time.Parse(time.DateOnly, "2026-11-04")
	if err != nil {
		panic(err)
	}
	return mcp.ToolEnv{Session: basis.DateOf(day), CutoffAt: contracttest.SeedNow, Mode: mode, AgentSession: agentSession, Cfg: cfg}
}

type envelope struct {
	Ref    string          `json:"ref"`
	Data   json.RawMessage `json:"data"`
	Error  string          `json:"error"`
	Detail json.RawMessage `json:"detail"`
}

func (s *stack) call(e mcp.ToolEnv, name, args string) envelope {
	s.t.Helper()
	encoded, err := json.Marshal(s.d.Call(context.Background(), e, name, json.RawMessage(args)))
	if err != nil {
		s.t.Fatal(err)
	}
	var out envelope
	if err := json.Unmarshal(encoded, &out); err != nil {
		s.t.Fatal(err)
	}
	return out
}

// allTools are the calls of scripts/dev/export_tool_fixtures.py::capture_all, in its order: each of the 32 tools once,
// successfully. Plan 1 is the holding (AAPL), plan 2 the pending one (NVDA).
var allTools = []struct{ tool, args string }{
	{"get_market", `{}`}, {"get_watchlist", `{}`}, {"get_signal_stats", `{}`}, {"get_coverage", `{}`},
	{"get_positions", `{}`}, {"get_plans", `{}`}, {"get_account", `{}`}, {"get_agenda", `{}`}, {"get_concept", `{}`},
	{"get_checkup", `{"ticker":"MSFT"}`},
	{"get_price_bars", `{"ticker":"AAPL"}`}, {"get_indicators", `{"ticker":"AAPL"}`}, {"get_news", `{"ticker":"AAPL"}`},
	{"get_filings", `{"ticker":"AAPL"}`}, {"get_earnings", `{"ticker":"AAPL"}`}, {"get_fundamentals", `{"ticker":"AAPL"}`},
	{"compute_plan_levels", `{"ticker":"MSFT"}`},
	{"save_verdict", `{"ticker":"MSFT","verdict":"confirm","reasons":"示例形态确认","refs":["call:1"]}`},
	{"save_plan", `{"ticker":"MSFT","thesis":"回调入场","invalidation":"跌破止损","refs":["call:1"]}`},
	{"save_holding_review", `{"plan_id":1,"verdict":"holds","reasons":"继续持有","refs":["call:1"]}`},
	{"save_summary", `{"text":"一只新信号已出计划，持仓照旧。"}`},
	{"record_cash_flow", `{"kind":"deposit","amount":500,"effective_at":"2026-11-05T03:30:00+00:00","request_id":"fixture-flow","confirmed":true}`},
	{"confirm_stop_order", `{"plan_id":1,"price":96,"request_id":"fixture-stop","confirmed":true}`},
	{"raise_stop", `{"plan_id":1,"stop":97,"request_id":"fixture-raise","confirmed":true}`},
	{"cancel_plan", `{"plan_id":2,"reason":"取消示例","request_id":"fixture-cancel","confirmed":true}`},
	{"void_record", `{"kind":"cash_flow","target_id":FLOW,"reason":"录错入金","request_id":"fixture-void","confirmed":true}`},
	{"watchlist_add", `{"ticker":"TSLA","thesis":"观察","industry":"电动车","chain_note":"整车","request_id":"fixture-watch-add","confirmed":true}`},
	{"watchlist_remove", `{"ticker":"TSLA","request_id":"fixture-watch-remove","confirmed":true}`},
	{"record_equity", `{"equity":10000,"as_of":"2026-11-04","request_id":"fixture-equity","confirmed":true}`},
	{"record_trade", `{"ticker":"AAPL","side":"buy","quantity":1,"price":100,"executed_at":"2026-11-05T03:30:00+00:00","plan_id":1,"request_id":"fixture-trade","confirmed":true}`},
	{"ensure_data", `{"ticker":"NFLX"}`},
	{"get_backtest_reference", `{"kind":"pullback_end","regime":"risk_on","industry":"电子"}`},
}

// runAll calls every tool once and hands each answer to check.
func (s *stack) runAll(check func(tool string, out envelope)) {
	s.t.Helper()
	flow := ""
	for _, tc := range allTools {
		out := s.call(surfaceEnv("chat", "fixture-export", config.DefaultAssistant()), tc.tool, strings.Replace(tc.args, "FLOW", flow, 1))
		if out.Error != "" {
			s.t.Fatalf("%s: %s %s", tc.tool, out.Error, out.Detail)
		}
		if tc.tool == "record_cash_flow" {
			var row struct{ ID json.Number }
			if err := json.Unmarshal(out.Data, &row); err != nil || row.ID == "" {
				s.t.Fatalf("record_cash_flow: %s", out.Data)
			}
			flow = row.ID.String()
		}
		check(tc.tool, out)
	}
}

func TestAllToolResults(t *testing.T) {
	s := newStack(t)
	called := map[string]bool{}
	s.runAll(func(tool string, out envelope) {
		called[tool] = true
		fixture := repoFile(t, "backend", "testdata", "fixtures", "tool_results", tool+".json")
		if tool == "get_concept" { // the committed fixture is behind the concept cards (plan ruling A1)
			fixture = repoFile(t, "backend", "testdata", "mcp", "results", "get_concept.json")
		}
		if err := contracttest.Equivalent(fixture, out.Data); err != nil {
			t.Errorf("%s differs:\n%v", tool, err)
		}
	})
	for _, def := range mcp.DefsFor("chat") {
		if !called[def.Name] {
			t.Errorf("%s is not covered", def.Name)
		}
	}
	var recorded int
	if err := s.conn.Raw("SELECT count(*) FROM v3_tool_calls WHERE agent_session = 'fixture-export'").Scan(&recorded).Error; err != nil || recorded != len(allTools) {
		t.Errorf("%d calls recorded (%v)", recorded, err)
	}
}

// The tool surface itself only writes the agent's tables; everything else is written by its owner (AC-63).
func TestToolSurfaceWritesOnlyOwnTables(t *testing.T) {
	s := newStack(t)
	s.runAll(func(string, envelope) {})
	var tables []string
	for table := range s.written {
		tables = append(tables, table)
	}
	sort.Strings(tables)
	if got := strings.Join(tables, " "); got != "v3_briefs v3_tool_calls" {
		t.Errorf("the tool surface wrote %s", got)
	}
}

type refusal struct {
	Mode     string          `json:"mode"`
	Tool     string          `json:"tool"`
	Args     json.RawMessage `json:"args"`
	V3       map[string]any  `json:"v3"`
	Envelope envelope        `json:"envelope"`
}

func TestAllRefusals(t *testing.T) {
	var cases []refusal
	if err := json.Unmarshal(repoFile(t, "backend", "testdata", "mcp", "refusals.json"), &cases); err != nil {
		t.Fatal(err)
	}
	s := newStack(t)
	for _, tc := range cases {
		cfg := config.DefaultAssistant()
		if limit, ok := tc.V3["watch_cap"].(float64); ok {
			cfg.V3.WatchCap = int(limit)
			continue // research reads its own configuration: covered by the research tests
		}
		out := s.call(surfaceEnv(tc.Mode, "refusals", cfg), tc.Tool, string(tc.Args))
		if out.Error != tc.Envelope.Error {
			t.Errorf("%s %s: %q, want %q", tc.Tool, tc.Args, out.Error, tc.Envelope.Error)
		}
		if (out.Detail == nil) != (tc.Envelope.Detail == nil) {
			t.Errorf("%s %s: detail %s, want %s", tc.Tool, tc.Args, out.Detail, tc.Envelope.Detail)
		} else if out.Detail != nil {
			if err := contracttest.Equivalent(tc.Envelope.Detail, out.Detail); err != nil {
				t.Errorf("%s %s detail:\n%v", tc.Tool, tc.Args, err)
			}
		}
		if out.Ref == "" || out.Ref == "call:0" || out.Data != nil {
			t.Errorf("%s: envelope %+v", tc.Tool, out)
		}
	}
}

// A database error of a tool the surface runs itself is worded as the owners' are.
func TestLocalToolDatabaseErrorReadsLikePsycopg(t *testing.T) {
	s := newStack(t)
	out := s.call(surfaceEnv("brief", "nul", config.DefaultAssistant()), "save_summary", `{"text":"a\u0000b"}`)
	if out.Error != "invalid_argument: PostgreSQL text fields cannot contain NUL (0x00) bytes" {
		t.Errorf("%q", out.Error)
	}
}

// A service that cannot be reached is "unavailable": the call is recorded, nothing else changes and the surface goes on
// serving (AC-64).
func TestOwnerUnavailable(t *testing.T) {
	s := newStack(t)
	count := func(table string) (n int) {
		if err := s.conn.Raw("SELECT count(*) FROM " + table).Scan(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}
	flows, plans := count("v3_cash_flows"), count("v3_plans")
	s.portfolio.Close()
	e := surfaceEnv("chat", "down", config.DefaultAssistant())
	out := s.call(e, "record_cash_flow", `{"kind":"deposit","amount":500,"request_id":"down","confirmed":true}`)
	if out.Error != "unavailable" || out.Ref != "call:1" || out.Data != nil {
		t.Errorf("answer %+v", out)
	}
	if count("v3_cash_flows") != flows || count("v3_plans") != plans || count("v3_tool_calls") != 1 {
		t.Errorf("rows changed: %d flows, %d plans, %d calls", count("v3_cash_flows"), count("v3_plans"), count("v3_tool_calls"))
	}
	if next := s.call(e, "get_market", `{}`); next.Error != "" || next.Ref != "call:2" {
		t.Errorf("the next call: %+v", next)
	}
}

// The fake runtime of the service calls the same dispatcher `agent mcp` serves.
func TestServiceToolCallerRecords(t *testing.T) {
	s := newStack(t)
	call := agent.ToolCaller(agent.Deps{
		DB:        s.own,
		Assistant: func() (config.Assistant, error) { return config.DefaultAssistant(), nil },
		MCP:       runtime.MCPInput{PortfolioAddr: strings.TrimPrefix(s.portfolio.URL, "http://"), ResearchAddr: "127.0.0.1:1"},
		Knowledge: filepath.Join(contracttest.Root(t), "docs", "knowledge"),
	})
	e := surfaceEnv("chat", "service", config.DefaultAssistant())
	run := runtime.ToolEnv{Session: e.Session, CutoffAt: e.CutoffAt, Mode: e.Mode, AgentSession: e.AgentSession}
	for i, tc := range []struct{ tool, failure string }{{"get_plans", ""}, {"get_concept", ""}, {"get_market", "unavailable"}} {
		out := call(context.Background(), run, tc.tool, json.RawMessage(`{}`))
		failure, _ := out["error"].(string)
		if failure != tc.failure || out["ref"] != "call:"+strconv.Itoa(i+1) {
			t.Errorf("%s: %v", tc.tool, out)
		}
	}
}

// ledgerRows counts what record_cash_flow and record_trade can change.
func (s *stack) ledgerRows() (out string) {
	s.t.Helper()
	if err := s.conn.Raw("SELECT concat_ws(' ', (SELECT count(*) FROM v3_cash_flows), (SELECT count(*) FROM v3_trades), " +
		"(SELECT count(*) FROM v3_plan_events), (SELECT string_agg(status, ',' ORDER BY id) FROM v3_plans))").Scan(&out).Error; err != nil {
		s.t.Fatal(err)
	}
	return out
}

// An instant outside the years 1 to 9999 is refused as Python's datetime and psycopg refuse it, and books nothing: a row
// like that could not be read back by Python (AC-60).
func TestInstantsOutOfRangeBookNothing(t *testing.T) {
	s := newStack(t)
	e := surfaceEnv("chat", "far", config.DefaultAssistant())
	before := s.ledgerRows()
	for _, at := range []string{"0001-01-01T00:00:00+14:00", "9999-12-31T23:59:59-12:00"} {
		for _, call := range [][2]string{
			{"record_cash_flow", `{"kind":"deposit","amount":5,"effective_at":"` + at + `","request_id":"far","confirmed":true}`},
			{"record_trade", `{"ticker":"AAPL","side":"buy","quantity":1,"price":100,"executed_at":"` + at + `","request_id":"far","confirmed":true}`},
		} {
			if out := s.call(e, call[0], call[1]); out.Error == "" {
				t.Errorf("%s %s: accepted %s", call[0], at, out.Data)
			}
		}
	}
	if after := s.ledgerRows(); after != before {
		t.Errorf("rows %q, were %q", after, before)
	}
}

// Python compares the request id of a void in memory, so one the database cannot hold finds nothing there and the call
// goes on to look for the target; it fails only where the id would be written (AC-60).
func TestVoidWithARequestIDTheDatabaseCannotHold(t *testing.T) {
	s := newStack(t)
	e := surfaceEnv("chat", "nul-void", config.DefaultAssistant())
	void := func(kind, target string) string {
		return s.call(e, "void_record", `{"kind":"`+kind+`","target_id":`+target+`,"request_id":"a\u0000b","confirmed":true}`).Error
	}
	for _, kind := range []string{"trade", "cash_flow"} {
		if got := void(kind, "999"); got != "unknown_target" {
			t.Errorf("%s: %q", kind, got)
		}
	}
	if got := void("cash_flow", "1"); got != "invalid_argument: PostgreSQL text fields cannot contain NUL (0x00) bytes" {
		t.Errorf("a target that exists: %q", got)
	}
}
