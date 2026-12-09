package handler_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/agent"
	"github.com/boreasward/Bearing/backend/internal/agent/runtime"
	portfolioclient "github.com/boreasward/Bearing/backend/internal/clients/portfolio"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/platform/runlock"
	"github.com/boreasward/Bearing/backend/internal/portfolio"
	"github.com/boreasward/Bearing/backend/internal/research"
)

type writeSnap struct {
	Request struct {
		Method string          `json:"method"`
		Path   string          `json:"path"`
		Body   json.RawMessage `json:"body"`
		Raw    *string         `json:"raw"`
	} `json:"request"`
	Setup           []string                   `json:"setup"`
	Lock            string                     `json:"lock"`
	Script          string                     `json:"script"`
	CancelAfterText bool                       `json:"cancel_after_text"`
	Status          int                        `json:"status"`
	Events          json.RawMessage            `json:"events"`
	Body            json.RawMessage            `json:"body"`
	Rows            map[string]json.RawMessage `json:"rows"`
}

// the compared columns, the order and whether only the rows the request added are recorded (export_http.ROWS)
var rowQueries = map[string]struct {
	columns, order string
	added          bool
}{
	"v3_settings": {"key, value", "key", false},
	"v3_chats":    {"chat_id, title, runtime, provider, model, read_only", "id", false},
	"v3_chat_messages": {"chat_id, seq, role, content, session, agent_session, status, error, usage, tool_refs",
		"id", true},
	"v3_tool_calls": {"agent_session, mode, session, seq, tool, args, result, result_sha256, error, truncated", "id", true},
}

var (
	hexID       = regexp.MustCompile(`^[0-9a-f]{32}$`)
	chatSession = regexp.MustCompile(`chat-[0-9a-f]{32}-(\d+)`)
)

// mask blanks what only a write makes anew, as export_http.mask_write does.
func mask(value any) any {
	switch v := value.(type) {
	case map[string]any:
		for key, item := range v {
			v[key] = mask(item)
		}
	case []any:
		for i, item := range v {
			v[i] = mask(item)
		}
	case string:
		if hexID.MatchString(v) {
			return "<id>"
		}
		return chatSession.ReplaceAllString(v, "chat-<id>-$1")
	}
	return value
}

func masked(t *testing.T, data []byte) []byte {
	t.Helper()
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatalf("%v: %s", err, data)
	}
	out, err := json.Marshal(mask(value))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// stopAfterText is the user pressing stop once the first text has arrived.
func stopAfterText(d *agent.Deps) {
	d.Runtimes = func(runtime.Spec) (runtime.Runtime, error) {
		return scripted(func(ctx context.Context, _ runtime.RunInput, out chan<- runtime.Event) error {
			out <- runtime.Event{Kind: "text", Text: "开始。"}
			d.Turns.Cancel(chatID)
			select {
			case <-ctx.Done():
				out <- runtime.Event{Kind: "cancelled"}
			case <-time.After(5 * time.Second):
				out <- runtime.Event{Kind: "done"}
			}
			return nil
		}), nil
	}
}

// realTools is the dispatcher over the harness database, with the portfolio and research services beside it.
func realTools(t *testing.T, d *agent.Deps) runtime.ToolCaller {
	t.Helper()
	owner := httptest.NewServer(portfolio.New(portfolio.Deps{DB: d.DB, Now: d.Now, Assistant: d.Assistant}))
	t.Cleanup(owner.Close)
	facts := httptest.NewServer(research.New(research.Deps{DB: d.DB, Now: d.Now, Assistant: d.Assistant,
		Portfolio: portfolioclient.New(owner.URL, nil)}))
	t.Cleanup(facts.Close)
	d.MCP.PortfolioAddr, d.MCP.ResearchAddr = strings.TrimPrefix(owner.URL, "http://"), strings.TrimPrefix(facts.URL, "http://")
	return agent.ToolCaller(*d)
}

