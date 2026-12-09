package tools_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/clients/marketdata"
	portfolioclient "github.com/boreasward/Bearing/backend/internal/clients/portfolio"
	researchclient "github.com/boreasward/Bearing/backend/internal/clients/research"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/platform/toolapi"
	"github.com/boreasward/Bearing/backend/internal/portfolio"
	"github.com/boreasward/Bearing/backend/internal/research"
)

// fakeMarketdata answers a collection with one good row per family and keeps the request.
type fakeMarketdata struct {
	marketdata.Client
	asked []marketdata.CollectRequest
	err   error
}

func (f *fakeMarketdata) Collect(_ context.Context, req marketdata.CollectRequest) (marketdata.CollectResponse, error) {
	f.asked = append(f.asked, req)
	if f.err != nil {
		return marketdata.CollectResponse{}, f.err
	}
	var rows []marketdata.FetchRun
	for _, family := range req.Families {
		rows = append(rows, marketdata.FetchRun{"family": family, "target_count": 1, "ok_count": 1,
			"failures": []any{}, "detail": map[string]any{}})
	}
	return marketdata.CollectResponse{Rows: rows}, nil
}

type service struct {
	t      *testing.T
	conn   *gorm.DB
	url    string
	market *fakeMarketdata
	client researchclient.Client
	cfg    config.Assistant

	portfolio portfolioclient.Client // the service beside it
}

// serve runs research over the database with a real portfolio service beside it, both at the moment the tool surface
// materials were taken.
func serve(t *testing.T, conn *gorm.DB) *service {
	t.Helper()
	s := &service{t: t, conn: conn, market: &fakeMarketdata{}, cfg: config.DefaultAssistant()}
	now := func() time.Time { return contracttest.SeedNow }
	assistant := func() (config.Assistant, error) { return s.cfg, nil }
	beside := httptest.NewServer(portfolio.New(portfolio.Deps{DB: conn, Now: now, Assistant: assistant}))
	t.Cleanup(beside.Close)
	s.portfolio = portfolioclient.New(beside.URL, nil)
	server := httptest.NewServer(research.New(research.Deps{DB: conn, Now: now, Assistant: assistant,
		Portfolio: s.portfolio, Marketdata: s.market}))
	t.Cleanup(server.Close)
	s.url, s.client = server.URL, researchclient.New(server.URL, nil)
	return s
}

func toolCtx(mode string) toolapi.Ctx {
	return toolapi.Ctx{Session: "2026-11-04", CutoffAt: "2026-11-05T03:30:00Z", Mode: mode, Origin: mode,
		AgentSession: "parity-" + mode, KnownRefs: []string{}}
}

func (s *service) tool(name string, ctx toolapi.Ctx, args string) toolapi.Result {
	s.t.Helper()
	result, err := s.client.Tool(context.Background(), name, toolapi.Request{Ctx: ctx, Args: json.RawMessage(args)})
	if err != nil {
		s.t.Fatalf("tool %s %s: %v", name, args, err)
	}
	return result
}

func repoFile(t *testing.T, parts ...string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(append([]string{contracttest.Root(t)}, parts...)...))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// The arguments are those scripts/dev/export_tool_fixtures.py took the fixtures with.
var readCases = []struct{ tool, args string }{
	{"get_market", `{}`},
	{"get_watchlist", `{}`},
	{"get_signal_stats", `{}`},
	{"get_coverage", `{}`},
	{"get_positions", `{}`},
	{"get_agenda", `{}`},
	{"get_checkup", `{"ticker":"MSFT"}`},
	{"get_price_bars", `{"ticker":"AAPL"}`},
	{"get_indicators", `{"ticker":"AAPL"}`},
	{"get_news", `{"ticker":"AAPL"}`},
	{"get_filings", `{"ticker":"AAPL"}`},
	{"get_earnings", `{"ticker":"AAPL"}`},
	{"get_fundamentals", `{"ticker":"AAPL"}`},
	{"get_backtest_reference", `{"kind":"pullback_end","regime":"risk_on","industry":"电子"}`},
}

