package collect_test

// CollectDaily / CollectExtra: offline with the database steps replaced, then once against a disposable schema.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/marketdata/collect"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

type recorder struct {
	mu      sync.Mutex
	targets map[string][]string
	order   []string
}

// fakes registers one succeeding source per family and notes what it was asked.
func fakes(seen *recorder, broken map[string]bool) []collect.Adapter {
	var out []collect.Adapter
	for _, a := range collect.Registry(collect.Datasources{}) {
		id := a.ID
		a.Store = storeOne
		a.Sources = []collect.Source{{ID: "fake", Policy: httpx.Once(),
			Fetch: func(_ context.Context, r collect.Request) (collect.Output, error) {
				seen.mu.Lock()
				defer seen.mu.Unlock()
				if !slices.Contains(seen.order, id) {
					seen.order = append(seen.order, id)
				}
				seen.targets[id] = append(seen.targets[id], r.Target)
				if broken[id] {
					return collect.Output{}, httpx.NewError("down", httpx.Network)
				}
				if id == "universe" {
					return collect.Output{Rows: collect.UniverseRange{Name: "nasdaq100", AsOf: session,
						Tickers: []string{"ZM", "AAPL"}}}, nil
				}
				return collect.Output{Rows: []string{}}, nil
			}}}
		out = append(out, a)
	}
	return out
}

func collector(seen *recorder, broken map[string]bool, written *[]model.FetchRun) collect.Collector {
	d := deps()
	d.FREDAPIKey = "k"
	d.Ready = func(context.Context) error { return nil }
	d.Lock = func(context.Context, []string) (func(), error) { return func() {}, nil }
	d.LoadUniverse = func() (collect.UniverseRange, error) {
		return collect.UniverseRange{Tickers: []string{"FILE"}}, nil
	}
	d.WriteRuns = func(_ context.Context, rows []model.FetchRun) ([]model.FetchRun, error) {
		*written = append(*written, rows...)
		return rows, nil
	}
	return collect.Collector{Adapters: fakes(seen, broken), Deps: d,
		Settings: collect.Settings{CollectWorkers: 4, SecWorkers: 2}}
}

func daily() collect.Run {
	return collect.Run{Session: session, Now: now, RunID: "v3-test", Trigger: "scheduled"}
}

func facts() collect.TargetFacts {
	return collect.TargetFacts{Pool: []string{"MSFT"}, SectorETFs: []string{"SMH"}}
}

func TestCollectDailyOrderTargetsAndRows(t *testing.T) {
	seen := &recorder{targets: map[string][]string{}}
	var written []model.FetchRun
	c := collector(seen, nil, &written)
	var locked []string
	c.Deps.Lock = func(_ context.Context, ids []string) (func(), error) {
		locked = ids
		return func() { locked = nil }, nil
	}
	rows, status, err := c.CollectDaily(context.Background(), daily(), facts())
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(seen.order, " "); got != "universe bars earnings sector fred news sec_filings fundamentals" {
		t.Errorf("order: %s", got)
	}
	// the universe's members are the wide families' targets
	for family, want := range map[string]string{"bars": "AAPL MSFT SMH SPY ZM", "earnings": "AAPL MSFT ZM",
		"sector": "AAPL MSFT ZM", "news": "MSFT"} {
		got := slices.Clone(seen.targets[family])
		slices.Sort(got)
		if strings.Join(got, " ") != want {
			t.Errorf("%s targets: %v", family, got)
		}
	}
	if len(rows) != 8 || len(written) != 8 || status.Written != 8 || status.Error != nil || locked != nil {
		t.Fatalf("rows %d written %d status %+v locked %v", len(rows), len(written), status, locked)
	}
	for _, row := range rows {
		if row.Job != "v3" || row.Scope != "daily" || *row.RunID != "v3-test" || row.Trigger != "scheduled" ||
			row.Status != "success" || !row.Session.Equal(session) {
			t.Errorf("row: %+v", row)
		}
	}
}

func TestCollectWorkersAndWholeCallTarget(t *testing.T) {
	settings := collect.Settings{CollectWorkers: 4, SecWorkers: 2}
	var got []string
	for _, family := range collect.DailyFamilies {
		got = append(got, fmt.Sprintf("%s=%d%s", family, settings.Workers(family), collect.WholeCallTarget(family)))
	}
	want := "universe=1 bars=4 earnings=4 sector=2 fred=1 news=4 sec_filings=2sec:company_tickers fundamentals=2"
	if strings.Join(got, " ") != want {
		t.Errorf("got %v", got)
	}
}

