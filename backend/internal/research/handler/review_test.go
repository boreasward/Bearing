package handler_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
)

// What portfolio refuses reaches the page as portfolio said it; only no answer and a failing service are a 502.
func TestInternal4xxPassesThrough(t *testing.T) {
	status, body := http.StatusNotFound, `{"error":"unknown_plan"}`
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer other.Close()
	f := start(t, contracttest.SeededDB(t), other.URL)
	targets := []string{"/api/watchlist", "/api/watchlist/MSFT", "/api/market", "/api/backtest/reference?plan_id=1"}
	for _, target := range targets {
		if got := f.get(target); got.Code != http.StatusNotFound || got.Body.String() != body {
			t.Errorf("%s: got %d %s", target, got.Code, got.Body.String())
		}
	}
	status, body = http.StatusInternalServerError, "Internal Server Error"
	for _, target := range targets {
		if got := f.get(target); got.Code != http.StatusBadGateway {
			t.Errorf("%s on a failing service: %d %s", target, got.Code, got.Body.String())
		}
	}
}

// The watchlist and the backtest pages normalise the ticker as Python's str.strip().upper() does.
func TestPageTickersAreNormalisedLikePython(t *testing.T) {
	f := start(t, contracttest.SeededDB(t), "")
	for sent, plain := range map[string]string{
		"/api/watchlist/%1Fmsft%1C":                              "/api/watchlist/MSFT",
		"/api/backtest/history?ticker=%1Ft0%1D":                  "/api/backtest/history?ticker=T0",
		"/api/backtest/reference?kind=pullback_end&ticker=%1Ct0": "/api/backtest/reference?kind=pullback_end&ticker=T0",
	} {
		got, want := f.get(sent), f.get(plain)
		if want.Code != http.StatusOK || got.Code != want.Code || got.Body.String() != want.Body.String() {
			t.Errorf("%s: %d %.200s, want %d", sent, got.Code, got.Body.String(), want.Code)
		}
	}
}

// A stored plan whose signal_kinds hold more than names: only the names count, as in Python's plan_reference.
func TestPlanReferenceLeavesOutWhatIsNotAName(t *testing.T) {
	kinds := `["pullback_end"]`
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":1,"session":"2026-11-04","ticker":"MSFT","status":"pending","signal_kinds":` + kinds + `}`))
	}))
	defer other.Close()
	f := start(t, contracttest.SeededDB(t), other.URL)
	want := f.get("/api/backtest/reference?plan_id=1")
	kinds = `[7, "pullback_end", null, {"a": 1}]`
	got := f.get("/api/backtest/reference?plan_id=1")
	if want.Code != http.StatusOK || got.Code != http.StatusOK || got.Body.String() != want.Body.String() {
		t.Errorf("%d %s, want %d %s", got.Code, got.Body.String(), want.Code, want.Body.String())
	}
}
