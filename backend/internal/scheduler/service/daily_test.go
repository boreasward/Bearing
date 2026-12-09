package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/platform/runlock"
	"github.com/boreasward/Bearing/backend/internal/scheduler/service"
)

func encoded(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestOrderAndNoCollect(t *testing.T) {
	w := newWorld(t, friday)
	w.model()
	result, err := w.run()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"research facts/run", "agent brief/run", "research signals/close-unprocessed",
		"research brief/render", "send signals", "portfolio weekly", "send signals"}
	if got := w.steps(); !slices.Equal(got, want) {
		t.Errorf("steps %v", got)
	}
	first := slices.Index(w.events, "research facts/run")
	for _, probe := range []string{"research healthz", "portfolio healthz", "agent healthz", "marketdata healthz",
		"research dbid", "portfolio dbid", "agent dbid", "marketdata dbid"} {
		if at := slices.Index(w.events, probe); at < 0 || at > first {
			t.Errorf("%s: at %d, the facts run at %d", probe, at, first)
		}
	}
	if body := w.requests["facts/run"][0]; !strings.Contains(body, `"collect":true`) ||
		!strings.Contains(body, `"trigger":"scheduled"`) {
		t.Errorf("%s", body)
	}
	if got := encoded(t, result); got != `{"session":"2026-11-06","status":"final","attempts":1,"complete":true,`+
		`"pushed":true,"weekly_pushed":true,"brief_path":"`+filepath.Join(w.briefs, "2026-11-06.md")+`"}` {
		t.Errorf("%s", got)
	}
	var asked struct {
		Session string
		Lease   string
		Spec    struct{ Runtime, Provider, Model string }
		Budget  int `json:"budget_seconds"`
	}
	if err := json.Unmarshal([]byte(w.requests["brief/run"][0]), &asked); err != nil || asked.Lease == "" ||
		asked.Session != friday || asked.Spec.Model != "model-a1" || asked.Budget != 1200 {
		t.Errorf("%+v %v", asked, err)
	}
	if _, held := runlock.Holder(w.base); held {
		t.Error("the lock is still held after the run")
	}

	w = newWorld(t, wednesday)
	if _, err := w.run(func(_ *service.Deps, o *service.Options) { o.Collect = false }); err != nil {
		t.Fatal(err)
	}
	if body := w.requests["facts/run"][0]; !strings.Contains(body, `"collect":false`) {
		t.Errorf("%s", body)
	}
	if slices.ContainsFunc(w.events, func(e string) bool { return strings.HasPrefix(e, "marketdata") }) {
		t.Errorf("marketdata was asked: %v", w.events)
	}
}