func TestCollectDailyFallsBackToTheRangeFile(t *testing.T) {
	seen := &recorder{targets: map[string][]string{}}
	var written []model.FetchRun
	c := collector(seen, map[string]bool{"universe": true}, &written)
	rows, _, err := c.CollectDaily(context.Background(), daily(), facts())
	if err != nil {
		t.Fatal(err)
	}
	if rows[0].Status != "failed" || rows[1].Status != "success" {
		t.Errorf("statuses: %s %s", rows[0].Status, rows[1].Status)
	}
	if !slices.Contains(seen.targets["bars"], "FILE") {
		t.Errorf("bars targets: %v", seen.targets["bars"])
	}
}

func TestCollectFamilyFailuresStayInTheirRow(t *testing.T) {
	seen := &recorder{targets: map[string][]string{}}
	var written []model.FetchRun
	c := collector(seen, nil, &written)
	// a family with no registered adapter cannot happen; a broken store of one family is its own failure
	for i := range c.Adapters {
		if c.Adapters[i].ID == "news" {
			c.Adapters[i].Store = func(*gorm.DB, string, string, any, time.Time) (collect.Receipt, error) {
				return collect.Receipt{}, errors.New("news store broke")
			}
		}
	}
	c.Deps.WriteRuns = func(context.Context, []model.FetchRun) ([]model.FetchRun, error) {
		return nil, errors.New("relation data_fetch_runs does not exist")
	}
	rows, status, err := c.CollectDaily(context.Background(), daily(), facts())
	if err != nil {
		t.Fatal(err)
	}
	if rows[5].Family != "news" || rows[5].Status != "failed" || rows[1].Status != "success" {
		t.Errorf("rows: %s %s %s", rows[5].Family, rows[5].Status, rows[1].Status)
	}
	if status.Written != 0 || status.Error == nil || *status.Error != "relation data_fetch_runs does not exist" {
		t.Errorf("status: %+v", status)
	}
}

func TestCollectNotReady(t *testing.T) {
	var written []model.FetchRun
	c := collector(&recorder{targets: map[string][]string{}}, nil, &written)
	c.Deps.Ready = func(context.Context) error { return &collect.UnavailableError{Reason: "not ready"} }
	var unavailable *collect.UnavailableError
	if _, _, err := c.CollectDaily(context.Background(), daily(), facts()); !errors.As(err, &unavailable) {
		t.Errorf("err = %v", err)
	}
	if len(written) != 0 {
		t.Error("nothing is written")
	}
}

func TestCollectExtraUsesExplicitTargets(t *testing.T) {
	seen := &recorder{targets: map[string][]string{}}
	var written []model.FetchRun
	c := collector(seen, nil, &written)
	rows, status, err := c.CollectExtra(context.Background(), daily(), []string{"AAPL", "MSFT"}, collect.ExtraFamilies)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(seen.order, " "); got != "news sec_filings fundamentals" {
		t.Errorf("order: %s", got)
	}
	if len(rows) != 3 || status.Written != 3 || rows[0].Scope != "screen_new_members" {
		t.Errorf("rows: %d %+v", len(rows), status)
	}
	rows, status, err = c.CollectExtra(context.Background(), daily(), nil, collect.ExtraFamilies)
	if err != nil || len(rows) != 0 || status.Written != 0 || len(written) != 3 {
		t.Errorf("empty input runs nothing: %d %+v %v", len(rows), status, err)
	}
}

func disposable(t *testing.T) *gorm.DB {
	t.Helper()
	conn, _ := dbtest.Schema(t)
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(conn, cfg.MigrationsDir, true); err != nil {
		t.Fatal(err)
	}
	return conn
}

