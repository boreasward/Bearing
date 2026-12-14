package marketdata

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/security"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/yahoo"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/marketdata/repository"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

// The Python job is a new process each time: the configuration and the credentials of one collection are those on disk
// when it starts. A relative filings directory is relative to the working directory, as Python's Path is.
func TestCollectReloadsConfigEachRun(t *testing.T) {
	assistant, credentials := config.DefaultAssistant(), config.Credentials{FREDAPIKey: "first"}
	assistant.FilingsDir, assistant.SECMonitorStateDir = "relative/filings", "/var/lib/state"
	service, closeSources, err := NewService(config.Config{}, func() (config.Assistant, config.Credentials, error) {
		return assistant, credentials, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer closeSources()
	read := func() (int, string, string) {
		settings, err := service.ReadSettings()
		if err != nil {
			t.Fatal(err)
		}
		sources, err := service.Datasources()
		if err != nil {
			t.Fatal(err)
		}
		return settings.CollectWorkers, sources.FRED.APIKey, sources.Texts.Dir
	}
	if workers, key, dir := read(); workers != 6 || key != "first" || dir != "relative/filings" {
		t.Errorf("first run: %d %q %q", workers, key, dir)
	}
	assistant.V3.CollectWorkers, credentials.FREDAPIKey, assistant.FilingsDir = 2, "second", "/srv/filings"
	if workers, key, dir := read(); workers != 2 || key != "second" || dir != "/srv/filings" {
		t.Errorf("second run: %d %q %q", workers, key, dir)
	}
}

type reloadTransport func(*http.Request) (int, string)

func (f reloadTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	status, body := f(r)
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func TestLegacyNoKeyAndReload(t *testing.T) {
	url, _ := dbtest.SchemaURL(t)
	conn, err := db.Open(url)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := conn.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	if _, err := db.Migrate(conn, "../../migrations", true); err != nil {
		t.Fatal(err)
	}
	day := time.Date(2024, 6, 10, 0, 0, 0, 0, time.UTC)
	clock := func() time.Time { return day.Add(22 * time.Hour) }
	if err := conn.Transaction(func(tx *gorm.DB) error {
		_, err := repository.StoreFoundation(tx, model.Batch{Profile: model.Profile{
			ID: security.ID{Market: "US", AssetType: "stock", Code: "NVDA"}, Exchange: "NASDAQ",
			Currency: "USD", Source: "sec", FetchedAt: day,
		}})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	var keys []string
	var charts int
	yahooOptions := yahoo.Options{Foundation: feed.Options{Now: clock, Limiter: feed.NewLimiter(0),
		Client: &http.Client{Transport: reloadTransport(func(*http.Request) (int, string) {
			charts++
			return 200, `{"chart":{"result":null,"error":{"code":"Not Found"}}}`
		})},
	}}
	tiingoOptions := feed.Options{Now: clock, Limiter: feed.NewLimiter(0), Quota: feed.NewQuota(feed.QuotaLimits{}),
		Client: &http.Client{Transport: reloadTransport(func(r *http.Request) (int, string) {
			keys = append(keys, r.Header.Get("Authorization"))
			if strings.HasSuffix(r.URL.Path, "/prices") {
				return 200, `[{"date":"2024-06-10","open":119,"high":122,"low":118,"close":120,"adjClose":119.5,"volume":100,"splitFactor":1,"divCash":0}]`
			}
			if r.Header.Get("Authorization") == "Token rejected-fixture-key" {
				return 401, `{"error":"rejected-fixture-key"}`
			}
			return 200, `{"ticker":"NVDA","exchangeCode":"NASDAQ","startDate":"2024-06-10"}`
		})},
	}
	assistant, credentials := config.DefaultAssistant(), config.Credentials{}
	service, closeSources, err := newService(config.Config{DatabaseURL: url}, func() (config.Assistant, config.Credentials, error) {
		return assistant, credentials, nil
	}, yahooOptions, tiingoOptions)
	if err != nil {
		t.Fatal(err)
	}
	defer closeSources()
	for _, key := range []string{"", "first-fixture-key", "rejected-fixture-key", ""} {
		credentials.TiingoAPIKey = key
		rows, err := service.BacktestBars(context.Background(), "NVDA", day, day)
		switch key {
		case "first-fixture-key":
			if err != nil || len(rows.Rows) != 1 || rows.Rows[0].Close.String() != "120" {
				t.Fatalf("valid reloaded key: %+v, %v", rows, err)
			}
		case "rejected-fixture-key":
			kind, status := httpx.Classify(err)
			if err == nil || kind != httpx.HTTP4xx || status != 401 || strings.Contains(err.Error(), key) {
				t.Fatalf("rejected reloaded key: %+v, kind %s status %d, %v", rows, kind, status, err)
			}
		default:
			if kind, _ := httpx.Classify(err); kind != httpx.Empty {
				t.Fatalf("missing key should preserve Yahoo empty: %v", err)
			}
		}
	}
	if charts != 4 || !slices.Equal(keys, []string{"Token first-fixture-key", "Token first-fixture-key", "Token rejected-fixture-key"}) {
		t.Fatalf("Yahoo charts %d, Tiingo requests %d", charts, len(keys))
	}
}
