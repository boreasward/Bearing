package marketdata

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
)

func TestHealthz(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := New(config.Config{})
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
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, httptest.NewRequest(c.method, c.path, http.NoBody))
		if recorder.Code != c.status || recorder.Body.String() != c.body {
			t.Errorf("%s %s: %d %q", c.method, c.path, recorder.Code, recorder.Body.String())
		}
	}
}
