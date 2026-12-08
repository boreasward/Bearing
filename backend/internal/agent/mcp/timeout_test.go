package mcp_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	portfolioclient "github.com/boreasward/Bearing/backend/internal/clients/portfolio"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
)

// R4-A6: "the answer did not come in time" (the write may well be done) is not "the service cannot be reached".
func TestTimeoutDistinctFromUnavailable(t *testing.T) {
	s := newSurface(t, contracttest.MCPSeededDB(t))
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(500 * time.Millisecond)
		_, _ = io.WriteString(w, `{"data": {}}`)
	}))
	defer slow.Close()
	refused := httptest.NewServer(http.NotFoundHandler())
	refused.Close()

	answer := func(owner string, within time.Duration) string {
		s.d.Portfolio = portfolioclient.New(owner, nil)
		ctx, cancel := context.WithTimeout(context.Background(), within)
		defer cancel()
		out := s.d.Call(ctx, env("chat", "late"), "get_account", json.RawMessage(`{}`))
		message, _ := out["error"].(string)
		return message
	}
	if got := answer(slow.URL, 100*time.Millisecond); got != "timeout" {
		t.Errorf("deadline: %q", got)
	}
	if got := answer(refused.URL, 5*time.Second); got != "unavailable" {
		t.Errorf("no connection: %q", got)
	}
	s.d.Portfolio = portfolioclient.New(slow.URL, &http.Client{Timeout: 100 * time.Millisecond})
	if got, _ := s.d.Call(context.Background(), env("chat", "late"), "get_account", json.RawMessage(`{}`))["error"].(string); got != "timeout" {
		t.Errorf("client timeout: %q", got)
	}
}

// AC-7: the arguments are stored as Python stores them: json.dumps of the parsed object, so a float is written with
// Python's repr and an integer stays one.
func TestRecordedArgsMatchPython(t *testing.T) {
	s := newSurface(t, contracttest.MCPSeededDB(t))
	const sent = `{"price": 31.20, "quantity": 1e2, "n": 3, "nested": {"a": [1.50, 2, -0.0], "b": 1E+2}, "text": "止损\n<"}`
	// python3: json.dumps(json.loads(sent), sort_keys=True, ensure_ascii=False)
	const python = `{"n": 3, "nested": {"a": [1.5, 2, -0.0], "b": 100.0}, "price": 31.2, "quantity": 100.0, "text": "止损\n<"}`
	s.d.Call(context.Background(), env("chat", "args"), "get_account", json.RawMessage(sent))
	var stored, wanted string
	if err := s.conn.Raw("SELECT args::text FROM v3_tool_calls WHERE agent_session = 'args'").Scan(&stored).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.conn.Raw("SELECT (?::jsonb)::text", python).Scan(&wanted).Error; err != nil {
		t.Fatal(err)
	}
	if stored != wanted {
		t.Errorf("stored %s\nPython %s", stored, wanted)
	}
}
