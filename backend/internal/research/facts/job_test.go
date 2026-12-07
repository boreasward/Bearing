package facts_test

// The facts job against the Python one (contracts/scenarios/job.*): the same rows in, the same result, run row, draft,
// check-ups, signals, plans and events out. The collection goes through a stand-in for marketdata.

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/clients/marketdata"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
	"github.com/boreasward/Bearing/backend/internal/platform/universe"
	"github.com/boreasward/Bearing/backend/internal/research/facts"
)

type jobCall struct {
	Now           time.Time           `json:"now"`
	Trigger       string              `json:"trigger"`
	Collect       bool                `json:"collect"`
	Config        json.RawMessage     `json:"config"`
	Migrated      bool                `json:"migrated"`
	Ledger        bool                `json:"ledger"`
	CheckupTables bool                `json:"checkup_tables"`
	Tables        map[string][]string `json:"tables"`
}

type jobWant struct {
	Result   json.RawMessage `json:"result"`
	Run      string          `json:"run"`
	Draft    string          `json:"draft"`
	Checkups []string        `json:"checkups"`
	Signals  []string        `json:"signals"`
	Plans    []string        `json:"plans"`
	Events   []string        `json:"events"`
}

func jobCases(t *testing.T, name string) ([]jobCall, []jobWant) {
	t.Helper()
	c := golden.Named(t, golden.LoadContract(t, "scenarios"), name)
	var in struct {
		Calls []jobCall `json:"calls"`
	}
	c.Decode(t, &in)
	var out struct {
		Calls []jobWant `json:"calls"`
	}
	if err := json.Unmarshal(c.Output, &out); err != nil {
		t.Fatal(err)
	}
	return in.Calls, out.Calls
}

// oldSchema is a database that stopped before migration `until`.
func oldSchema(t *testing.T, until string) *gorm.DB {
	t.Helper()
	conn, _ := dbtest.Schema(t)
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	err = fs.WalkDir(os.DirFS(cfg.MigrationsDir), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || path >= until {
			return err
		}
		data, err := os.ReadFile(filepath.Join(cfg.MigrationsDir, path))
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, path), data, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(conn, dir, true); err != nil {
		t.Fatal(err)
	}
	return conn
}

func jobSchema(t *testing.T, call jobCall) *gorm.DB {
	t.Helper()
	var conn *gorm.DB
	if call.CheckupTables {
		conn = emptySchema(t)
	} else {
		conn = oldSchema(t, "040")
	}
	if !call.Ledger {
		if err := conn.Exec("DROP TABLE schema_migrations").Error; err != nil {
			t.Fatal(err)
		}
	}
	loadTables(t, conn, call.Tables)
	return conn
}

type fakeMarketdata struct {
	t        *testing.T
	requests []marketdata.CollectRequest
	answer   func(marketdata.CollectRequest) (marketdata.CollectResponse, error)
}

func (f *fakeMarketdata) Collect(_ context.Context, req marketdata.CollectRequest) (marketdata.CollectResponse, error) {
	f.requests = append(f.requests, req)
	if f.answer == nil {
		f.t.Errorf("unexpected collection: %+v", req)
		return marketdata.CollectResponse{}, nil
	}
	return f.answer(req)
}

func (f *fakeMarketdata) BacktestBars(context.Context, marketdata.BarsRequest) (marketdata.BarsResponse, error) {
	f.t.Error("the facts job does not fetch backtest bars")
	return marketdata.BarsResponse{}, nil
}

func (f *fakeMarketdata) BacktestSectors(context.Context, marketdata.SectorsRequest) (marketdata.SectorsResponse, error) {
	f.t.Error("the facts job does not classify backtest stocks")
	return marketdata.SectorsResponse{}, nil
}

func newJob(t *testing.T, conn *gorm.DB, cfg config.Assistant, client marketdata.Client) facts.Job {
	t.Helper()
	root, err := config.RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	return facts.Job{DB: conn, Marketdata: client, Config: cfg, BriefsDir: filepath.Join(t.TempDir(), "briefs"),
		UniversePath: filepath.Join(root, universe.DefaultPath),
		Clock:        func() time.Time { return time.Date(2026, 11, 5, 3, 31, 0, 0, time.UTC) }}
}

