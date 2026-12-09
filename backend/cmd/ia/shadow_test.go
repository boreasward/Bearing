package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
)

// seedDump makes a small day's input and returns it as a pg_dump archive.
func seedDump(t *testing.T, server disposableServer) string {
	t.Helper()
	url, drop, err := server.Create(context.Background(), server.Own("shadow_seed"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := drop(); err != nil {
			t.Error(err)
		}
	})
	conn, err := db.Open(url)
	if err != nil {
		t.Fatal(err)
	}
	defer closeConn(conn)
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(conn, cfg.MigrationsDir, true); err != nil {
		t.Fatal(err)
	}
	seedBenchmarks(t, conn)
	for _, statement := range []string{
		"INSERT INTO watchlist_items (ticker) VALUES ('QQQ')",
		"INSERT INTO v3_signals (ticker, session, kind, close) VALUES ('QQQ', '2026-10-01', 'weakening', 100)",
	} {
		if err := conn.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	dump := filepath.Join(t.TempDir(), "seed.dump")
	if output, err := exec.Command("pg_dump", "-Fc", "--file", dump, url).CombinedOutput(); err != nil {
		t.Fatalf("pg_dump: %v %s", err, output)
	}
	return dump
}

func shadowTestPlan(t *testing.T) shadowPlan {
	t.Helper()
	server := testServer(t)
	t.Setenv("INVESTMENT_ASSISTANT_DATABASE_URL", "postgresql://nobody@db.invalid/real") // never read
	session := time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC)
	return shadowPlan{server: server, dump: seedDump(t, server), session: session, now: shadowMoment(session),
		out: t.TempDir()}
}

func noShadowLeftovers(t *testing.T, server disposableServer) {
	t.Helper()
	for _, name := range []string{server.Own("shadow_py"), server.Own("shadow_go")} {
		if databaseExists(t, server, name) {
			t.Errorf("%s left behind", name)
		}
	}
}

func TestShadowMomentIsAfterThatSessionAndBeforeTheNextCloses(t *testing.T) {
	for session, want := range map[string]string{
		"2026-11-04": "2026-11-05T14:00:00Z", // Wednesday → Thursday 09:00 New York
		"2026-12-04": "2026-12-07T14:00:00Z", // Friday → Monday
		"2026-11-25": "2026-11-27T14:00:00Z", // over Thanksgiving
	} {
		day, err := time.Parse(time.DateOnly, session)
		if err != nil {
			t.Fatal(err)
		}
		if got := shadowMoment(day).Format(time.RFC3339); got != want {
			t.Errorf("%s: %s, want %s", session, got, want)
		}
	}
}

// Both sides run the Go job here: the restore, the comparison and the cleanup are what is tested.
func TestShadowRunRestoresComparesAndCleansUp(t *testing.T) {
	plan := shadowTestPlan(t)
	result, err := runShadow(context.Background(), plan, goShadow, goShadow)
	if err != nil || result.differences != 0 {
		report, _ := os.ReadFile(result.report)
		t.Fatalf("%+v %v\n%s", result, err, report)
	}
	report, err := os.ReadFile(result.report)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# 影子运行 2026-11-04", "差异合计：0", "| 草稿简报 | 2 | 2 | 0 |", "| 体检 | 1 | 1 | 0 |",
		"| 信号 | 1 | 1 | 0 |", "| 运行记录 | 1 | 1 | 0 |", "| 复查结论 | 1 | 1 | 0 |"} {
		if !strings.Contains(string(report), want) {
			t.Errorf("report lacks %q:\n%s", want, report)
		}
	}
	noShadowLeftovers(t, plan.server)

	plan.selfCheck = true
	result, err = runShadow(context.Background(), plan, goShadow, goShadow)
	if err != nil || result.differences == 0 || result.tampered == "" {
		t.Fatalf("self check: %+v %v", result, err)
	}
	report, _ = os.ReadFile(result.report)
	if !strings.Contains(string(report), "自检") || !strings.Contains(string(report), "## 信号") {
		t.Errorf("%s", report)
	}
	noShadowLeftovers(t, plan.server)
}

func TestShadowRunCleansUpAfterAFailureAndKeepsOnRequest(t *testing.T) {
	plan := shadowTestPlan(t)
	broken := func(context.Context, shadowPlan, shadowSide) (shadowOutcome, error) {
		return shadowOutcome{}, errors.New("boom")
	}
	if _, err := runShadow(context.Background(), plan, broken, goShadow); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("%v", err)
	}
	noShadowLeftovers(t, plan.server)

	plan.keep = true
	if _, err := runShadow(context.Background(), plan, goShadow, goShadow); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{plan.server.Own("shadow_py"), plan.server.Own("shadow_go")} {
		if !databaseExists(t, plan.server, name) {
			t.Errorf("%s not kept", name)
		}
		if err := plan.server.exec(context.Background(), `DROP DATABASE "`+name+`" WITH (FORCE)`); err != nil {
			t.Error(err)
		}
	}
}

func TestShadowRunRefusesUnsafeInput(t *testing.T) {
	plain := filepath.Join(t.TempDir(), "plain.sql")
	if err := os.WriteFile(plain, []byte("\\connect investment_assistant\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "x.dump")
	if err := os.WriteFile(archive, []byte("PGDMP-not-really"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"--dump", archive, "--session", "2026-11-04", "--server", "postgresql://real@127.0.0.1:5432/investment_assistant"},
		{"--dump", archive, "--session", "2026-11-04", "--server", "postgresql://real@db.example.com:55433/p3_x"},
		{"--dump", plain, "--session", "2026-11-04"},
		{"--dump", archive, "--session", "2026-11-07"}, // a Saturday
		{"--dump", archive},
		{"--session", "2026-11-04"},
	} {
		code, _, errOut := ia(t, append([]string{"shadow-run", "--out", t.TempDir(), "--legacy-root", fakeLegacy(t, "py_facts.py")}, args...)...)
		if code != 2 || errOut == "" || strings.Contains(errOut, "--legacy-root") { // refused for its own reason
			t.Errorf("%v: %d %q", args, code, errOut)
		}
	}
}
