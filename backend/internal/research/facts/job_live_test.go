//go:build live

package facts_test

// One run with real collection: it needs a marketdata process and a throwaway database that both use. See
// backend/README.md. Skipped without the two variables.
//
//	IA_LIVE_MARKETDATA_URL   http://127.0.0.1:8891
//	IA_LIVE_DATABASE_URL     the migrated database marketdata writes to (port 55433)

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/clients/marketdata"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
)

func TestJobLiveCollectsAndWritesTheDraft(t *testing.T) {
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
	for _, ticker := range []string{"AAPL", "MSFT", "NVDA"} {
		if err := conn.Exec("INSERT INTO watchlist_items (ticker, status, tags) VALUES (?, 'active', '{}') "+
			"ON CONFLICT (ticker) DO NOTHING", ticker).Error; err != nil {
			t.Fatal(err)
		}
	}
	cfg := defaultConfig(t)
	job := newJob(t, conn, cfg, marketdata.New(service, nil))
	job.Clock = func() time.Time { return time.Now().UTC() }
	result, err := job.Run(context.Background(), time.Now().UTC(), "manual_batch", true)
	if err != nil {
		t.Fatal(err)
	}
	draft := readDraft(t, result)
	t.Log(draft)
	if result.Status != "ok" || result.Checkups != 3 {
		t.Fatalf("%s: %d check-ups, error %v", result.Status, result.Checkups, result.Error)
	}
	if !strings.Contains(draft, "日线：") || strings.Contains(draft, "marketdata 不可达") {
		t.Error("the draft does not report the collection")
	}
	var stored int64
	err = conn.Raw("SELECT count(*) FROM data_fetch_runs WHERE run_id = ?", result.RunID).Scan(&stored).Error
	if err != nil || stored < 8 {
		t.Errorf("%d fetch runs, %v", stored, err)
	}
}
