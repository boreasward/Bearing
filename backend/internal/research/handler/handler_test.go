package handler_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"gorm.io/gorm"

	portfolioclient "github.com/boreasward/Bearing/backend/internal/clients/portfolio"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/portfolio"
	"github.com/boreasward/Bearing/backend/internal/research"
)

func clock() time.Time { return contracttest.SeedNow }

func assistant() (config.Assistant, error) { return config.DefaultAssistant(), nil }

type fixture struct{ handler http.Handler }

// start wires research to a real portfolio service (portfolioURL overrides it).
func start(t *testing.T, conn *gorm.DB, portfolioURL string) *fixture {
	t.Helper()
	if portfolioURL == "" {
		return startAt(t, conn, clock)
	}
	return &fixture{handler: research.New(research.Deps{
		DB: conn, Now: clock, Assistant: assistant, Portfolio: portfolioclient.New(portfolioURL, nil),
	})}
}

func (f *fixture) get(target string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, target, nil)
	request.Header.Set("Authorization", "Basic abc")
	recorder := httptest.NewRecorder()
	f.handler.ServeHTTP(recorder, request)
	return recorder
}

func TestUnknownTickerIs404(t *testing.T) {
	f := start(t, contracttest.SeededDB(t), "")
	if recorder := f.get("/api/watchlist/ZZZZ"); recorder.Code != http.StatusNotFound {
		t.Fatalf("%d %s", recorder.Code, recorder.Body.String())
	}
}

func TestPortfolioDownIsA502(t *testing.T) {
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	f := start(t, contracttest.SeededDB(t), closed.URL)
	for _, target := range []string{"/api/watchlist", "/api/watchlist/MSFT", "/api/market"} {
		recorder := f.get(target)
		if recorder.Code != http.StatusBadGateway || recorder.Body.String() != "{\n  \"error\": \"upstream_unavailable\"\n}" {
			t.Fatalf("%s: %d %q", target, recorder.Code, recorder.Body.String())
		}
	}
}

func TestBacktestArgumentsAndFailures(t *testing.T) {
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	f := start(t, contracttest.SeededDB(t), closed.URL)
	for target, want := range map[string]string{
		"/api/backtest/reference?plan_id=1&kind=pullback_end": `400 invalid_argument`,
		"/api/backtest/reference?kind=pullback_end&ticker=!!": `400 invalid_ticker`,
		"/api/backtest/reference?kind=weakening":              `400 invalid_argument`,
		"/api/backtest/history?ticker=toolongticker":          `400 invalid_ticker`,
		"/api/backtest/reference?plan_id=1":                   `502 upstream_unavailable`,
	} {
		recorder := f.get(target)
		var body struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(recorder.Body.Bytes(), &body)
		if got := fmt.Sprintf("%d %s", recorder.Code, body.Error); got != want {
			t.Errorf("%s: %s, want %s", target, got, want)
		}
	}
}

// Python's GET /api/market reads no configuration: whatever state the file is in, the page is the same, although its
// watch rows come from the portfolio service.
func TestMarketDoesNotDependOnTheConfiguration(t *testing.T) {
	conn := contracttest.SeededDB(t)
	want := start(t, conn, "").get("/api/market")
	for name, failure := range map[string]error{
		"a syntax error":   &config.DecodeError{Message: "Expecting value: line 1 column 1 (char 0)"},
		"an unusable file": &config.Fault{Err: errors.New("permission denied")},
		"a refused value":  errors.New("v3.risk_pct must be a number"),
	} {
		owner := httptest.NewServer(portfolio.New(portfolio.Deps{DB: conn, Now: clock,
			Assistant: func() (config.Assistant, error) { return config.DefaultAssistant(), failure }}))
		got := start(t, conn, owner.URL).get("/api/market")
		owner.Close()
		if want.Code != http.StatusOK || got.Code != http.StatusOK || got.Body.String() != want.Body.String() {
			t.Errorf("%s: %d %.300s", name, got.Code, got.Body.String())
		}
	}
}