func TestSessionDayRows(t *testing.T) {
	w := newWorld(t, friday)
	w.model()
	if _, err := w.run(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(w.briefs, "2026-11-06.md")
	file, err := os.ReadFile(path)
	if err != nil || string(file) != "# 终稿 2026-11-06（final）\n" {
		t.Fatalf("%q %v", file, err)
	}
	row := w.row(friday)
	for column, want := range map[string]string{
		"run_id": "v3-run-1", "status": "final", "error": "", "draft_md": "# 草稿 2026-11-06\n", "final_md": string(file),
		"summary": "", "agenda": `{"complete":true,"summary_pending":false}`, "runtime": "fake", "provider": "prov-a",
		"model": "model-a1", "usage": `{"input":4,"output":5,"total":9}`, "elapsed_seconds": "31",
		"weekly_md": "# 周报 2026-11-06\n", "pushed_error_at": "",
	} {
		if row[column] != want {
			t.Errorf("%s = %q, want %q", column, row[column], want)
		}
	}
	if row["pushed_final_at"] == "" || row["pushed_weekly_at"] == "" {
		t.Errorf("%v", row)
	}
	if len(w.sent) != 2 || w.sent[0].Content != "今日操作\n简报文件："+path || w.sent[1].Content != "# 周报 2026-11-06\n" {
		t.Errorf("%+v", w.sent)
	}

	// a second run of the day: the row is written again, nothing is pushed again
	result, err := w.run()
	if err != nil || result.Pushed || result.WeeklyPushed || len(w.sent) != 0 || result.Status != "final" {
		t.Errorf("%+v %v %v", result, err, w.sent)
	}
	if again := w.row(friday); again["run_id"] != "v3-run-2" || again["pushed_final_at"] != row["pushed_final_at"] {
		t.Errorf("%v", again)
	}
}

func TestNoModelDay(t *testing.T) {
	w := newWorld(t, friday)
	result, err := w.run()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"research facts/run", "research signals/close-unprocessed", "research brief/render",
		"portfolio weekly", "send signals"}
	if got := w.steps(); !slices.Equal(got, want) {
		t.Errorf("steps %v", got)
	}
	if result.Status != "draft" || result.Pushed || !result.WeeklyPushed || result.Attempts != 0 ||
		service.ExitCode(result, nil) != 0 {
		t.Errorf("%+v", result)
	}
	row := w.row(friday)
	if row["status"] != "draft" || row["final_md"] != "# 终稿 2026-11-06（draft）\n" || row["runtime"] != "" ||
		row["usage"] != "{}" || row["agenda"] != "{}" || row["pushed_final_at"] != "" {
		t.Errorf("%v", row)
	}
	// a half selection is no selection
	w = newWorld(t, wednesday)
	w.conn.Exec("INSERT INTO v3_settings (key, value) VALUES ('runtime', 'pi'), ('model', 'm')")
	if result, err = w.run(); err != nil || result.Status != "draft" || len(w.sent) != 0 {
		t.Errorf("%+v %v", result, err)
	}
	// unless the run names one
	result, err = w.run(func(_ *service.Deps, o *service.Options) {
		o.Spec = &service.Spec{Runtime: "fake", Provider: "p", Model: "m2"}
	})
	if err != nil || result.Status != "final" || w.row(wednesday)["model"] != "m2" {
		t.Errorf("%+v %v", result, err)
	}
}

func TestErrorDay(t *testing.T) {
	for _, c := range []struct {
		reason, lead string
		holdings     bool
	}{
		{"基准日线缺失：SPY: insufficient_history", "今天无法检查止损：基准日线缺失：SPY: insufficient_history", true},
		{"计算失败：第一行\n第二行", "今天没有简报：计算失败：第一行", false},
	} {
		w := newWorld(t, friday)
		w.model()
		w.factsError, w.holdings = c.reason, c.holdings
		result, err := w.run()
		if err != nil {
			t.Fatal(err)
		}
		if got := w.steps(); !slices.Equal(got, []string{"research facts/run", "send signals"}) {
			t.Errorf("steps %v", got)
		}
		if result.Status != "error" || !result.Pushed || result.WeeklyPushed || service.ExitCode(result, nil) != 1 ||
			*result.BriefPath != filepath.Join(w.briefs, "2026-11-06.draft.md") {
			t.Errorf("%+v", result)
		}
		if len(w.sent) != 1 || w.sent[0].Content != c.lead {
			t.Errorf("%+v", w.sent)
		}
		row := w.row(friday)
		if row["status"] != "error" || row["error"] != c.reason || row["pushed_error_at"] == "" || row["weekly_md"] != "" {
			t.Errorf("%v", row)
		}
		if result, err = w.run(); err != nil || result.Pushed || len(w.sent) != 0 {
			t.Errorf("again: %+v %v", result, err)
		}
	}
}

func TestErrorThenSuccess(t *testing.T) {
	w := newWorld(t, wednesday)
	w.model()
	w.factsError = "基准日线缺失"
	if _, err := w.run(); err != nil {
		t.Fatal(err)
	}
	w.factsError = ""
	result, err := w.run()
	if err != nil || result.Status != "final" || !result.Pushed {
		t.Fatalf("%+v %v", result, err)
	}
	row := w.row(wednesday)
	if row["status"] != "final" || row["error"] != "" || row["pushed_error_at"] == "" || row["pushed_final_at"] == "" {
		t.Errorf("%v", row)
	}
	if result, err = w.run(); err != nil || result.Pushed || len(w.sent) != 0 {
		t.Errorf("%+v %v", result, err)
	}
}

