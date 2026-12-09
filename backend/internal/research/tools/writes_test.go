package tools_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/platform/toolapi"
)

var writeTools = map[string]bool{"save_verdict": true, "watchlist_add": true, "watchlist_remove": true}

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

var writeTables = []string{"v3_verdicts", "v3_plans", "v3_plan_events", "v3_signals", "watchlist_items"}

func dump(t *testing.T, conn *gorm.DB) string {
	t.Helper()
	var out strings.Builder
	for _, table := range writeTables {
		out.WriteString("== " + table + "\n" + strings.Join(rows(t, conn, table), "\n") + "\n")
	}
	return out.String()
}

// having are the rows that contain every part.
func having(all []string, parts ...string) []string {
	var out []string
	for _, row := range all {
		found := true
		for _, part := range parts {
			found = found && strings.Contains(row, part)
		}
		if found {
			out = append(out, row)
		}
	}
	sort.Strings(out)
	return out
}

// stepOf is the expected answer and the tables after one step of testdata/mcp/writes.
func stepOf(t *testing.T, name string) (json.RawMessage, map[string][]string) {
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
			return step.Envelope.Data, step.Changed
		}
	}
	t.Fatalf("no step %s", name)
	return nil, nil
}

func exec(t *testing.T, conn *gorm.DB, statements ...string) {
	t.Helper()
	for _, statement := range statements {
		if err := conn.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
}

// sequenceDB is the MCP seed with the setup of the write sequence (a pending KO plan, id 3).
func sequenceDB(t *testing.T) *gorm.DB {
	t.Helper()
	conn := contracttest.MCPSeededDB(t)
	var sequence struct {
		SetupSQL []string `json:"setup_sql"`
	}
	if err := json.Unmarshal(repoFile(t, "backend", "testdata", "mcp", "writes", "sequence.json"), &sequence); err != nil {
		t.Fatal(err)
	}
	exec(t, conn, sequence.SetupSQL...)
	return conn
}

// failAfter makes the first statement that starts with prefix fail after it ran; the returned func takes the hook out
// and says whether it fired.
func failAfter(t *testing.T, conn *gorm.DB, prefix string) func() bool {
	t.Helper()
	fired := false
	if err := conn.Callback().Row().After("gorm:row").Register("test:fail", func(db *gorm.DB) {
		if strings.HasPrefix(db.Statement.SQL.String(), prefix) {
			fired = true
			if opened, ok := db.Statement.Dest.(*sql.Rows); ok {
				_ = opened.Close() // the statement is done; the connection must be free for the rollback
			}
			_ = db.AddError(errors.New("injected"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	return func() bool {
		if err := conn.Callback().Row().Remove("test:fail"); err != nil {
			t.Fatal(err)
		}
		return fired
	}
}

func withRefs(mode string, refs ...string) toolapi.Ctx {
	ctx := toolCtx(mode)
	ctx.KnownRefs = refs
	return ctx
}

func TestResearchWriteToolsRefusals(t *testing.T) {
	s := serve(t, contracttest.MCPSeededDB(t))
	cases := refusals(t, writeTools)
	if len(cases) < 8 {
		t.Fatalf("only %d refusal cases", len(cases))
	}
	for _, tc := range cases {
		s.cfg.V3.WatchCap = 40
		if limit, ok := tc.V3["watch_cap"].(float64); ok {
			s.cfg.V3.WatchCap = int(limit)
		}
		before := dump(t, s.conn)
		if out := s.tool(tc.Tool, toolCtx(tc.Mode), string(tc.Args)); out.Error != tc.Envelope.Error {
			t.Errorf("%s %s: error %q, want %q", tc.Tool, tc.Args, out.Error, tc.Envelope.Error)
		}
		if dump(t, s.conn) != before {
			t.Errorf("%s %s: the refusal wrote rows", tc.Tool, tc.Args)
		}
	}
	// a citation of this session's own calls is accepted, any other is not
	if out := s.tool("save_verdict", withRefs("brief", "call:1"), `{"ticker":"MSFT","verdict":"veto","reasons":"r","refs":["call:2"]}`); out.Error != "invalid_refs" {
		t.Errorf("unknown ref: %q", out.Error)
	}
}

func TestSaveVerdict(t *testing.T) {
	s := serve(t, sequenceDB(t))
	args := `{"ticker":"msft","verdict":"confirm","reasons":"形态确认","counter":"量能一般","refs":["call:1"]}`
	out := s.tool("save_verdict", withRefs("brief", "call:1"), args)
	if out.Error != "" {
		t.Fatal(out.Error)
	}
	data, changed := stepOf(t, "verdict_confirm")
	if err := contracttest.Equivalent(data, out.Data); err != nil {
		t.Errorf("the verdict:\n%v", err)
	}
	if got, want := strings.Join(rows(t, s.conn, "v3_verdicts"), "\n"), strings.Join(changed["v3_verdicts"], "\n"); got != want {
		t.Errorf("v3_verdicts:\n got %s\nwant %s", got, want)
	}
	before := dump(t, s.conn)
	if again := s.tool("save_verdict", withRefs("brief", "call:1"), args); again.Error != "" || dump(t, s.conn) != before {
		t.Errorf("the same verdict again: %q\n%s", again.Error, dump(t, s.conn))
	}
	// unknown settles the day's open buy signal
	if out := s.tool("save_verdict", withRefs("brief"), `{"ticker":"MSFT","verdict":"unknown","reasons":"看不清"}`); out.Error != "" {
		t.Fatal(out.Error)
	}
	if got := having(rows(t, s.conn, "v3_signals"), `"outcome": "unknown"`, `"outcome_reason": "看不清"`); len(got) != 1 {
		t.Errorf("signals: %v", rows(t, s.conn, "v3_signals"))
	}
}

func TestSaveVerdictAtomic(t *testing.T) {
	s := serve(t, sequenceDB(t))
	const args = `{"ticker":"NVDA","verdict":"veto","reasons":"趋势走坏","refs":["call:1"]}`
	before := dump(t, s.conn)
	fired := failAfter(t, s.conn, "UPDATE v3_plans") // the verdict and the plan are written, the change record not yet
	out := s.tool("save_verdict", withRefs("brief", "call:1"), args)
	if !fired() || out.Error != "invalid_argument: injected" {
		t.Fatalf("answer %q %s", out.Error, out.Data)
	}
	if got := dump(t, s.conn); got != before {
		t.Fatalf("the failed call left rows:\n%s", got)
	}

	if out = s.tool("save_verdict", withRefs("brief", "call:1"), args); out.Error != "" {
		t.Fatal(out.Error)
	}
	_, changed := stepOf(t, "verdict_veto_pending_plan")
	for table, part := range map[string]string{"v3_verdicts": `"ticker": "NVDA"`, "v3_plans": `"ticker": "NVDA"`, "v3_plan_events": `"plan_id": 2`} {
		got, want := having(rows(t, s.conn, table), part), having(changed[table], part)
		if len(want) == 0 || strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("%s:\n got %s\nwant %s", table, got, want)
		}
	}
}

func TestWatchlistRemoveAtomic(t *testing.T) {
	s := serve(t, sequenceDB(t))
	// MSFT gets its pending plan (id 4) the way the sequence gives it one: a confirm verdict and save_plan
	if out := s.tool("save_verdict", withRefs("brief", "call:1"), `{"ticker":"MSFT","verdict":"confirm","reasons":"形态确认","refs":["call:1"]}`); out.Error != "" {
		t.Fatal(out.Error)
	}
	saved, err := s.portfolio.Tool(context.Background(), "save_plan", toolapi.Request{Ctx: toolCtx("brief"),
		Args: json.RawMessage(`{"ticker":"MSFT","thesis":"回调结束入场","invalidation":"收盘跌破止损"}`)})
	if err != nil || saved.Error != "" {
		t.Fatal(err, saved.Error)
	}
	const args = `{"ticker":"MSFT","request_id":"m-remove","confirmed":true}`
	before := dump(t, s.conn)
	fired := failAfter(t, s.conn, "INSERT INTO v3_plan_events") // the plan is voided, the name not yet removed
	out := s.tool("watchlist_remove", toolCtx("chat"), args)
	if !fired() || out.Error != "invalid_argument: injected" {
		t.Fatalf("answer %q %s", out.Error, out.Data)
	}
	if got := dump(t, s.conn); got != before {
		t.Fatalf("the failed call left rows:\n%s", got)
	}

	if out = s.tool("watchlist_remove", toolCtx("chat"), args); out.Error != "" {
		t.Fatal(out.Error)
	}
	data, changed := stepOf(t, "watch_remove_voids_the_pending_plan")
	if err := contracttest.Equivalent(data, out.Data); err != nil {
		t.Errorf("the answer:\n%v", err)
	}
	got := having(rows(t, s.conn, "v3_plan_events"), `"plan_id": 4`, `"event": "invalidated"`)
	want := having(changed["v3_plan_events"], `"plan_id": 4`, `"event": "invalidated"`)
	if len(want) != 1 || strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("change record:\n got %s\nwant %s", got, want)
	}
	if got := having(rows(t, s.conn, "v3_plans"), `"ticker": "MSFT"`, `"status": "invalidated"`, `"end_reason": "移出关注名单"`, `"ended_session": "2026-11-04"`); len(got) != 1 {
		t.Errorf("plans: %v", having(rows(t, s.conn, "v3_plans"), `"ticker": "MSFT"`))
	}
	if got := rows(t, s.conn, "watchlist_items"); len(got) != 0 {
		t.Errorf("watchlist: %v", got)
	}
}

func TestWatchlistWritesPreviewAndReplay(t *testing.T) {
	s := serve(t, contracttest.MCPSeededDB(t))
	for _, tc := range []struct{ tool, args, preview, step string }{
		{"watchlist_add", `{"ticker":"tsla","thesis":"观察","industry":"电动车","chain_note":"整车","request_id":"m-add","confirmed":%t}`,
			"将把 TSLA 加入关注名单（行业：电动车；链条位置：整车；论点：观察）。确认后写入。", "watch_add"},
		{"watchlist_remove", `{"ticker":"TSLA","request_id":"m-remove","confirmed":%t}`, "将把 TSLA 从关注名单移除。确认后写入。", ""},
	} {
		before := dump(t, s.conn)
		preview := s.tool(tc.tool, toolCtx("chat"), strings.Replace(tc.args, "%t", "false", 1))
		if err := contracttest.Equivalent([]byte(`{"write":false,"preview":"`+tc.preview+`"}`), preview.Data); err != nil {
			t.Errorf("%s preview: %q %v", tc.tool, preview.Error, err)
		}
		if dump(t, s.conn) != before {
			t.Errorf("%s: the preview wrote rows", tc.tool)
		}
		confirmed := strings.Replace(tc.args, "%t", "true", 1)
		first := s.tool(tc.tool, toolCtx("chat"), confirmed)
		if first.Error != "" || dump(t, s.conn) == before {
			t.Fatalf("%s: %q, nothing written", tc.tool, first.Error)
		}
		if tc.step != "" {
			data, changed := stepOf(t, tc.step)
			if err := contracttest.Equivalent(data, first.Data); err != nil {
				t.Errorf("%s:\n%v", tc.tool, err)
			}
			got := rows(t, s.conn, "watchlist_items")
			sort.Strings(changed["watchlist_items"])
			if strings.Join(got, "\n") != strings.Join(changed["watchlist_items"], "\n") {
				t.Errorf("watchlist_items:\n got %s\nwant %s", got, changed["watchlist_items"])
			}
		}
		written := dump(t, s.conn)
		second := s.tool(tc.tool, toolCtx("chat"), confirmed)
		if second.Error != "" || dump(t, s.conn) != written {
			t.Errorf("%s replay: %q wrote again", tc.tool, second.Error)
		}
		if tc.tool == "watchlist_remove" {
			if err := contracttest.Equivalent([]byte(`{"ticker":"TSLA","deleted":false,"plan_voided":null}`), second.Data); err != nil {
				t.Errorf("remove again: %v", err)
			}
		}
	}
	for args, want := range map[string]string{
		`{"ticker":"KO","request_id":"","confirmed":true}`:             "invalid_argument: request_id 必须是非空字符串",
		`{"ticker":"KO","request_id":"r","confirmed":1}`:               "invalid_argument: confirmed 必须是布尔值",
		`{"ticker":"KO","request_id":"r","confirmed":true,"thesis":5}`: "invalid_argument: note 必须是字符串",
	} {
		if out := s.tool("watchlist_add", toolCtx("chat"), args); out.Error != want {
			t.Errorf("%s: %q, want %q", args, out.Error, want)
		}
	}
}

// A database failure of the watch list writes is worded like every other one: invalid_argument and what the database
// said (str of the psycopg error), not as a refusal of the watch list itself.
func TestWatchlistDatabaseFailureKeepsThePrefix(t *testing.T) {
	s := serve(t, contracttest.MCPSeededDB(t))
	exec(t, s.conn,
		"CREATE FUNCTION boom() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'boom' USING HINT = 'retry'; END $$",
		"CREATE TRIGGER boom BEFORE INSERT OR DELETE ON watchlist_items FOR EACH ROW EXECUTE FUNCTION boom()")
	for tool, args := range map[string]string{
		"watchlist_add":    `{"ticker":"TSLA","request_id":"b-add","confirmed":true}`,
		"watchlist_remove": `{"ticker":"KO","request_id":"b-remove","confirmed":true}`,
	} {
		if tool == "watchlist_remove" { // the row trigger needs a row to delete
			exec(t, s.conn, "ALTER TABLE watchlist_items DISABLE TRIGGER boom",
				"INSERT INTO watchlist_items (ticker) VALUES ('KO')", "ALTER TABLE watchlist_items ENABLE TRIGGER boom")
		}
		if out := s.tool(tool, toolCtx("chat"), args); !strings.HasPrefix(out.Error, "invalid_argument: boom\nHINT:  retry\nCONTEXT:  ") {
			t.Errorf("%s: %q", tool, out.Error)
		}
	}
}