func TestCollectDailyWritesFetchRuns(t *testing.T) {
	conn := disposable(t)
	seen := &recorder{targets: map[string][]string{}}
	c := collect.Collector{Adapters: fakes(seen, map[string]bool{"news": true}), Deps: collect.NewDeps(conn),
		Settings: collect.Settings{CollectWorkers: 4, SecWorkers: 2}}
	c.Deps.Sleep = func(time.Duration) {}
	c.Deps.FREDAPIKey = "k"
	rows, status, err := c.CollectDaily(context.Background(), daily(), facts())
	if err != nil {
		t.Fatal(err)
	}
	if status.Written != 8 || status.Error != nil {
		t.Fatalf("status: %+v", status)
	}
	var stored []string
	err = conn.Raw("SELECT id || ' ' || family || ' ' || status || ' ' || scope || ' ' || (detail->>'policy') " +
		"FROM data_fetch_runs ORDER BY id").Scan(&stored).Error
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, row := range rows {
		want = append(want, fmt.Sprintf("%d %s %s daily fetch-1", row.ID, row.Family, row.Status))
	}
	if !slices.Equal(stored, want) || rows[5].Status != "failed" {
		t.Errorf("stored %v\nwant %v", stored, want)
	}
}

// The lock is the one Python takes: hashtext('data_family:<id>'), held by the session.
func TestFamilyLocksExcludeAnotherSession(t *testing.T) {
	conn := disposable(t)
	d := collect.NewDeps(conn)
	pool, err := conn.DB()
	if err != nil {
		t.Fatal(err)
	}
	other, err := pool.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close() //nolint:errcheck // test cleanup
	try := func() bool {
		var got bool
		err := other.QueryRowContext(context.Background(),
			"SELECT pg_try_advisory_lock(hashtext('data_family:bars'))").Scan(&got)
		if err != nil {
			t.Fatal(err)
		}
		if got {
			if _, err := other.ExecContext(context.Background(),
				"SELECT pg_advisory_unlock(hashtext('data_family:bars'))"); err != nil {
				t.Fatal(err)
			}
		}
		return got
	}
	release, err := d.Lock(context.Background(), []string{"news", "bars"})
	if err != nil {
		t.Fatal(err)
	}
	if try() {
		t.Error("the family is locked")
	}
	waiting, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := d.Lock(waiting, []string{"bars"}); err == nil {
		t.Error("a second holder must wait")
	}
	release()
	// the cancelled waiter's backend may be handed the lock for a moment before the server drops it
	free := false
	for i := 0; i < 100 && !free; i++ {
		if free = try(); !free {
			time.Sleep(20 * time.Millisecond)
		}
	}
	if !free {
		t.Error("released")
	}
}

func TestReadyNamesTheMissingTables(t *testing.T) {
	conn, _ := dbtest.Schema(t)
	err := collect.NewDeps(conn).Ready(context.Background())
	var unavailable *collect.UnavailableError
	if !errors.As(err, &unavailable) || !strings.Contains(err.Error(), "price_bars") {
		t.Errorf("err = %v", err)
	}
}

// A pass that does not run the universe family has no wide members, as facts/collect.py: the range file stands in only
// after that family ran and could not be had.
func TestCollectDailyWithoutUniverseKeepsTargets(t *testing.T) {
	seen := &recorder{targets: map[string][]string{}}
	var written []model.FetchRun
	c := collector(seen, nil, &written)
	if _, _, err := c.CollectFamilies(context.Background(), daily(), []string{"bars", "earnings"}, facts()); err != nil {
		t.Fatal(err)
	}
	for family, want := range map[string]string{"bars": "MSFT SMH SPY", "earnings": "MSFT"} {
		got := slices.Clone(seen.targets[family])
		slices.Sort(got)
		if strings.Join(got, " ") != want {
			t.Errorf("%s targets: %v", family, got)
		}
	}
}

// The same probe as core.schema.missing_tables: the column the filings of the workbench are read by counts as a table.
func TestReadyRequiresFilingsAcceptedAt(t *testing.T) {
	conn := contracttest.EmptyDB(t)
	deps := collect.NewDeps(conn)
	if err := deps.Ready(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := conn.Exec("ALTER TABLE filings DROP COLUMN accepted_at CASCADE").Error; err != nil {
		t.Fatal(err)
	}
	err := deps.Ready(context.Background())
	var unavailable *collect.UnavailableError
	if !errors.As(err, &unavailable) || !strings.HasSuffix(unavailable.Reason, "：filings.accepted_at") {
		t.Errorf("err = %v", err)
	}
}
