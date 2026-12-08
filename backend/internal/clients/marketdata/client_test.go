package marketdata_test

// A fake marketdata: what is sent, and how its failures come back to the caller.

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/clients"
	"github.com/boreasward/Bearing/backend/internal/clients/marketdata"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
)

func fake(t *testing.T, status int, answer string, seen *string) marketdata.Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		*seen = r.Method + " " + r.URL.Path + " " + string(body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(server.Close)
	return marketdata.New(server.URL, nil)
}

var now = time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC)

func TestCollect(t *testing.T) {
	var seen string
	client := fake(t, 200, `{"rows": [{"id": "7", "family": "bars", "status": "ok"}], "write_status": {"written": 1, "error": null}}`, &seen)
	got, err := client.Collect(context.Background(), marketdata.CollectRequest{Families: []string{"bars"},
		Scope: "daily", Trigger: "manual_batch", RunID: "v3-x", Session: "2026-12-04", Now: now,
		Facts: &marketdata.TargetFacts{Pool: []string{"NVDA"}, SectorETFs: []string{"QQQ"}}})
	if err != nil || len(got.Rows) != 1 || got.Rows[0]["family"] != "bars" || got.WriteStatus["written"] != 1.0 {
		t.Errorf("%+v %v", got, err)
	}
	want := `POST /internal/collect {"families":["bars"],"scope":"daily","trigger":"manual_batch","run_id":"v3-x",` +
		`"session":"2026-12-04","now":"2026-12-05T01:00:00Z","facts":{"pool":["NVDA"],"holdings":null,` +
		`"paper_holdings":null,"active_chains":null,"sector_etfs":["QQQ"]}}`
	if seen != want {
		t.Errorf("sent %s", seen)
	}
}

// A price keeps its scale: the backtest table stores NUMERIC exactly as written.
func TestBarsAndSectors(t *testing.T) {
	var seen string
	client := fake(t, 200, `{"bars": [{"date": "2026-12-04", "open": "1.500000", "high": "2", "low": "1", "close": "2",`+
		`"adj_close": "1.900000", "volume": 10, "split_factor": "1"}], "skipped": ["2026-12-03"]}`, &seen)
	got, err := client.BacktestBars(context.Background(), marketdata.BarsRequest{Ticker: "NVDA", Start: "2014-07-01", End: "2026-12-04"})
	if err != nil || len(got.Bars) != 1 || indicators.Text(got.Bars[0].Open.D()) != "1.500000" || got.Skipped[0] != "2026-12-03" {
		t.Errorf("%+v %v", got, err)
	}
	if want := `POST /internal/backtest/bars {"ticker":"NVDA","start":"2014-07-01","end":"2026-12-04"}`; seen != want {
		t.Errorf("sent %s", seen)
	}
	client = fake(t, 200, `{"added": ["NVDA"], "groups": {"NVDA": "半导体"}, "failed": {"X": "no"}}`, &seen)
	sectors, err := client.BacktestSectors(context.Background(), marketdata.SectorsRequest{Tickers: []string{"NVDA", "X"}, Now: now})
	if err != nil || sectors.Groups["NVDA"] != "半导体" || sectors.Failed["X"] != "no" || sectors.Added[0] != "NVDA" {
		t.Errorf("%+v %v", sectors, err)
	}
}

func TestFailures(t *testing.T) {
	var seen string
	request := marketdata.BarsRequest{Ticker: "NVDA"}
	_, err := fake(t, 503, `{"error": "database_unavailable", "message": "数据库不可达"}`, &seen).
		BacktestBars(context.Background(), request)
	if !errors.Is(err, marketdata.ErrUnavailable) || errors.Is(err, marketdata.ErrUnreachable) || err.Error() != "数据库不可达" {
		t.Errorf("503: %v", err)
	}
	_, err = fake(t, 502, `{"error": "fetch_failed", "message": "no usable bars for NVDA"}`, &seen).
		BacktestBars(context.Background(), request)
	var failure *marketdata.Error
	if !errors.As(err, &failure) || failure.Status != 502 || failure.Kind != "fetch_failed" ||
		errors.Is(err, marketdata.ErrUnavailable) || err.Error() != "no usable bars for NVDA" {
		t.Errorf("502: %v", err)
	}
	_, err = fake(t, 500, `<html>`, &seen).BacktestBars(context.Background(), request)
	if !errors.As(err, &failure) || failure.Status != 500 {
		t.Errorf("500: %v", err)
	}
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	_, err = marketdata.New(server.URL, nil).Collect(context.Background(), marketdata.CollectRequest{})
	if !errors.Is(err, marketdata.ErrUnreachable) {
		t.Errorf("closed: %v", err)
	}
}

// A refusal keeps the status and body marketdata sent, for a caller that hands them on.
func TestErrorKeepsTheAnswer(t *testing.T) {
	const body = `{"kind":"invalid_argument","message":"unknown family"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()
	_, err := marketdata.New(server.URL, nil).Collect(context.Background(), marketdata.CollectRequest{})
	var answered *clients.StatusError
	if !errors.As(err, &answered) || !answered.Refused() || string(answered.Body) != body ||
		answered.ContentType != "application/json" || err.Error() != "unknown family" {
		t.Fatalf("err = %v, answer %+v", err, answered)
	}
}
