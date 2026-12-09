package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/agent"
	"github.com/boreasward/Bearing/backend/internal/agent/runtime"
	"github.com/boreasward/Bearing/backend/internal/clients"
	agentclient "github.com/boreasward/Bearing/backend/internal/clients/agent"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/runlock"
)

// POST /internal/brief/run answers when the session has ended; the daily job calls it through the agent client.
func TestBriefRunEndpoint(t *testing.T) {
	started := 0
	h := newHarness(t, func(d *agent.Deps) {
		realTools(t, d)
		d.Runtimes = func(runtime.Spec) (runtime.Runtime, error) {
			started++
			return scripted(func(context.Context, runtime.RunInput, chan<- runtime.Event) error {
				return errors.New("no model here")
			}), nil
		}
	})
	server := httptest.NewServer(h.engine)
	defer server.Close()
	client := agentclient.New(server.URL, nil)
	day := basis.DateOf(time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC))
	refusal := func(status int, body string) {
		t.Helper()
		_, err := client.BriefRun(context.Background(), agentclient.BriefRunRequest{Session: day})
		var refused *clients.StatusError
		var compact bytes.Buffer
		if errors.As(err, &refused) {
			_ = json.Compact(&compact, refused.Body)
		}
		if refused == nil || refused.Status != status || compact.String() != body {
			t.Errorf("want %d %s, got %v", status, body, err)
		}
	}
	h.exec("DELETE FROM v3_settings")
	refusal(400, `{"error":"no_runtime_selected"}`)
	h.exec("INSERT INTO v3_settings (key, value) VALUES ('runtime', 'fake'), ('provider', 'p'), ('model', 'm')")
	for holder, code := range map[string]string{"chat": "chat_running", "brief": "brief_running"} {
		release, err := runlock.Acquire(h.base, holder)
		if err != nil {
			t.Fatal(err)
		}
		refusal(409, `{"error":"`+code+`"}`)
		release()
	}
	if started != 0 {
		t.Errorf("a refused request started a runtime %d times", started)
	}
	result, err := client.BriefRun(context.Background(), agentclient.BriefRunRequest{Session: day})
	if err != nil {
		t.Fatal(err)
	}
	var agenda struct {
		Complete *bool `json:"complete"`
	}
	if err := json.Unmarshal(result.Agenda, &agenda); err != nil || agenda.Complete == nil {
		t.Errorf("agenda %s %v", result.Agenda, err)
	}
	if started != 1 || result.Attempts != 1 || result.Complete || result.Error == nil || *result.Error != "no model here" {
		t.Errorf("started %d, result %+v", started, result)
	}
	for _, body := range []string{`{}`, `{"session":"yesterday"}`, `{"session":5}`} {
		response := h.send("POST", "/internal/brief/run", body)
		if response.Code != 400 || !strings.Contains(response.Body.String(), "invalid_argument: session 需为 YYYY-MM-DD") {
			t.Errorf("%s: %d %s", body, response.Code, response.Body)
		}
	}
}