func TestResearchReadToolsMatchFixtures(t *testing.T) {
	s := serve(t, contracttest.MCPSeededDB(t))
	for _, tc := range readCases {
		out := s.tool(tc.tool, toolCtx("chat"), tc.args)
		if out.Error != "" {
			t.Errorf("%s: %s", tc.tool, out.Error)
			continue
		}
		if err := contracttest.Equivalent(repoFile(t, "backend", "testdata", "fixtures", "tool_results", tc.tool+".json"), out.Data); err != nil {
			t.Errorf("%s differs from the fixture:\n%v", tc.tool, err)
		}
	}
	// Python writes a float with its point; the hash of a result depends on it
	if got := string(s.tool("get_price_bars", toolCtx("chat"), `{"ticker":"AAPL","lookback":1}`).Data); !strings.Contains(got, `"low":99.0`) {
		t.Errorf("get_price_bars floats: %s", got)
	}

	out := s.tool("ensure_data", toolCtx("chat"), `{"ticker":"nflx"}`)
	if out.Error != "" {
		t.Fatalf("ensure_data: %s", out.Error)
	}
	if err := contracttest.Equivalent(repoFile(t, "backend", "testdata", "fixtures", "tool_results", "ensure_data.json"), out.Data); err != nil {
		t.Errorf("ensure_data differs from the fixture:\n%v", err)
	}
	if len(s.market.asked) != 1 {
		t.Fatalf("collections asked: %d", len(s.market.asked))
	}
	asked := s.market.asked[0]
	if strings.Join(asked.Families, " ") != "bars news sec_filings earnings fundamentals" || asked.Scope != "screen_new_members" ||
		asked.Trigger != "manual_family" || asked.Session != "2026-11-04" || strings.Join(asked.Explicit, " ") != "NFLX" ||
		!strings.HasPrefix(asked.RunID, "v3-20261105033000-") {
		t.Errorf("asked %+v", asked)
	}
}

