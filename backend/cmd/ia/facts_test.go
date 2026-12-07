package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/calendar"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
)

const factsNow = "2026-11-05T03:30:00Z" // the latest closed session is 2026-11-04

// factsWorld points the commands at a fresh migrated schema, a brief directory and a marketdata nobody runs.
func factsWorld(t *testing.T) (*gorm.DB, string) {
	t.Helper()
	url, _ := dbtest.SchemaURL(t)
	conn, err := db.Open(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if pool, err := conn.DB(); err == nil {
			_ = pool.Close()
		}
	})
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(conn, cfg.MigrationsDir, true); err != nil {
		t.Fatal(err)
	}
	briefs := t.TempDir()
	file := filepath.Join(t.TempDir(), "assistant.json")
	if err := os.WriteFile(file, []byte(`{"v3":{"briefs_dir":"`+briefs+`"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("INVESTMENT_ASSISTANT_DATABASE_URL", url)
	t.Setenv("INVESTMENT_ASSISTANT_CONFIG", file)
	t.Setenv("IA_MARKETDATA_ADDR", "127.0.0.1:1")
	t.Setenv("FRED_API_KEY", "")
	return conn, briefs
}

// seedBenchmarks stores 300 quiet sessions of SPY and QQQ ending on 2026-11-04.
func seedBenchmarks(t *testing.T, conn *gorm.DB) {
	t.Helper()
	last := time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC)
	for i := range 300 {
		day := calendar.AddTradingDays(last, i-299)
		err := conn.Exec("INSERT INTO price_bars (ticker, price_date, open, high, low, close, adj_close, volume, source, "+
			"revision, fetched_at) SELECT t, ?, 100, 101, 99, 100, 100, 1000000, 'yfinance', 1, '2026-11-05T01:30Z' "+
			"FROM unnest(ARRAY['SPY', 'QQQ']) t", day).Error
		if err != nil {
			t.Fatal(err)
		}
	}
}

func ia(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	command := newRootCommand()
	command.SetArgs(args)
	command.SetOut(&stdout)
	command.SetErr(&stderr)
	err := command.Execute()
	var status exitStatus
	switch {
	case err == nil:
		return 0, stdout.String(), stderr.String()
	case errors.As(err, &status):
		return int(status), stdout.String(), stderr.String()
	}
	return 1, stdout.String(), stderr.String() + err.Error() + "\n"
}

func runCount(t *testing.T, conn *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := conn.Raw("SELECT count(*) FROM v3_runs").Scan(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

func TestFactsRunAndShow(t *testing.T) {
	conn, briefs := factsWorld(t)
	seedBenchmarks(t, conn)
	if code, out, _ := ia(t, "facts", "show"); code != 1 || out != "还没有运行记录。\n" {
		t.Fatalf("show without a run: %d %q", code, out)
	}

	code, out, errOut := ia(t, "facts", "run", "--no-collect", "--now", factsNow)
	if code != 0 || errOut != "" {
		t.Fatalf("run: %d %q %q", code, out, errOut)
	}
	// one line, the keys in Python's order and json.dumps' spacing
	start := `{"run_id": "v3-20261105033000-`
	rest := `", "session": "2026-11-04", "status": "ok", "error": null, "checkups": 0, "signals": 0, ` +
		`"review": {"changes": [], "unchecked": [], "errors": []}, "draft_path": "` +
		filepath.Join(briefs, "2026-11-04.draft.md") + "\"}\n"
	if !strings.HasPrefix(out, start) || !strings.HasSuffix(out, rest) || len(out) != len(start)+8+len(rest) {
		t.Fatalf("stdout = %s", out)
	}
	var trigger string
	if err := conn.Raw("SELECT trigger FROM v3_runs").Scan(&trigger).Error; err != nil || trigger != "manual_batch" {
		t.Errorf("trigger %q %v", trigger, err)
	}

	draft, err := os.ReadFile(filepath.Join(briefs, "2026-11-04.draft.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"facts", "show"}, {"facts", "show", "--session", "2026-11-04"}} {
		if code, out, _ := ia(t, args...); code != 0 || out != string(draft) {
			t.Errorf("%v: %d %q", args, code, out)
		}
	}
	if code, out, _ := ia(t, "facts", "show", "--session", "2026-11-03"); code != 1 || out != "还没有运行记录。\n" {
		t.Errorf("show another day: %d %q", code, out)
	}
	if code, _, errOut := ia(t, "facts", "show", "--session", "11/04"); code == 0 || errOut == "" {
		t.Errorf("a malformed day: %d %q", code, errOut)
	}
}

func TestFactsRunWithCollectionButNoMarketdata(t *testing.T) {
	conn, briefs := factsWorld(t)
	seedBenchmarks(t, conn)
	code, out, _ := ia(t, "facts", "run", "--now", factsNow, "--trigger", "scheduled")
	if code != 0 || !strings.Contains(out, `"status": "ok"`) {
		t.Fatalf("%d %s", code, out)
	}
	draft, err := os.ReadFile(filepath.Join(briefs, "2026-11-04.draft.md"))
	if err != nil || !strings.Contains(string(draft), "日线：整族未取到：marketdata 不可达") {
		t.Errorf("%v\n%s", err, draft)
	}
}

func TestFactsRunExitsOneOnAnErrorRun(t *testing.T) {
	conn, _ := factsWorld(t)
	code, out, _ := ia(t, "facts", "run", "--no-collect", "--now", factsNow)
	if code != 1 || !strings.Contains(out, `"status": "error", "error": "基准日线缺失：SPY: missing_signal_bar"`) {
		t.Fatalf("%d %s", code, out)
	}
	if n := runCount(t, conn); n != 1 {
		t.Errorf("%d runs", n)
	}
}

func TestFactsRefusesAnUnknownTrigger(t *testing.T) {
	conn, _ := factsWorld(t)
	code, out, errOut := ia(t, "facts", "run", "--trigger", "manual")
	want := "argument --trigger: invalid choice: 'manual' (choose from 'scheduled', 'manual_batch')\n"
	if code != 2 || out != "" || errOut != want {
		t.Errorf("%d %q %q", code, out, errOut)
	}
	if n := runCount(t, conn); n != 0 {
		t.Errorf("%d runs", n)
	}
}

func TestFactsExitsTwoWithoutADatabase(t *testing.T) {
	t.Setenv("INVESTMENT_ASSISTANT_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	for url, reason := range map[string]string{"": "数据库未配置", "postgresql://test@127.0.0.1:1/none": "数据库不可达"} {
		t.Setenv("INVESTMENT_ASSISTANT_DATABASE_URL", url)
		for _, args := range [][]string{{"facts", "run", "--no-collect"}, {"facts", "show"}} {
			code, out, errOut := ia(t, args...)
			if code != 2 || out != "" || errOut != "数据库不可用："+reason+"\n" {
				t.Errorf("%q %v: %d %q %q", url, args, code, out, errOut)
			}
		}
	}
}