func TestPostWritesMatchSnapshots(t *testing.T) {
	root := contracttest.Root(t)
	var paths []string
	for _, pattern := range []string{"POST_*.json", "PUT_*.json"} {
		found, err := filepath.Glob(filepath.Join(root, "backend", "testdata", "http", pattern))
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, found...)
	}
	if len(paths) != 36 {
		t.Fatalf("%d write snapshots", len(paths))
	}
	for _, path := range paths {
		name := strings.TrimSuffix(filepath.Base(path), ".json")
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var snap writeSnap
			if err := json.Unmarshal(data, &snap); err != nil {
				t.Fatal(err)
			}
			h := newHarness(t, func(d *agent.Deps) {
				if snap.CancelAfterText {
					stopAfterText(d)
					return
				}
				if snap.Script != "" {
					script, err := runtime.LoadScript(filepath.Join(root, "backend", "testdata", "agent", "fake_scripts", snap.Script+".json"))
					if err != nil {
						t.Fatal(err)
					}
					script.Delay = 0
					tools := realTools(t, d) // the rows of v3_tool_calls are the tool surface's
					d.Runtimes = func(runtime.Spec) (runtime.Runtime, error) { return runtime.NewFake(script, tools), nil }
				}
			})
			for _, statement := range snap.Setup {
				h.exec(statement)
			}
			last := map[string]int64{}
			for table := range snap.Rows {
				if query, known := rowQueries[table]; known && query.added {
					var id int64
					if err := h.db.Raw("SELECT COALESCE(max(id), 0) FROM " + table).Scan(&id).Error; err != nil {
						t.Fatal(err)
					}
					last[table] = id
				}
			}
			if snap.Lock != "" {
				release, err := runlock.Acquire(h.base, snap.Lock)
				if err != nil {
					t.Fatal(err)
				}
				defer release()
			}
			body := string(snap.Request.Body)
			if snap.Request.Raw != nil {
				body = *snap.Request.Raw
			}
			response := h.send(snap.Request.Method, snap.Request.Path, body)

			if snap.Events != nil {
				if response.Code != snap.Status || !strings.HasPrefix(response.Header().Get("Content-Type"), "text/event-stream") {
					t.Fatalf("status %d, %s: %s", response.Code, response.Header().Get("Content-Type"), response.Body)
				}
				got, err := json.Marshal(framesOf(t, response))
				if err != nil {
					t.Fatal(err)
				}
				if err := contracttest.Equivalent(snap.Events, masked(t, got)); err != nil {
					t.Errorf("events differ:\n%v\n%s", err, response.Body)
				}
			} else {
				contracttest.AssertEquivalent(t, contracttest.Snap{Name: name, Status: snap.Status, Body: snap.Body},
					response.Code, masked(t, response.Body.Bytes()))
			}
			for table, want := range snap.Rows {
				query, known := rowQueries[table]
				if !known {
					t.Fatalf("rows of %s are not compared", table)
				}
				where := ""
				if query.added {
					where = "WHERE id > ?"
				}
				statement := "SELECT COALESCE(jsonb_agg(to_jsonb(t)), '[]')::text FROM (SELECT " + query.columns +
					" FROM " + table + " " + where + " ORDER BY " + query.order + ") t"
				var got string
				args := []any{}
				if query.added {
					args = append(args, last[table])
				}
				if err := h.db.Raw(statement, args...).Scan(&got).Error; err != nil {
					t.Fatal(err)
				}
				if err := contracttest.Equivalent(want, masked(t, []byte(got))); err != nil {
					t.Errorf("%s differs:\n%v\n%s", table, err, got)
				}
			}
		})
	}
}

func TestPreflightOrderAndNoRow(t *testing.T) {
	h := newHarness(t, nil)
	messages := "/api/chats/" + chatID + "/messages"
	expect := func(path, body string, status int, code string) {
		t.Helper()
		response := h.send("POST", path, body)
		var got map[string]any
		_ = json.Unmarshal(response.Body.Bytes(), &got)
		if response.Code != status || got["error"] != code {
			t.Errorf("%d %s, want %d %s", response.Code, response.Body, status, code)
		}
		if rows := h.added(); len(rows) != 0 {
			t.Errorf("%s added %d message rows", code, len(rows))
		}
	}
	release, err := runlock.Acquire(h.base, "brief")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	blank := `{"text": "  "}`
	const text = "invalid_argument: text 必须是非空字符串"
	expect("/api/chats/nope/messages", blank, 404, "no_chat")
	expect(messages, blank, 400, text)
	expect(messages, `{"text": 5}`, 400, text)
	expect(messages, `{"text": "hi"}`, 409, "brief_running")
	h.exec("UPDATE v3_runs SET status = 'error', error = 'x'")
	expect(messages, blank, 404, "no_run")
	h.exec("UPDATE v3_chats SET read_only = TRUE")
	expect(messages, blank, 409, "chat_read_only")
}