// Whatever the session came to, the day is closed, finalised and pushed.
func TestSessionFailures(t *testing.T) {
	session := func(reason string) map[string]any {
		return map[string]any{"attempts": 1, "complete": false, "usage": map[string]int{"input": 1, "output": 0, "total": 1},
			"elapsed_seconds": 2.0, "error": reason, "agenda": map[string]any{"complete": false}}
	}
	cases := map[string]struct {
		agent func(w *world) func(http.ResponseWriter, *http.Request)
		error string
	}{
		"the runtime does not start": {func(w *world) func(http.ResponseWriter, *http.Request) {
			return w.answerSession(session("runtime_crashed"))
		}, "runtime_crashed"},
		"timeout": {func(w *world) func(http.ResponseWriter, *http.Request) {
			return w.answerSession(session("timeout"))
		}, "timeout"},
		"the budget is gone": {func(w *world) func(http.ResponseWriter, *http.Request) {
			return w.answerSession(session("budget_exhausted"))
		}, "budget_exhausted"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, wednesday)
			w.model()
			w.agent = c.agent(w)
			result, err := w.run()
			if err != nil {
				t.Fatal(err)
			}
			row := w.row(wednesday)
			if result.Status != "final" || !result.Pushed || result.Complete || row["status"] != "final" ||
				!strings.HasPrefix(row["error"], c.error) || row["final_md"] == "" || len(w.sent) != 1 {
				t.Errorf("%+v %v %v", result, row, w.sent)
			}
			if !slices.Contains(w.events, "research signals/close-unprocessed") {
				t.Errorf("%v", w.events)
			}
		})
	}
}

// The agent goes away in the middle of the session. The first period of this job (phase 5, K8) finished the day from
// the agenda in research and pushed a brief without the model's work; that is withdrawn (phase 6, plan K3): the agent
// being away is not a session that failed, and a day finalised that way can never be completed. Nothing is finalised or
// pushed, and running again after the agent is back does the day (TestAgentUnavailableThenRerun).
func TestSessionDayAgentDropsMidway(t *testing.T) {
	w := newWorld(t, wednesday)
	w.model()
	w.agent = resetConnection(t)
	result, err := w.run()
	var unavailable *service.AgentUnavailable
	if !errors.As(err, &unavailable) || service.ExitCode(result, err) != 1 {
		t.Fatalf("%+v %v", result, err)
	}
	row := w.row(wednesday)
	if len(w.sent) != 0 || row["status"] != "draft" || row["pushed_final_at"] != "" || row["usage"] != "{}" {
		t.Errorf("%v %v", row, w.sent)
	}
}

// resetConnection is an agent that closes the connection without answering.
func resetConnection(t *testing.T) func(http.ResponseWriter, *http.Request) {
	return func(rw http.ResponseWriter, _ *http.Request) {
		connection, _, err := rw.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		_ = connection.Close()
	}
}

