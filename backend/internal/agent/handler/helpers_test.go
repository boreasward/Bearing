package handler_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/agent"
	"github.com/boreasward/Bearing/backend/internal/agent/runtime"
	"github.com/boreasward/Bearing/backend/internal/agent/service"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/platform/runlock"
)

const chatID = "00000000-0000-4000-8000-000000000001"

// harness is the service on a freshly seeded database, with a runtime directory and a Pi directory of its own.
type harness struct {
	t      *testing.T
	db     *gorm.DB
	base   string // INVESTMENT_ASSISTANT_RUNTIME_BASE
	deps   agent.Deps
	engine http.Handler
}

// newHarness also points the Pi launcher at one that knows no login: no test ever starts the real Pi.
func newHarness(t *testing.T, mutate func(*agent.Deps)) *harness {
	t.Helper()
	conn := contracttest.SeededDB(t)
	scratch := t.TempDir()
	h := &harness{t: t, db: conn, base: filepath.Join(scratch, "runtime")}
	piDir := filepath.Join(scratch, "pi")
	write := func(path, content string, mode os.FileMode) {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(piDir, "models.json"), `{"providers": {"example": {"models": [{"id": "example-model"}]}}}`, 0o600)
	write(filepath.Join(scratch, "pi-bin"), "#!/bin/sh\necho '{\"status\": \"missing\"}'\n", 0o700)
	t.Setenv("INVESTMENT_ASSISTANT_RUNTIME_BASE", h.base)
	t.Setenv("INVESTMENT_ASSISTANT_PI_DIR", piDir)
	t.Setenv("INVESTMENT_ASSISTANT_PI_BIN", filepath.Join(scratch, "pi-bin"))
	t.Setenv("INVESTMENT_ASSISTANT_AGY_BIN", filepath.Join(scratch, "no-agy"))
	h.deps = agent.Deps{
		DB: conn, Now: func() time.Time { return contracttest.SeedNow },
		Assistant: func() (config.Assistant, error) { return config.DefaultAssistant(), nil },
		PiDir:     piDir, Turns: service.NewTurns(), Tools: stubTools(),
		MCP:      runtime.MCPInput{DatabaseURL: "postgresql://test@127.0.0.1:55433/unused"},
		Playbook: filepath.Join(contracttest.Root(t), "agent", "playbook.md"),
	}
	if mutate != nil {
		mutate(&h.deps)
	}
	h.engine = agent.New(h.deps)
	return h
}

// stubTools answers the calls of the fake scripts as the Python tool surface did in the snapshots.
func stubTools() runtime.ToolCaller {
	var mutex sync.Mutex
	calls := map[string]int{}
	return func(_ context.Context, env runtime.ToolEnv, tool string, _ json.RawMessage) map[string]any {
		mutex.Lock()
		defer mutex.Unlock()
		calls[env.AgentSession]++
		out := map[string]any{"ref": "call:" + strconv.Itoa(calls[env.AgentSession])}
		if tool == "get_checkup" {
			out["error"] = "invalid_ticker"
		}
		return out
	}
}

func (h *harness) exec(statement string) {
	h.t.Helper()
	if err := h.db.Exec(statement).Error; err != nil {
		h.t.Fatal(err)
	}
}

// send performs a request; a non-empty body is sent as JSON.
func (h *harness) send(method, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	recorder := httptest.NewRecorder()
	h.engine.ServeHTTP(recorder, request)
	return recorder
}

func (h *harness) say(text string) *httptest.ResponseRecorder {
	body, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		h.t.Fatal(err)
	}
	return h.send("POST", "/api/chats/"+chatID+"/messages", string(body))
}

type frame struct {
	Event string         `json:"event"`
	Data  map[string]any `json:"data"`
}

// frames reads SSE frames until the stream ends, handing each to seen as it arrives.
func frames(t *testing.T, stream *bufio.Reader, seen func(frame)) []frame {
	t.Helper()
	var out []frame
	name := ""
	for {
		line, err := stream.ReadString('\n')
		line = strings.TrimSuffix(line, "\n")
		switch {
		case strings.HasPrefix(line, "event: "):
			name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			var data map[string]any
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &data); err != nil {
				t.Fatalf("frame %q: %v", line, err)
			}
			out = append(out, frame{name, data})
			if seen != nil {
				seen(out[len(out)-1])
			}
		}
		if err != nil {
			return out
		}
	}
}

func framesOf(t *testing.T, recorder *httptest.ResponseRecorder) []frame {
	t.Helper()
	return frames(t, bufio.NewReader(strings.NewReader(recorder.Body.String())), nil)
}

func events(list []frame) []string {
	out := []string{}
	for _, f := range list {
		out = append(out, f.Event)
	}
	return out
}

type message struct {
	Seq          int
	Role         string
	Content      string
	Status       string
	Error        *string
	AgentSession *string
	Usage        string
	ToolRefs     string
}

// added are the messages after the two of the seed.
func (h *harness) added() []message {
	h.t.Helper()
	var out []message
	if err := h.db.Raw("SELECT seq, role, content, status, error, agent_session, usage::text AS usage, "+
		"tool_refs::text AS tool_refs FROM v3_chat_messages WHERE chat_id = ? AND seq > 2 ORDER BY seq", chatID).
		Scan(&out).Error; err != nil {
		h.t.Fatal(err)
	}
	return out
}

// waitFor polls until done says so.
func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	for range 500 {
		if done() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// lockFree reports that no session holds pi.lock.
func (h *harness) lockFree() bool {
	_, held := runlock.Holder(h.base)
	return !held
}

// scripted is a runtime made of a function.
type scripted func(ctx context.Context, in runtime.RunInput, out chan<- runtime.Event) error

func (scripted) Name() string { return "fake" }

func (s scripted) Run(ctx context.Context, in runtime.RunInput, out chan<- runtime.Event) error {
	return s(ctx, in, out)
}

func using(r runtime.Runtime) func(*agent.Deps) {
	return func(d *agent.Deps) {
		d.Runtimes = func(runtime.Spec) (runtime.Runtime, error) { return r, nil }
	}
}

func fakePi(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pi")
	build := exec.Command("go", "build", "-o", path, "../runtime/testdata/fakepi")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return path
}