func TestTurnPersistence(t *testing.T) {
	var inputs []runtime.RunInput
	var script []runtime.Event
	var failure error
	h := newHarness(t, using(scripted(func(_ context.Context, in runtime.RunInput, out chan<- runtime.Event) error {
		inputs = append(inputs, in)
		for _, event := range script {
			out <- event
		}
		return failure
	})))
	h.exec("DELETE FROM v3_chat_messages")
	h.exec("UPDATE v3_chats SET title = '', updated_at = '2020-01-01'")
	rows := func() []message {
		var out []message
		if err := h.db.Raw("SELECT seq, role, content, status, error, agent_session, usage::text AS usage, " +
			"tool_refs::text AS tool_refs FROM v3_chat_messages ORDER BY seq").Scan(&out).Error; err != nil {
			t.Fatal(err)
		}
		return out
	}
	usage := runtime.Event{Kind: "usage", Usage: map[string]int{"input": 2, "output": 3, "total": 5}}
	script = []runtime.Event{
		{Kind: "text", Text: "甲"}, {Kind: "tool_end", Tool: "a"}, {Kind: "tool_end", Tool: "b", Ref: "call:2"},
		usage, usage, {Kind: "text", Text: "乙"}, {Kind: "error", Text: "timeout"},
	}
	long := "  " + strings.Repeat("字", 30) + "尾  "
	response := h.say(long)
	if got := events(framesOf(t, response)); got[0] != "start" || got[len(got)-1] != "error" {
		t.Fatalf("%v", got)
	}
	got := rows()
	if len(got) != 2 || got[0].Content != long || got[0].Status != "ok" || got[0].AgentSession != nil ||
		got[0].Usage != "{}" || got[0].ToolRefs != "[]" {
		t.Fatalf("user row %+v", got)
	}
	reply := got[1]
	if reply.Seq != 2 || reply.Content != "甲乙" || reply.Status != "timeout" || reply.Error == nil || *reply.Error != "timeout" ||
		reply.ToolRefs != `["call:2"]` || reply.Usage != `{"input": 4, "total": 10, "output": 6}` ||
		*reply.AgentSession != "chat-"+chatID+"-1" {
		t.Fatalf("assistant row %+v", reply)
	}
	var title string
	var touched bool
	if err := h.db.Raw("SELECT title, updated_at > '2025-01-01' FROM v3_chats").Row().Scan(&title, &touched); err != nil {
		t.Fatal(err)
	}
	if title != strings.Repeat("字", 30)+"…" || !touched {
		t.Errorf("title %q, touched %v", title, touched)
	}
	if list := h.send("GET", "/api/chats", ""); !strings.Contains(list.Body.String(), `"title": "`+title) {
		t.Errorf("list %s", list.Body)
	}

	// what the runtime is handed: the playbook before the first prompt only
	playbook, err := os.ReadFile(h.deps.Playbook)
	if err != nil {
		t.Fatal(err)
	}
	first := inputs[0]
	if first.Prompt != strings.TrimSpace(string(playbook))+"\n\n"+long || first.SessionID != "chat-"+chatID ||
		first.Workdir != filepath.Join(h.base, "chats", chatID) || first.Timeout != time.Duration(config.DefaultAssistant().V3.ChatTurnSeconds)*time.Second ||
		first.Spec != (runtime.Spec{Runtime: "fake", Provider: "example", Model: "example-model"}) {
		t.Errorf("run input %+v", first)
	}
	configured, err := os.ReadFile(filepath.Join(first.Workdir, ".pi", "mcp.json"))
	if err != nil || !strings.Contains(string(configured), `"chat-`+chatID+`-1"`) || !strings.Contains(string(configured), `"2026-11-04"`) {
		t.Errorf("mcp.json %s %v", configured, err)
	}

	for _, c := range []struct {
		script          []runtime.Event
		status, content string
		reason          any
	}{
		{[]runtime.Event{{Kind: "error", Text: "boom"}}, "error", "", "boom"},
		{[]runtime.Event{{Kind: "error"}}, "error", "", "error"},
		{[]runtime.Event{{Kind: "text", Text: "半"}}, "error", "半", "runtime_ended_without_terminal"},
		{[]runtime.Event{{Kind: "done"}}, "ok", "", nil},
	} {
		script = c.script
		h.say("再问")
		all := rows()
		last := all[len(all)-1]
		var reason any
		if last.Error != nil {
			reason = *last.Error
		}
		if last.Role != "assistant" || last.Status != c.status || last.Content != c.content || reason != c.reason {
			t.Errorf("%+v: %+v", c, last)
		}
	}
	if prompt := inputs[len(inputs)-1].Prompt; prompt != "再问" {
		t.Errorf("later prompt %q", prompt)
	}

	// a runtime that cannot run: an error frame, the question stays, no answer row (as Python)
	script, failure = nil, errors.New("[Errno 2] No such file or directory: 'pi'")
	before := len(rows())
	list := framesOf(t, h.say("起不来"))
	if got := events(list); !slices.Equal(got, []string{"start", "error"}) || list[1].Data["text"] != failure.Error() {
		t.Errorf("%v %v", got, list)
	}
	if all := rows(); len(all) != before+1 || all[len(all)-1].Role != "user" {
		t.Errorf("rows %+v", all)
	}
	if !h.lockFree() {
		t.Error("the lock is still held")
	}
}

