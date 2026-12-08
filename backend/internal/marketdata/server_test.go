package marketdata

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
)

func serve(t *testing.T, cfg config.Config) func(method, path, body string) (int, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	service, closeSources, err := NewService(cfg, func() (config.Assistant, config.Credentials, error) {
		return config.Assistant{}, config.Credentials{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeSources)
	engine := New(cfg, service)
	return func(method, path, body string) (int, string) {
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, httptest.NewRequest(method, path, strings.NewReader(body)))
		return recorder.Code, recorder.Body.String()
	}
}

func TestHealthz(t *testing.T) {
	call := serve(t, config.Config{})
	for _, c := range []struct {
		method, path string
		status       int
		body         string
	}{
		{"GET", "/internal/healthz", 200, `{"status":"ok"}`},
		{"GET", "/healthz", 404, `{"error":"not found"}`},
		{"POST", "/internal/healthz", 404, `{"error":"not found"}`},
		{"GET", "/internal/healthz/", 404, `{"error":"not found"}`},
	} {
		if status, body := call(c.method, c.path, ""); status != c.status || body != c.body {
			t.Errorf("%s %s: %d %q", c.method, c.path, status, body)
		}
	}
}

// Without a database the service still runs (dev.sh starts it next to the gateway) and collection answers 503.
func TestWithoutADatabase(t *testing.T) {
	for _, cfg := range []config.Config{{}, {DatabaseURL: "postgresql://test@127.0.0.1:1/none?connect_timeout=1"}} {
		call := serve(t, cfg)
		status, body := call(http.MethodPost, "/internal/collect", `{"families": ["bars"], "scope": "daily", `+
			`"trigger": "manual_batch", "run_id": "v3-x", "session": "2026-12-04", "now": "2026-12-05T01:00:00Z", "facts": {}}`)
		if status != 503 || !strings.Contains(body, `"error":"database_unavailable"`) || strings.Contains(body, "127.0.0.1") {
			t.Errorf("%q: %d %s", cfg.DatabaseURL, status, body)
		}
	}
}
