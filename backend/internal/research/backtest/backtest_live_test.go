//go:build live

package backtest_test

// A small real fetch and run: it needs a marketdata process and a throwaway database that both use (see
// backend/README.md). Skipped without the two variables.

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/clients/marketdata"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/research/backtest"
)

func TestLiveSmallFetchAndRun(t *testing.T) {
	service, database := os.Getenv("IA_LIVE_MARKETDATA_URL"), os.Getenv("IA_LIVE_DATABASE_URL")
	if service == "" || database == "" {
		t.Skip("IA_LIVE_MARKETDATA_URL and IA_LIVE_DATABASE_URL not set")
	}
	parsed, err := url.Parse(database)
	if err != nil || parsed.Hostname() != "127.0.0.1" || parsed.Port() != "55433" {
		t.Fatal("IA_LIVE_DATABASE_URL must be a throwaway database on 127.0.0.1:55433")
	}
	conn, err := db.Open(database)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadAssistant(filepath.Join(t.TempDir(), "absent.json"))
	if err != nil {
		t.Fatal(err)
	}
	pool := filepath.Join(t.TempDir(), "backtest.json")
	if err := os.WriteFile(pool, []byte(`{"as_of": "2026-11-20", "tickers": ["AAPL", "MSFT", "NVDA"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	b := backtest.Backtest{DB: conn, Marketdata: marketdata.New(service, nil), Config: cfg, PoolPath: pool,
		Market:   func() ([]string, error) { return []string{"AAPL", "MSFT", "NVDA"}, nil },
		Progress: func(line string) { t.Log(line) }}
	now := time.Now().UTC()
	targets := []string{"SPY", "AAPL", "MSFT", "NVDA"}
	bars, err := b.FetchBars(context.Background(), targets, now, false)
	if err != nil || len(bars.Fetched) != len(targets) {
		t.Fatalf("%+v %v", bars, err)
	}
	// without SEC_USER_AGENT every stock stays unclassified; either way the call goes through
	sectors, err := b.FillSectors(context.Background(), targets[1:], now)
	if err != nil || len(sectors.Added)+len(sectors.Failed) != 3 {
		t.Fatalf("%+v %v", sectors, err)
	}
	result, err := b.Run(context.Background(), now)
	if err != nil || result.Status != "done" || result.Counts.Signals == 0 || result.Counts.Controls == 0 {
		t.Fatalf("%+v %v", result, err)
	}
	t.Logf("%+v", result)
}