// R5-S1 (AC-11, AC-12): an agent that cannot be asked, or that answers something other than a finished session, ends
// the run with exit code 1 and leaves the day as it was: no signal closed, no brief rendered, nothing pushed.
func TestAgentUnavailableNotPushed(t *testing.T) {
	status := func(code int, body map[string]any) func(*world) {
		return func(w *world) {
			w.agent = func(rw http.ResponseWriter, _ *http.Request) { reply(rw, code, body) }
		}
	}
	cases := map[string]func(w *world){
		"connection refused": func(w *world) { w.servers["agent"].Close() },
		"connection reset":   func(w *world) { w.agent = resetConnection(t) },
		"500":                status(500, map[string]any{"error": "internal"}),
		"502":                status(502, map[string]any{"error": "bad gateway"}),
		"409 brief_running":  status(409, map[string]any{"error": "brief_running"}),
		"409 lease_invalid":  status(409, map[string]any{"error": "lease_invalid"}),
		"503 shutting down":  status(503, map[string]any{"error": "agent_shutting_down"}),
		"200 cancelled": status(200, map[string]any{"attempts": 1, "complete": false, "usage": map[string]int{},
			"elapsed_seconds": 1, "error": "cancelled", "agenda": map[string]any{}}),
	}
	for name, arrange := range cases {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, wednesday)
			w.model()
			arrange(w)
			result, err := w.run()
			var unavailable *service.AgentUnavailable
			if !errors.As(err, &unavailable) || service.ExitCode(result, err) != 1 ||
				!strings.Contains(err.Error(), "agent 不可用") {
				t.Fatalf("%+v %v", result, err)
			}
			row := w.row(wednesday)
			if len(w.sent) != 0 || row["status"] != "draft" || row["pushed_final_at"] != "" || row["final_md"] != "" {
				t.Errorf("a day was finished: %v %v", row, w.sent)
			}
			for _, event := range w.events {
				if strings.HasSuffix(event, "signals/close-unprocessed") || strings.HasSuffix(event, "brief/render") ||
					strings.HasPrefix(event, "send") {
					t.Errorf("%s after an agent that was not there: %v", event, w.events)
				}
			}
		})
	}
}

// The agent restarts in the middle of the 11:30 session (review focus 1): the first run ends with exit code 1 and
// nothing finished; the second finalises and pushes once; the third pushes nothing.
func TestAgentUnavailableThenRerun(t *testing.T) {
	w := newWorld(t, wednesday)
	w.model()
	normal := w.agent
	w.agent = resetConnection(t)
	result, err := w.run()
	if err == nil || service.ExitCode(result, err) != 1 || len(w.sent) != 0 || w.row(wednesday)["status"] != "draft" {
		t.Fatalf("first: %+v %v %v", result, err, w.row(wednesday))
	}
	w.agent = normal
	result, err = w.run()
	row := w.row(wednesday)
	if err != nil || result.Status != "final" || !result.Pushed || len(w.sent) != 1 || row["status"] != "final" ||
		row["pushed_final_at"] == "" {
		t.Fatalf("second: %+v %v %v %v", result, err, row, w.sent)
	}
	result, err = w.run()
	if err != nil || result.Pushed || len(w.sent) != 0 {
		t.Errorf("third: %+v %v %v", result, err, w.sent)
	}
}

// A run that is told to stop during the session still closes the day's signals, and pushes nothing.
func TestSessionDayInterrupted(t *testing.T) {
	w := newWorld(t, wednesday)
	w.model()
	ctx, cancel := context.WithCancel(context.Background())
	w.agent = func(rw http.ResponseWriter, r *http.Request) {
		cancel()
		<-r.Context().Done()
	}
	result, err := service.RunDaily(ctx, w.deps(), service.Options{Now: runAt})
	if !errors.Is(err, context.Canceled) || service.ExitCode(result, err) != 1 {
		t.Fatalf("%+v %v", result, err)
	}
	if !slices.Contains(w.events, "research signals/close-unprocessed") || len(w.sent) != 0 ||
		w.row(wednesday)["status"] != "draft" {
		t.Errorf("%v %v", w.events, w.row(wednesday))
	}
}

func TestWeeklyBoundaries(t *testing.T) {
	for session, weekly := range map[string]bool{
		friday:       true,
		"2026-04-02": true, // Good Friday is closed
		"2026-12-31": true, // and New Year's day: the week crosses the year
		wednesday:    false,
		"2026-11-05": false,
	} {
		w := newWorld(t, session)
		result, err := w.run()
		if err != nil || result.WeeklyPushed != weekly || slices.Contains(w.events, "portfolio weekly") != weekly {
			t.Errorf("%s: %+v %v", session, result, err)
		}
		if !weekly {
			continue
		}
		if body := w.requests["weekly"][0]; !strings.Contains(body, `"week_end":"`+session+`"`) {
			t.Errorf("%s: %s", session, body)
		}
		if result, err = w.run(); err != nil || result.WeeklyPushed || len(w.sent) != 0 {
			t.Errorf("%s again: %+v %v", session, result, err)
		}
	}
}