func TestATurnThatCannotBeConfiguredWritesNothing(t *testing.T) {
	h := newHarness(t, func(d *agent.Deps) { d.MCP.DatabaseURL = "postgresql://h/db?application_name=${HOME}" })
	list := framesOf(t, h.say("hi"))
	if got := events(list); !slices.Equal(got, []string{"error"}) ||
		list[0].Data["text"] != "env_file_unsafe: INVESTMENT_ASSISTANT_DATABASE_URL" {
		t.Fatalf("%v", list)
	}
	if rows := h.added(); len(rows) != 0 || !h.lockFree() {
		t.Errorf("rows %+v", rows)
	}
}

// slowly is a long answer that watches for the cancel.
func slowly(ctx context.Context, _ runtime.RunInput, out chan<- runtime.Event) error {
	for range 100 {
		select {
		case <-ctx.Done():
			out <- runtime.Event{Kind: "cancelled"}
			return nil
		case <-time.After(20 * time.Millisecond):
			out <- runtime.Event{Kind: "text", Text: "。"}
		}
	}
	out <- runtime.Event{Kind: "done"}
	return nil
}

// stream opens a turn on a real server; the frames arrive while it runs.
func stream(t *testing.T, ctx context.Context, server *httptest.Server, text string) *http.Response {
	t.Helper()
	request, err := http.NewRequestWithContext(ctx, "POST", server.URL+"/api/chats/"+chatID+"/messages",
		strings.NewReader(`{"text": "`+text+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("%d %s", response.StatusCode, body)
	}
	return response
}

func TestCancelEndpoints(t *testing.T) {
	h := newHarness(t, using(scripted(slowly)))
	server := httptest.NewServer(h.engine)
	defer server.Close()

	if idle := h.send("POST", "/api/chats/"+chatID+"/cancel", ""); idle.Body.String() != "{\n  \"cancelled\": true\n}" {
		t.Errorf("idle cancel %s", idle.Body)
	}
	response := stream(t, context.Background(), server, "停一下")
	defer response.Body.Close()
	cancelled := false
	got := events(frames(t, bufio.NewReader(response.Body), func(f frame) {
		if f.Event == "text" && !cancelled {
			cancelled = true // the frames arrive while the turn runs
			h.send("POST", "/api/chats/"+chatID+"/cancel", "")
		}
	}))
	if got[0] != "start" || got[len(got)-1] != "cancelled" || len(got) > 50 {
		t.Fatalf("%v", got)
	}
	if rows := h.added(); len(rows) != 2 || rows[1].Status != "cancelled" || rows[1].Error != nil {
		t.Fatalf("%+v", rows)
	}
	if !h.lockFree() {
		t.Error("the lock is still held")
	}

	// the earlier cancel does not touch the next turn
	next := stream(t, context.Background(), server, "继续")
	defer next.Body.Close()
	list := frames(t, bufio.NewReader(next.Body), nil)
	if got := events(list); got[len(got)-1] != "done" {
		t.Errorf("%v", got)
	}
}

type piRecord struct {
	Pid int `json:"pid"`
}

func gone(t *testing.T, pid int) {
	t.Helper()
	if pid == 0 {
		t.Fatal("no process id recorded")
	}
	waitFor(t, "the process to exit", func() bool { return syscall.Kill(pid, 0) == syscall.ESRCH })
}

// Review focus 1.
func TestTurnClientDisconnectKillsPi(t *testing.T) {
	binary := fakePi(t)
	h := newHarness(t, using(runtime.NewPi(binary)))
	record := filepath.Join(t.TempDir(), "record.json")
	delta := filepath.Join(t.TempDir(), "stream.jsonl")
	if err := os.WriteFile(delta, []byte(`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"想"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "drained")
	config, err := json.Marshal(map[string]any{"record": record, "replay": delta, "hang": true, "drain": marker})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.deps.PiDir, "fake.json"), config, 0o600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(h.engine)
	defer server.Close()
	ctx, disconnect := context.WithCancel(context.Background())
	defer disconnect()
	response := stream(t, ctx, server, "会断开")
	defer response.Body.Close()
	frames(t, bufio.NewReader(response.Body), func(f frame) {
		if f.Event == "text" {
			disconnect()
		}
	})
	waitFor(t, "the answer row", func() bool { return len(h.added()) == 2 })
	if rows := h.added(); rows[1].Status != "cancelled" || rows[1].Content != "想" {
		t.Errorf("%+v", rows[1])
	}
	data, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	var seen piRecord
	if err := json.Unmarshal(data, &seen); err != nil {
		t.Fatal(err)
	}
	gone(t, seen.Pid)
	// R4-A1: what Pi started is left to finish rather than killed with it
	waitFor(t, "the tool process to finish", func() bool { _, err := os.Stat(marker); return err == nil })
	waitFor(t, "the lock", h.lockFree)
}

// Review focus 3.
func TestConcurrentSendLeavesNoOrphanRow(t *testing.T) {
	started, release := make(chan struct{}, 8), make(chan struct{})
	blocking := scripted(func(_ context.Context, _ runtime.RunInput, out chan<- runtime.Event) error {
		started <- struct{}{}
		<-release
		out <- runtime.Event{Kind: "done"}
		return nil
	})
	h := newHarness(t, using(blocking))

	first := make(chan *httptest.ResponseRecorder, 1)
	go func() { first <- h.say("第一次") }()
	<-started
	second := h.say("第二次")
	if second.Code != http.StatusConflict || !strings.Contains(second.Body.String(), "chat_running") {
		t.Errorf("second: %d %s", second.Code, second.Body)
	}
	close(release)
	<-first
	if rows := h.added(); len(rows) != 2 || rows[0].Content != "第一次" || rows[1].Role != "assistant" {
		t.Fatalf("%+v", rows)
	}

	// taken between the preflight and the turn: the stream ends with the holder's code and nothing is written
	var held func()
	racing := newHarness(t, func(d *agent.Deps) {})
	racing.deps.Runtimes = func(runtime.Spec) (runtime.Runtime, error) {
		release, err := runlock.Acquire(racing.base, "brief")
		held = release
		return blocking, err
	}
	racing.engine = agent.New(racing.deps)
	list := framesOf(t, racing.say("晚了一步"))
	if held != nil {
		defer held()
	}
	if got := events(list); !slices.Equal(got, []string{"error"}) || list[0].Data["text"] != "brief_running" {
		t.Errorf("%v", list)
	}
	if rows := racing.added(); len(rows) != 0 {
		t.Errorf("orphan rows %+v", rows)
	}
}

// Review focus 5.
func TestSettingsChangeDuringTurn(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	h := newHarness(t, using(scripted(func(_ context.Context, _ runtime.RunInput, out chan<- runtime.Event) error {
		close(started)
		<-release
		out <- runtime.Event{Kind: "text", Text: "照常"}
		out <- runtime.Event{Kind: "done"}
		return nil
	})))
	running := make(chan *httptest.ResponseRecorder, 1)
	go func() { running <- h.say("换设置之前") }()
	<-started
	if saved := h.send("PUT", "/api/settings", `{"runtime": "pi", "provider": "example", "model": "example-model"}`); saved.Code != 200 {
		t.Fatalf("%d %s", saved.Code, saved.Body)
	}
	close(release)
	if got := events(framesOf(t, <-running)); got[len(got)-1] != "done" {
		t.Errorf("%v", got)
	}
	if rows := h.added(); len(rows) != 2 || rows[1].Status != "ok" || rows[1].Content != "照常" {
		t.Errorf("%+v", rows)
	}
	next := h.say("换了之后")
	if next.Code != http.StatusConflict || !strings.Contains(next.Body.String(), "chat_read_only") {
		t.Errorf("%d %s", next.Code, next.Body)
	}
}

// AC-47: the fake runtime of the normal build has no script.
func TestFakeWithoutScriptOnlyStartAndDone(t *testing.T) {
	if runtime.ScriptInjection {
		t.Skip("built with -tags fakescript: the script comes from the environment")
	}
	t.Setenv("IA_AGENT_FAKE_SCRIPT", filepath.Join(contracttest.Root(t), "backend", "testdata", "agent", "fake_scripts", "chat_tools.json"))
	h := newHarness(t, nil)
	if got := events(framesOf(t, h.say("hi"))); !slices.Equal(got, []string{"start", "done"}) {
		t.Fatalf("%v", got)
	}
}

// The comparison and the pages run a scripted fake from a binary built with -tags fakescript.
func TestScriptedFakeFromTheEnvironment(t *testing.T) {
	if !runtime.ScriptInjection {
		t.Skip("needs -tags fakescript")
	}
	t.Setenv("IA_AGENT_FAKE_SCRIPT", filepath.Join(contracttest.Root(t), "backend", "testdata", "agent", "fake_scripts", "chat_tools.json"))
	h := newHarness(t, nil)
	got := events(framesOf(t, h.say("hi")))
	if len(got) != 13 || got[len(got)-1] != "done" {
		t.Fatalf("%v", got)
	}
}

// post_message loads the configuration outside any handler of its own, so what load_config refuses is answered by
// app.py: the whole message, no detail, and nothing is written.
func TestPostMessageAnswersARefusedConfigurationWhole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	for content, message := range map[string]string{
		"{oops": "Expecting property name enclosed in double quotes: line 1 column 2 (char 1)",
		"":      "Expecting value: line 1 column 1 (char 0)",
		"{} x":  "Extra data: line 1 column 4 (char 3)",
		`{"a":`: "Expecting value: line 1 column 6 (char 5)",
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		h := newHarness(t, func(d *agent.Deps) {
			d.Assistant = func() (config.Assistant, error) { return config.LoadAssistant(path) }
		})
		got := h.say("hi")
		want := "{\n  \"error\": \"" + message + "\"\n}"
		if got.Code != http.StatusBadRequest || got.Body.String() != want {
			t.Errorf("%q: %d %s", content, got.Code, got.Body.String())
		}
		if rows := h.added(); len(rows) != 0 {
			t.Errorf("%q wrote %d rows", content, len(rows))
		}
	}
}

// AC-7: the call detail hands the stored arguments on as they are: 100.0 stays a float, as in Python.
func TestCallArgsKeepTheirNumbers(t *testing.T) {
	h := newHarness(t, nil)
	h.exec("INSERT INTO v3_tool_calls (agent_session, mode, session, seq, tool, args) VALUES " +
		"('chat-" + chatID + "-9', 'chat', '2026-11-04', 1, 'get_account', '{\"quantity\": 100.0, \"n\": 3}'::jsonb)")
	got := h.send(http.MethodGet, "/api/chats/"+chatID+"/calls?agent_session=chat-"+chatID+"-9&ref=call:1", "")
	compact := strings.Join(strings.Fields(got.Body.String()), "")
	if got.Code != http.StatusOK || !strings.Contains(compact, `"quantity":100.0`) || !strings.Contains(compact, `"n":3`) {
		t.Errorf("%d %s", got.Code, got.Body)
	}
}
