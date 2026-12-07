package handler_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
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

type fixture struct {
	handler   http.Handler
	forwarded []string
}

// start wires research to a real portfolio service (portfolioURL overrides it) and a fake Python upstream.
func start(t *testing.T, conn *gorm.DB, portfolioURL string) *fixture {
	t.Helper()
	f := &fixture{}
	if portfolioURL == "" {
		other := httptest.NewServer(portfolio.New(portfolio.Deps{DB: conn, Now: clock, Assistant: assistant}))
		t.Cleanup(other.Close)
		portfolioURL = other.URL
	}
	python := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.forwarded = append(f.forwarded, r.Method+" "+r.URL.RequestURI()+" "+r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"from":"python"}`)
	}))
	t.Cleanup(python.Close)
	upstream, err := url.Parse(python.URL)
	if err != nil {
		t.Fatal(err)
	}
	f.handler = research.New(research.Deps{
		DB: conn, Now: clock, Assistant: assistant, Portfolio: portfolioclient.New(portfolioURL, nil), PythonUpstream: upstream,
	})
	return f
}

func (f *fixture) get(target string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, target, nil)
	request.Header.Set("Authorization", "Basic abc")
	recorder := httptest.NewRecorder()
	f.handler.ServeHTTP(recorder, request)
	return recorder
}

// A watched stock without a stored check-up for the session sends the whole request to Python, as it came.
func TestWatchlistWithoutAStoredCheckupGoesToPython(t *testing.T) {
	conn := contracttest.SeededDB(t)
	if err := conn.Exec(`INSERT INTO watchlist_items (ticker, status, thesis, tags) VALUES ('NEW', 'active', 't', '{}')`).Error; err != nil {
		t.Fatal(err)
	}
	f := start(t, conn, "")
	for _, target := range []string{"/api/watchlist", "/api/watchlist/new?x=1"} {
		recorder := f.get(target)
		if recorder.Code != http.StatusOK || recorder.Body.String() != `{"from":"python"}` {
			t.Fatalf("%s: %d %s", target, recorder.Code, recorder.Body.String())
		}
	}
	want := []string{"GET /api/watchlist Basic abc", "GET /api/watchlist/new?x=1 Basic abc"}
	if len(f.forwarded) != 2 || f.forwarded[0] != want[0] || f.forwarded[1] != want[1] {
		t.Fatalf("forwarded %q", f.forwarded)
	}
	// a stock that has its check-up is answered here even while another lacks one
	recorder := f.get("/api/watchlist/msft")
	if recorder.Code != http.StatusOK || len(f.forwarded) != 2 {
		t.Fatalf("MSFT: %d, forwarded %q", recorder.Code, f.forwarded)
	}
}

func TestUnknownTickerIs404WithoutForwarding(t *testing.T) {
	f := start(t, contracttest.SeededDB(t), "")
	recorder := f.get("/api/watchlist/ZZZZ")
	if recorder.Code != http.StatusNotFound || len(f.forwarded) != 0 {
		t.Fatalf("%d %s %q", recorder.Code, recorder.Body.String(), f.forwarded)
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