func TestPushFailure(t *testing.T) {
	failed := func(t *testing.T, result service.RunResult, err error, kind string) {
		t.Helper()
		var push *service.PushFailed
		if !errors.As(err, &push) || push.Kind != kind || service.ExitCode(result, err) != 1 ||
			err.Error() != "推送失败："+kind+"：HTTP 500" {
			t.Errorf("%+v %v", result, err)
		}
	}
	t.Run("brief", func(t *testing.T) {
		w := newWorld(t, friday)
		w.model()
		w.sendFails = func(string) bool { return true }
		result, err := w.run()
		failed(t, result, err, "简报")
		row := w.row(friday)
		if row["final_md"] == "" || row["pushed_final_at"] != "" || row["weekly_md"] != "" ||
			slices.Contains(w.events, "portfolio weekly") {
			t.Errorf("%v %v", row, w.events)
		}
		w.sendFails = nil
		if result, err = w.run(); err != nil || !result.Pushed || !result.WeeklyPushed {
			t.Errorf("%+v %v", result, err)
		}
	})
	t.Run("error notice", func(t *testing.T) {
		w := newWorld(t, wednesday)
		w.factsError = "x"
		w.sendFails = func(string) bool { return true }
		result, err := w.run()
		failed(t, result, err, "错误通知")
		if row := w.row(wednesday); row["status"] != "error" || row["pushed_error_at"] != "" {
			t.Errorf("%v", row)
		}
	})
	t.Run("weekly", func(t *testing.T) {
		w := newWorld(t, friday)
		w.sendFails = func(string) bool { return true }
		result, err := w.run()
		failed(t, result, err, "周报")
		if row := w.row(friday); row["weekly_md"] == "" || row["pushed_weekly_at"] != "" {
			t.Errorf("%v", row)
		}
	})
}

// A long message fails at its second part: the first one has gone, and the next run starts from the first again.
func TestPushFailureBetweenParts(t *testing.T) {
	w := newWorld(t, wednesday)
	w.model()
	w.agent = w.answerSession(map[string]any{"attempts": 1, "complete": true, "usage": map[string]int{},
		"elapsed_seconds": 1, "error": nil, "agenda": map[string]any{}})
	parts := 0
	w.sendFails = func(string) bool { parts++; return parts == 2 }
	deps := w.deps()
	deps.Research = longLines{deps.Research}
	_, err := service.RunDaily(context.Background(), deps, service.Options{Now: runAt})
	var push *service.PushFailed
	if !errors.As(err, &push) || len(w.sent) != 1 || w.row(wednesday)["pushed_final_at"] != "" {
		t.Fatalf("%v %d", err, len(w.sent))
	}
	first := w.sent[0].Content
	w.sent, w.sendFails = nil, nil
	if _, err := service.RunDaily(context.Background(), deps, service.Options{Now: runAt}); err != nil ||
		len(w.sent) != 2 || w.sent[0].Content != first {
		t.Fatalf("%v %d", err, len(w.sent))
	}
}

func TestDatabaseUnavailable(t *testing.T) {
	w := newWorld(t, friday)
	pool, err := w.conn.DB()
	if err != nil {
		t.Fatal(err)
	}
	deps := w.deps()
	_ = pool.Close()
	result, err := service.RunDaily(context.Background(), deps, service.Options{Now: runAt})
	var unavailable *service.Unavailable
	if !errors.As(err, &unavailable) || service.ExitCode(result, err) != 2 || !strings.HasPrefix(err.Error(), "数据库不可用：") ||
		len(w.sent) != 0 || len(w.steps()) != 0 {
		t.Fatalf("%+v %v %v", result, err, w.events)
	}
}

