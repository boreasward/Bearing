package handler_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	researchclient "github.com/boreasward/Bearing/backend/internal/clients/research"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/portfolio"
)

// record_trade looks for the request it has already served before it looks for the plan, so a plan number no bigint can
// hold is a replay or "does not exist", not a refusal of the arguments.
func TestTradePlanIDOverflow(t *testing.T) {
	a := newApp(t, contracttest.SeededDB(t))
	trade := func(request string, confirmed bool, extra string) string {
		return fmt.Sprintf(`{"ticker":"MSFT","side":"buy","quantity":1,"price":10,"request_id":%q,"confirmed":%v,`+
			`"executed_at":"2026-11-04T15:00:00+00:00"%s}`, request, confirmed, extra)
	}
	const huge = `,"plan_id":9223372036854775808`
	first := a.ok("/api/trades", trade("overflow-1", true, ""))
	replayed := a.ok("/api/trades", trade("overflow-1", true, huge))
	if fmt.Sprint(replayed["trade"]) != fmt.Sprint(first["trade"]) {
		t.Errorf("replay: %v, want %v", replayed["trade"], first["trade"])
	}
	before := a.dump()
	a.refused("/api/trades", trade("overflow-2", true, huge), http.StatusBadRequest,
		"invalid_argument", "plan_id 9223372036854775808 不存在")
	if preview := a.ok("/api/trades", trade("overflow-3", false, huge)); preview["write"] != false {
		t.Errorf("preview: %v", preview)
	}
	a.unchanged(before)
}

// The ticker is value.strip().upper(): the information separators are blanks and ß becomes SS.
func TestTradeTickerIsNormalisedLikePython(t *testing.T) {
	a := newApp(t, contracttest.SeededDB(t))
	for sent, want := range map[string]string{`\u001f msft\u001c`: "MSFT", `stra\u00dfe`: "STRASSE"} {
		got := a.ok("/api/trades", `{"ticker":"`+sent+`","side":"buy","quantity":1,"price":10,"request_id":"n","confirmed":false,`+
			`"executed_at":"2026-11-04T15:00:00+00:00"}`)
		if preview, _ := got["preview"].(string); !strings.HasPrefix(preview, "将记录成交："+want+" ") {
			t.Errorf("%s: %q", sent, preview)
		}
	}
}

// What research refuses reaches the page as research said it; only no answer and a failing service are a 502.
func TestInternal4xxPassesThrough(t *testing.T) {
	status, body := http.StatusNotFound, `{"error":"unknown_plan"}`
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer other.Close()
	engine := portfolio.New(portfolio.Deps{
		DB: contracttest.SeededDB(t), Now: func() time.Time { return contracttest.SeedNow },
		Assistant: func() (config.Assistant, error) { return config.DefaultAssistant(), nil },
		Research:  researchclient.New(other.URL, nil),
	})
	today := func() (int, string) {
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/today", nil))
		return recorder.Code, recorder.Body.String()
	}
	for _, c := range []struct {
		status int
		body   string
	}{{404, `{"error":"unknown_plan"}`}, {400, `{"error":"invalid_argument","detail":"session"}`}} {
		status, body = c.status, c.body
		if code, got := today(); code != c.status || got != c.body {
			t.Errorf("%d: got %d %s", c.status, code, got)
		}
	}
	const unavailable = "{\n  \"error\": \"upstream_unavailable\"\n}"
	status, body = 500, "Internal Server Error"
	if code, got := today(); code != http.StatusBadGateway || got != unavailable {
		t.Errorf("500: got %d %s", code, got)
	}
	other.Close()
	if code, got := today(); code != http.StatusBadGateway || got != unavailable {
		t.Errorf("unreachable: got %d %s", code, got)
	}
}
