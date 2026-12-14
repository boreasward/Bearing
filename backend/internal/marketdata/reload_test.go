package marketdata

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/security"
	"github.com/boreasward/Bearing/backend/internal/marketdata/collect"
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

func TestLegacyIgnoresOtherMarketConfig(t *testing.T) {
	root, err := config.RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, "backend", "migrations"), 0o755); err != nil {
		t.Fatal(err)
	}
	calendars := filepath.Join(tmp, "config", "calendars")
	if err := os.MkdirAll(calendars, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "config", "calendars", "us.json"))
	if err != nil {
		t.Fatal(err)
	}
	us := filepath.Join(calendars, "us.json")
	if err := os.WriteFile(us, data, 0o600); err != nil {
		t.Fatal(err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(cwd); err != nil {
			t.Error(err)
		}
	})
	const chart = `{"chart":{"result":[{"meta":{"symbol":"NVDA","instrumentType":"EQUITY","exchangeName":"NMS","exchangeTimezoneName":"America/New_York","currency":"USD","regularMarketTime":1718028000},"timestamp":[1718028000],"indicators":{"quote":[{"open":[119],"high":[122],"low":[118],"close":[120],"volume":[100]}]}}]}}`
	day := time.Date(2024, 6, 10, 0, 0, 0, 0, time.UTC)
	clock := func() time.Time { return day.Add(22 * time.Hour) }
	transport := reloadTransport(func(*http.Request) (int, string) { return 200, chart })
	s, closeSources, err := newService(config.Config{}, func() (config.Assistant, config.Credentials, error) {
		return config.DefaultAssistant(), config.Credentials{}, nil
	}, yahoo.Options{Foundation: feed.Options{Now: clock, Limiter: feed.NewLimiter(0), Client: &http.Client{Transport: transport}}}, feed.Options{Now: clock})
	if err != nil {
		t.Fatal(err)
	}
	defer closeSources()
	for i := 0; i < 2; i++ {
		if ds, err := s.Datasources(); err != nil || ds.Bars == nil || ds.News == nil || ds.LegacyBars == nil {
			t.Errorf("legacy source wiring with incomplete calendar configuration: %v", err)
		}
		rows, err := s.BacktestBars(context.Background(), "NVDA", day, day)
		if err != nil || len(rows.Rows) != 1 || rows.Rows[0].Close.String() != "120" {
			t.Errorf("legacy backtest with incomplete calendar configuration: %v, %v", rows.Rows, err)
		}
		if i == 0 {
			if err := os.WriteFile(us, []byte(`{`), 0o600); err != nil {
				t.Fatal(err)
			}
		}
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
	t.Setenv("TIINGO_API_KEY", "")
	if err := os.Unsetenv("TIINGO_API_KEY"); err != nil {
		t.Fatal(err)
	}
	env := filepath.Join(t.TempDir(), ".env")
	assistant := config.DefaultAssistant()
	service, closeSources, err := newService(config.Config{DatabaseURL: url}, func() (config.Assistant, config.Credentials, error) {
		credentials, err := config.LoadCredentials(env)
		return assistant, credentials, err
	}, yahooOptions, tiingoOptions)
	if err != nil {
		t.Fatal(err)
	}
	defer closeSources()
	for _, key := range []string{"", "first-fixture-key", "rejected-fixture-key", ""} {
		if err := os.WriteFile(env, []byte("TIINGO_API_KEY="+key+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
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
			results, statusWrite, collectErr := service.Collect(context.Background(), collect.Run{
				RunID: "task5-fixture-auth", Trigger: "manual_family", Session: day, Now: clock(),
			}, "screen_new_members", []string{"bars"}, collect.TargetFacts{}, []string{"NVDA"})
			if collectErr != nil || statusWrite.Written != 1 || len(results) != 1 || results[0].Status != "failed" {
				t.Fatalf("invalid key collection should record one failed bars result: %+v %+v %v", results, statusWrite, collectErr)
			}
			var secretFree bool
			if err := conn.Raw(`SELECT position(? in detail::text || failures::text) = 0
				AND detail->'targets'->0->>'http_status' = '401' AND detail->'targets'->0->>'attempts' = '2'
				FROM data_fetch_runs WHERE run_id = 'task5-fixture-auth'`, key).Row().Scan(&secretFree); err != nil || !secretFree {
				t.Fatalf("failed ledger is not redacted or does not have physical attempts and status: %v", err)
			}
		default:
			if kind, _ := httpx.Classify(err); kind != httpx.Empty {
				t.Fatalf("missing key should preserve Yahoo empty: %v", err)
			}
		}
	}
	if charts != 5 || !slices.Equal(keys, []string{"Token first-fixture-key", "Token first-fixture-key", "Token rejected-fixture-key", "Token rejected-fixture-key"}) {
		t.Fatalf("Yahoo charts %d, Tiingo requests %d", charts, len(keys))
	}
}