// research says the facts job cannot reach the database (a missing migration is an error day instead).
func TestFactsRefused(t *testing.T) {
	w := newWorld(t, friday)
	w.factsAnswer = 503
	result, err := w.run()
	if err == nil || err.Error() != "数据库不可用：数据库不可达" || service.ExitCode(result, err) != 2 ||
		w.count("SELECT count(*) FROM v3_briefs") != 0 {
		t.Fatalf("%+v %v", result, err)
	}
	w.factsAnswer = 500
	result, err = w.run()
	if err == nil || service.ExitCode(result, err) != 1 || w.count("SELECT count(*) FROM v3_briefs") != 0 {
		t.Fatalf("%+v %v", result, err)
	}
}

// A step after the session fails: what was stored stays, and the next run converges.
func TestRenderFailureKeepsTheRowAndConverges(t *testing.T) {
	w := newWorld(t, wednesday)
	w.model()
	w.renderFails = true
	result, err := w.run()
	if err == nil || service.ExitCode(result, err) != 1 || w.row(wednesday)["status"] != "final" || len(w.sent) != 0 {
		t.Fatalf("%+v %v %v", result, err, w.row(wednesday))
	}
	w.renderFails = false
	if result, err = w.run(); err != nil || !result.Pushed {
		t.Fatalf("%+v %v", result, err)
	}
}

func TestBusyWritesNothing(t *testing.T) {
	w := newWorld(t, friday)
	release, err := runlock.Acquire(w.base, "chat")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	result, err := service.RunDaily(context.Background(), w.deps(), service.Options{Now: runAt, Collect: true})
	if err != nil || service.ExitCode(result, err) != 3 || len(w.events) != 0 {
		t.Fatalf("%+v %v %v", result, err, w.events)
	}
	if got := encoded(t, result); got != `{"session":null,"status":"busy","attempts":0,"complete":false,"pushed":false,`+
		`"weekly_pushed":false,"brief_path":null}` {
		t.Errorf("%s", got)
	}
	if _, err := os.Stat(w.briefs); !os.IsNotExist(err) || w.count("SELECT count(*) FROM v3_briefs") != 0 {
		t.Errorf("something was written: %v", err)
	}
}

func TestLogsHaveStepsNoSecrets(t *testing.T) {
	w := newWorld(t, friday)
	w.model()
	if _, err := w.run(); err != nil {
		t.Fatal(err)
	}
	log := w.log.String()
	for _, step := range []string{"lock", "preflight", "facts", "brief_row", "session", "close_unprocessed", "render",
		"push", "weekly"} {
		if !strings.Contains(log, "daily: step="+step+" status=ok") {
			t.Errorf("no line of %s:\n%s", step, log)
		}
	}
	w.renderFails = true
	if _, err := w.run(); err == nil || !strings.Contains(w.log.String(), "daily: step=render status=failed") {
		t.Errorf("%v:\n%s", err, w.log.String())
	}
	if strings.Contains(w.log.String()+log, "postgres://") || strings.Contains(w.log.String()+log, "postgresql://") {
		t.Errorf("a database address:\n%s", log)
	}
}

func TestBudgetAndSpecOverride(t *testing.T) {
	w := newWorld(t, wednesday)
	w.model()
	seconds := 7
	if _, err := w.run(func(_ *service.Deps, o *service.Options) {
		o.BudgetSeconds, o.Spec = &seconds, &service.Spec{Runtime: "fake", Provider: "p", Model: "m2"}
		o.Now = time.Date(2026, 11, 5, 3, 30, 0, 0, time.UTC)
	}); err != nil {
		t.Fatal(err)
	}
	body := w.requests["brief/run"][0]
	if !strings.Contains(body, `"budget_seconds":7`) || !strings.Contains(body, `"model":"m2"`) {
		t.Errorf("%s", body)
	}
	if facts := w.requests["facts/run"][0]; !strings.Contains(facts, `"now":"2026-11-05T03:30:00Z"`) {
		t.Errorf("%s", facts)
	}
}
