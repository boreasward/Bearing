package handler_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/scheduler"
	"github.com/boreasward/Bearing/backend/internal/scheduler/service"
)

func TestDailyRunEndpoint(t *testing.T) {
	day, path := "2026-11-04", "/b/2026-11-04.md"
	var asked service.Options
	var outcome service.RunResult
	var failure error
	engine := scheduler.New(scheduler.Deps{
		Context: context.Background(),
		Now:     func() time.Time { return time.Date(2026, 11, 5, 3, 30, 0, 0, time.UTC) },
		Run: func(_ context.Context, o service.Options) (service.RunResult, error) {
			asked = o
			return outcome, failure
		},
	})
	post := func(body string) (int, map[string]json.RawMessage) {
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/internal/daily/run", strings.NewReader(body)))
		var out map[string]json.RawMessage
		if err := json.Unmarshal(recorder.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s: %v", recorder.Body.String(), err)
		}
		return recorder.Code, out
	}
	for _, c := range []struct {
		name         string
		result       service.RunResult
		err          error
		status, exit int
		message      string
	}{
		{"final", service.RunResult{Session: &day, Status: "final", BriefPath: &path}, nil, 200, 0, "null"},
		{"draft", service.RunResult{Session: &day, Status: "draft"}, nil, 200, 0, "null"},
		{"facts error", service.RunResult{Session: &day, Status: "error"}, nil, 500, 1, "null"},
		{"push failed", service.RunResult{}, &service.PushFailed{Kind: "简报", Reason: "HTTP 500"}, 500, 1,
			`"推送失败：简报：HTTP 500"`},
		{"database", service.RunResult{}, &service.Unavailable{Reason: "数据库不可达"}, 503, 2, `"数据库不可用：数据库不可达"`},
		{"mismatch", service.RunResult{}, &service.Mismatch{Service: "agent"}, 503, 2, `"数据库不一致：agent 连的库与本进程不同"`},
		{"busy", service.RunResult{Status: "busy"}, nil, 409, 3, "null"},
	} {
		outcome, failure = c.result, c.err
		status, body := post(`{}`)
		if status != c.status || string(body["exit_code"]) != string(rune('0'+c.exit)) || string(body["error"]) != c.message {
			t.Errorf("%s: %d %s %s", c.name, status, body["exit_code"], body["error"])
		}
		if c.err == nil {
			want, _ := json.Marshal(c.result)
			if string(body["result"]) != string(want) {
				t.Errorf("%s: %s", c.name, body["result"])
			}
		} else if string(body["result"]) != "null" {
			t.Errorf("%s: %s", c.name, body["result"])
		}
	}
	outcome, failure = service.RunResult{Status: "draft"}, nil
	if post(""); !asked.Collect || asked.Spec != nil || asked.Now.Hour() != 3 {
		t.Errorf("%+v", asked)
	}
	if status, _ := post(`{"collect": false, "spec": {"runtime": "fake", "provider": "p", "model": "m"}}`); status != 200 ||
		asked.Collect || asked.Spec == nil || asked.Spec.Model != "m" {
		t.Errorf("%d %+v", status, asked)
	}
	if status, _ := post(`{"collect": false, "spec": {"runtime": "agy", "provider": "antigravity", "model": "gemini-4-neon-high"}}`); status != 200 ||
		asked.Collect || asked.Spec == nil || asked.Spec.Runtime != "agy" || asked.Spec.Provider != "antigravity" || asked.Spec.Model != "gemini-4-neon-high" {
		t.Errorf("agy spec: %d %+v", status, asked)
	}
	asked = service.Options{}
	for _, bad := range []string{`{"collect": 1}`, `[1]`, `{"spec": {"runtime": "fake"}}`,
		`{"spec": {"runtime": "other", "provider": "p", "model": "m"}}`} {
		status, body := post(bad)
		if status != 400 || string(body["exit_code"]) != "2" || string(body["error"]) == "null" || !asked.Now.IsZero() {
			t.Errorf("%s: %d %s", bad, status, body["error"])
		}
	}
	if status, body := post(`{"spec": {"runtime": "other", "provider": "p", "model": "m"}}`); status != 400 ||
		string(body["error"]) != `"spec 需要 runtime（pi、agy 或 fake）、provider、model 全部给出"` {
		t.Errorf("unknown runtime error: %d %s", status, body["error"])
	}
}

func TestHealthz(t *testing.T) {
	engine := scheduler.New(scheduler.Deps{})
	server := httptest.NewServer(engine)
	defer server.Close()
	response, err := http.Get(server.URL + "/internal/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	if response.StatusCode != 200 || string(body) != `{"runtime_base":null,"status":"ok"}` {
		t.Errorf("%d %s", response.StatusCode, body)
	}
}

// R5-S4: the scheduler too says which runtime directory it resolved, for the agent's side of the same comparison.
func TestHealthzRuntimeBase(t *testing.T) {
	get := func(base func() (string, error)) (int, map[string]any) {
		engine := scheduler.New(scheduler.Deps{Context: context.Background(), RuntimeBase: base})
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/internal/healthz", nil))
		var out map[string]any
		if err := json.Unmarshal(recorder.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s: %v", recorder.Body.String(), err)
		}
		return recorder.Code, out
	}
	code, body := get(func() (string, error) { return "/x/runtime", nil })
	if code != 200 || body["status"] != "ok" || body["runtime_base"] != "/x/runtime" {
		t.Errorf("%d %v", code, body)
	}
	code, body = get(func() (string, error) { return "", errors.New("no directory") })
	if value, present := body["runtime_base"]; code != 200 || body["status"] != "ok" || !present || value != nil {
		t.Errorf("an unresolvable directory: %d %v", code, body)
	}
	if code, body = get(nil); code != 200 || body["runtime_base"] != nil {
		t.Errorf("no resolver: %d %v", code, body)
	}
}

// R5-S2: the service takes the time limit of a run from IA_DAILY_TIMEOUT, as the timer's ia daily run does.
func TestDailyRunTimeoutFromEnvironment(t *testing.T) {
	var asked service.Options
	run := func(service.RunResult, error) func(context.Context, service.Options) (service.RunResult, error) {
		return func(_ context.Context, o service.Options) (service.RunResult, error) {
			asked = o
			return service.RunResult{Status: "final"}, nil
		}
	}(service.RunResult{}, nil)
	post := func(env string) int {
		engine := scheduler.New(scheduler.Deps{Context: context.Background(), Run: run,
			Getenv: func(string) string { return env }})
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/internal/daily/run", strings.NewReader(`{}`)))
		return recorder.Code
	}
	if code := post("90m"); code != 200 || asked.Timeout != 90*time.Minute {
		t.Errorf("90m: %d %v", code, asked.Timeout)
	}
	if code := post(""); code != 200 || asked.Timeout != 0 {
		t.Errorf("unset: %d %v", code, asked.Timeout)
	}
	asked = service.Options{Timeout: -1}
	if code := post("abc"); code != 500 || asked.Timeout != -1 {
		t.Errorf("a value that is no duration must not start a run: %d %v", code, asked.Timeout)
	}
}