// Rows the seed does not have: news, filings, financial facts and an earnings date.
func TestResearchReadToolsOnStoredRows(t *testing.T) {
	conn := contracttest.MCPSeededDB(t)
	for _, statement := range []string{
		`INSERT INTO news_items (source, url, title, publisher, published_at, fetched_at, content_hash)
		 VALUES ('yfinance', 'https://example.invalid/a', '标题', 'p', '2026-11-04T10:00:00Z', '2026-11-04T11:00:00Z', 'h1'),
		        ('yfinance', 'https://example.invalid/old', '旧', 'p', '2026-10-01T10:00:00Z', '2026-10-01T11:00:00Z', 'h2')`,
		`INSERT INTO news_item_tickers (news_item_id, ticker) SELECT id, 'AAPL' FROM news_items`,
		`INSERT INTO filings (ticker, form, filing_date, accession_number, primary_document, accepted_at, items, created_at, file_path)
		 VALUES ('AAPL', '8-K', '2026-11-02', '0000000000-26-000001', 'a.htm', '2026-11-02T21:00:00Z', ARRAY['2.02'], '2026-11-02T22:00:00Z', 'a.htm')`,
		`INSERT INTO earnings_dates (ticker, earnings_date, status, source, fetched_at)
		 VALUES ('AAPL', '2026-12-01', 'known', 'yfinance', '2026-11-04T00:00:00Z')`,
	} {
		if err := conn.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	s := serve(t, conn)
	for _, tc := range []struct{ tool, args, want string }{
		{"get_news", `{"ticker":"AAPL","days":7}`,
			`[{"source":"yfinance","title":"标题","url":"https://example.invalid/a","published_at":"<ts>"}]`},
		{"get_filings", `{"ticker":"AAPL","days":3}`,
			`[{"form":"8-K","filing_date":"2026-11-02","accepted_at":"<ts>","items":["2.02"],"accession_number":"0000000000-26-000001"}]`},
		{"get_filings", `{"ticker":"AAPL","days":1}`, `[]`},
		{"get_earnings", `{"ticker":"aapl"}`, `{"earnings_date":"2026-12-01","status":"known"}`},
	} {
		out := s.tool(tc.tool, toolCtx("chat"), tc.args)
		if out.Error != "" {
			t.Errorf("%s %s: %s", tc.tool, tc.args, out.Error)
		} else if err := contracttest.Equivalent([]byte(tc.want), out.Data); err != nil {
			t.Errorf("%s %s:\n%v", tc.tool, tc.args, err)
		}
	}
}

// readTools are the tools of this service that only read (ensure_data asks marketdata to write).
var readTools = map[string]bool{"ensure_data": true}

func init() {
	for _, tc := range readCases {
		readTools[tc.tool] = true
	}
}

type refusal struct {
	Mode     string          `json:"mode"`
	Tool     string          `json:"tool"`
	Args     json.RawMessage `json:"args"`
	V3       map[string]any  `json:"v3"`
	Envelope struct {
		Error string `json:"error"`
	} `json:"envelope"`
}

// refusals are the cases of testdata/mcp/refusals.json for the tools this service answers. The argument names and
// types and the mode are checked by the agent before it calls.
func refusals(t *testing.T, tools map[string]bool) []refusal {
	t.Helper()
	var all, out []refusal
	if err := json.Unmarshal(repoFile(t, "backend", "testdata", "mcp", "refusals.json"), &all); err != nil {
		t.Fatal(err)
	}
	for _, tc := range all {
		code, _, _ := strings.Cut(tc.Envelope.Error, ":")
		surface := code == "not_available_in_mode" || code == "unknown_argument" || code == "missing_argument" ||
			strings.Contains(tc.Envelope.Error, "的类型需为") || strings.Contains(tc.Envelope.Error, "必须是对象")
		if tools[tc.Tool] && !surface {
			out = append(out, tc)
		}
	}
	return out
}

func TestResearchReadToolRefusals(t *testing.T) {
	s := serve(t, contracttest.MCPSeededDB(t))
	cases := refusals(t, readTools)
	if len(cases) < 3 {
		t.Fatalf("only %d refusal cases", len(cases))
	}
	for _, tc := range cases {
		if out := s.tool(tc.Tool, toolCtx(tc.Mode), string(tc.Args)); out.Error != tc.Envelope.Error {
			t.Errorf("%s %s: error %q, want %q", tc.Tool, tc.Args, out.Error, tc.Envelope.Error)
		}
	}
	for _, tc := range []struct{ tool, args, want string }{
		{"get_price_bars", `{"ticker":"AAPL","lookback":0}`, "invalid_argument: lookback 必须是 1–120 之间的整数"},
		{"get_price_bars", `{"ticker":"AAPL","lookback":121}`, "invalid_argument: lookback 必须是 1–120 之间的整数"},
		{"get_news", `{"ticker":"AAPL","days":15}`, "invalid_argument: days 必须是 1–14 之间的整数"},
		{"get_filings", `{"ticker":"AAPL","days":91}`, "invalid_argument: days 必须是 1–90 之间的整数"},
		{"get_backtest_reference", `{"kind":"pullback_end","regime":"up"}`, "invalid_argument: regime 必须是 risk_on、neutral、risk_off、insufficient 之一"},
		{"ensure_data", `{"ticker":"RY.TO"}`, "invalid_ticker: 非美股代码"},
		{"ensure_data", `{"ticker":"??"}`, "invalid_ticker"},
	} {
		if out := s.tool(tc.tool, toolCtx("chat"), tc.args); out.Error != tc.want {
			t.Errorf("%s %s: error %q, want %q", tc.tool, tc.args, out.Error, tc.want)
		}
	}
	if len(s.market.asked) != 0 {
		t.Errorf("a refused ensure_data collected: %+v", s.market.asked)
	}

	// no run for the session
	other := toolCtx("chat")
	other.Session = "2026-01-02"
	for _, name := range []string{"get_market", "get_coverage"} {
		if out := s.tool(name, other, `{}`); out.Error != "no_run" {
			t.Errorf("%s without a run: %q", name, out.Error)
		}
	}

	// get_checkup of a stock outside the watchlist is computed on the spot, and nothing is stored
	var before, after int64
	count := "SELECT count(*) FROM v3_checkups"
	if err := s.conn.Raw(count).Scan(&before).Error; err != nil {
		t.Fatal(err)
	}
	out := s.tool("get_checkup", toolCtx("chat"), `{"ticker":"AAPL"}`)
	var checkup struct{ Ticker, Role, Status string }
	if err := json.Unmarshal(out.Data, &checkup); err != nil || checkup.Ticker != "AAPL" || checkup.Role != "holding" {
		t.Errorf("computed checkup %s %q (%v)", out.Data, out.Error, err)
	}
	if err := s.conn.Raw(count).Scan(&after).Error; err != nil || after != before {
		t.Errorf("checkups %d -> %d (%v)", before, after, err)
	}

	// ensure_data without marketdata: Python's collection runs in-process and the only way it cannot answer at all is
	// core_tx.Unavailable, which dispatch.call words "unavailable"; here that is the whole call getting no answer.
	for _, failure := range []error{marketdata.ErrUnreachable, marketdata.ErrUnavailable} {
		s.market.err = failure
		body := `{"ctx":{"session":"2026-11-04","cutoff_at":"2026-11-05T03:30:00Z","mode":"chat"},"args":{"ticker":"NFLX"}}`
		response, err := http.Post(s.url+"/internal/tools/ensure_data", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		answered, _ := io.ReadAll(response.Body)
		response.Body.Close()
		if response.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(answered), `"unavailable"`) {
			t.Errorf("ensure_data with %v: %d %s", failure, response.StatusCode, answered)
		}
	}
}