// resultJSON is what the command prints, without the two values that differ from run to run.
func resultJSON(t *testing.T, result facts.Result) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatal(err)
	}
	delete(value, "run_id")
	delete(value, "draft_path")
	for _, change := range value["review"].(map[string]any)["changes"].([]any) {
		delete(change.(map[string]any), "created_at")
	}
	out, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func readDraft(t *testing.T, result facts.Result) string {
	t.Helper()
	data, err := os.ReadFile(result.DraftPath)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestJobMatchesPython(t *testing.T) {
	for _, name := range []string{"job.no_migration_040", "job.no_migration_ledger", "job.benchmark_missing", "job.full_day"} {
		t.Run(name, func(t *testing.T) {
			calls, wants := jobCases(t, name)
			for i, call := range calls {
				conn := jobSchema(t, call)
				// with a migration missing nothing is collected, whatever was asked
				job := newJob(t, conn, configOf(t, call.Config), &fakeMarketdata{t: t})
				result, err := job.Run(context.Background(), call.Now, call.Trigger, call.Collect)
				if err != nil {
					t.Fatal(err)
				}
				want := wants[i]
				sameJSON(t, "result", want.Result, resultJSON(t, result))
				if !strings.HasPrefix(result.RunID, "v3-20261105033000-") || len(result.RunID) != len("v3-20261105033000-")+8 {
					t.Errorf("run_id %q", result.RunID)
				}
				if result.DraftPath != filepath.Join(job.BriefsDir, "2026-11-04.draft.md") {
					t.Errorf("draft_path %q", result.DraftPath)
				}
				sameText(t, "draft", readDraft(t, result), want.Draft)
				run := tableRows(t, conn, "v3_runs", " - '{id,run_id,started_at,finished_at,created_at}'::text[]")
				var stored int64
				if err := conn.Raw("SELECT count(*) FROM v3_runs WHERE run_id = ?", result.RunID).Scan(&stored).Error; err != nil ||
					stored != 1 {
					t.Fatalf("run %s: %d rows, %v", result.RunID, stored, err)
				}
				sameRows(t, "run", []string{want.Run}, run[len(run)-1:])
				if !call.CheckupTables {
					continue
				}
				checkups := []string{}
				if err := conn.Raw("SELECT (to_jsonb(t) - '{id,run_id,created_at}'::text[])::text FROM v3_checkups t "+
					"WHERE run_id = ? ORDER BY ticker", result.RunID).Scan(&checkups).Error; err != nil {
					t.Fatal(err)
				}
				sameRows(t, "checkups", want.Checkups, checkups)
				sameRows(t, "signals", want.Signals, tableRows(t, conn, "v3_signals", " - '{created_at,updated_at}'::text[]"))
				sameRows(t, "plans", want.Plans, tableRows(t, conn, "v3_plans", " - '{created_at,updated_at}'::text[]"))
				sameRows(t, "events", want.Events, tableRows(t, conn, "v3_plan_events", " - 'created_at'"))
			}
		})
	}
}

func fetched(req marketdata.CollectRequest) (marketdata.CollectResponse, error) {
	var out marketdata.CollectResponse
	for _, family := range req.Families {
		out.Rows = append(out.Rows, marketdata.FetchRun{"family": family, "status": "ok", "target_count": 2,
			"ok_count": 2, "failures": []any{}, "detail": map[string]any{}})
	}
	return out, nil
}

// With collection: the day's families for the pool and the holdings, then news and filings for the stocks whose buy
// signal still has no outcome; what came back is the coverage of the draft and the run.
func TestJobCollectsThroughMarketdata(t *testing.T) {
	calls, wants := jobCases(t, "job.full_day")
	call := calls[0]
	conn := jobSchema(t, call)
	client := &fakeMarketdata{t: t, answer: fetched}
	job := newJob(t, conn, configOf(t, call.Config), client)
	result, err := job.Run(context.Background(), call.Now, "scheduled", true)
	if err != nil || result.Status != "ok" {
		t.Fatal(result.Status, err)
	}
	if len(client.requests) != 2 {
		t.Fatalf("%d requests", len(client.requests))
	}
	daily := client.requests[0]
	if want := []string{"universe", "bars", "earnings", "sector", "fred", "news", "sec_filings", "fundamentals"}; !slices.Equal(daily.Families, want) {
		t.Errorf("families %v", daily.Families)
	}
	if daily.Scope != "daily" || daily.Trigger != "scheduled" || daily.RunID != result.RunID ||
		daily.Session != "2026-11-04" || !daily.Now.Equal(call.Now) || daily.Facts == nil {
		t.Fatalf("%+v", daily)
	}
	if want := []string{"BREK", "GONE", "HASP", "HELD", "OPEN", "WEAK"}; !slices.Equal(daily.Facts.Holdings, want) {
		t.Errorf("holdings %v", daily.Facts.Holdings)
	}
	if !slices.Contains(daily.Facts.Pool, "AAAA") || slices.Contains(daily.Facts.Pool, "OLDD") ||
		!slices.Equal(daily.Facts.SectorETFs, job.Config.V3.SectorETFs) || daily.Facts.PaperHoldings == nil ||
		daily.Facts.ActiveChains == nil {
		t.Errorf("%+v", daily.Facts)
	}
	var open []string
	for _, row := range wants[0].Signals {
		var signal struct {
			Ticker, Kind, Session string
			Outcome               *string
		}
		if err := json.Unmarshal([]byte(row), &signal); err != nil {
			t.Fatal(err)
		}
		buy := signal.Kind == "pullback_end" || signal.Kind == "range_breakout" || signal.Kind == "oversold_base"
		if buy && signal.Outcome == nil && signal.Session == "2026-11-04" && !strings.HasPrefix(signal.Ticker, "S0") {
			open = append(open, signal.Ticker)
		}
	}
	slices.Sort(open)
	extra := client.requests[1]
	if !slices.Equal(extra.Families, []string{"news", "sec_filings", "fundamentals"}) ||
		extra.Scope != "screen_new_members" || !slices.Equal(extra.Explicit, slices.Compact(open)) || extra.Facts != nil {
		t.Errorf("%+v, want %v", extra, open)
	}
	if draft := readDraft(t, result); !strings.Contains(draft, "日线：2/2") || !strings.Contains(draft, "资讯：4/4") {
		t.Errorf("coverage is not in the draft:\n%s", draft)
	}
}

// marketdata not answering is a failed collection of every family asked for, not a failed run.
func TestJobSurvivesUnreachableMarketdata(t *testing.T) {
	calls, _ := jobCases(t, "job.full_day")
	call := calls[0]
	conn := jobSchema(t, call)
	client := &fakeMarketdata{t: t, answer: func(marketdata.CollectRequest) (marketdata.CollectResponse, error) {
		return marketdata.CollectResponse{}, marketdata.ErrUnreachable
	}}
	job := newJob(t, conn, configOf(t, call.Config), client)
	result, err := job.Run(context.Background(), call.Now, "scheduled", true)
	if err != nil || result.Status != "ok" || result.Checkups != 15 {
		t.Fatal(result.Status, result.Checkups, err)
	}
	draft := readDraft(t, result)
	for _, line := range []string{"日线：整族未取到：marketdata 不可达", "基本面：整族未取到：marketdata 不可达"} {
		if !strings.Contains(draft, line) {
			t.Errorf("draft lacks %q:\n%s", line, draft)
		}
	}
	var runs, written int64
	var coverage string
	if err := conn.Raw("SELECT count(*) FROM data_fetch_runs").Scan(&written).Error; err != nil {
		t.Fatal(err)
	}
	err = conn.Raw("SELECT coverage::text, count(*) OVER () FROM v3_runs WHERE run_id = ?", result.RunID).Row().
		Scan(&coverage, &runs)
	if err != nil || written != 0 || !strings.Contains(coverage, "marketdata 不可达") {
		t.Errorf("fetch runs %d, coverage %s, %v", written, coverage, err)
	}
}

func TestJobReportsAnUnavailableDatabase(t *testing.T) {
	calls, _ := jobCases(t, "job.full_day")
	var unavailable *facts.Unavailable

	// marketdata's own database is not ready
	client := &fakeMarketdata{t: t, answer: func(marketdata.CollectRequest) (marketdata.CollectResponse, error) {
		return marketdata.CollectResponse{}, &marketdata.Error{Status: 503, Kind: marketdata.KindDatabaseUnavailable,
			Message: "数据库不可达"}
	}}
	job := newJob(t, jobSchema(t, calls[0]), configOf(t, calls[0].Config), client)
	_, err := job.Run(context.Background(), calls[0].Now, "scheduled", true)
	if !errors.As(err, &unavailable) || err.Error() != "数据库不可达" {
		t.Errorf("err = %v", err)
	}

	// a database without the workbench tables
	empty, _ := dbtest.Schema(t)
	job = newJob(t, empty, defaultConfig(t), &fakeMarketdata{t: t})
	_, err = job.Run(context.Background(), calls[0].Now, "scheduled", false)
	if !errors.As(err, &unavailable) || !strings.HasPrefix(err.Error(), "工作台数据表未就绪（需执行迁移 002、011、016、017、018）："+
		"price_bars, ") {
		t.Errorf("err = %v", err)
	}

	// a closed connection
	closed := emptySchema(t)
	pool, err := closed.DB()
	if err != nil {
		t.Fatal(err)
	}
	if err := pool.Close(); err != nil {
		t.Fatal(err)
	}
	job = newJob(t, closed, defaultConfig(t), &fakeMarketdata{t: t})
	_, err = job.Run(context.Background(), calls[0].Now, "scheduled", false)
	if !errors.As(err, &unavailable) || err.Error() != "数据库不可达" {
		t.Errorf("err = %v", err)
	}
}
