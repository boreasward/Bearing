package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
	"github.com/boreasward/Bearing/backend/internal/portfolio"
	"github.com/boreasward/Bearing/backend/internal/research"
)

func TestBriefRunCommand(t *testing.T) {
	scoped, _ := dbtest.SchemaURL(t)
	conn, err := db.Open(scoped)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if pool, err := conn.DB(); err == nil {
			_ = pool.Close()
		}
	})
	if _, err := db.Migrate(conn, filepath.Join(contracttest.Root(t), "backend", "migrations"), false); err != nil {
		t.Fatal(err)
	}
	exec := func(statements ...string) {
		t.Helper()
		for _, statement := range statements {
			if err := conn.Exec(statement).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	exec(string(repoFile(t, "backend", "testdata", "mcp", "seed.sql")), "DELETE FROM v3_settings")
	now := func() time.Time { return contracttest.SeedNow }
	assistant := func() (config.Assistant, error) { return config.DefaultAssistant(), nil }
	facts := httptest.NewServer(research.New(research.Deps{DB: conn, Now: now, Assistant: assistant,
		Portfolio: nil}))
	t.Cleanup(facts.Close)
	owner := httptest.NewServer(portfolio.New(portfolio.Deps{DB: conn, Now: now, Assistant: assistant}))
	t.Cleanup(owner.Close)

	work := t.TempDir()
	for key, value := range map[string]string{
		"INVESTMENT_ASSISTANT_DATABASE_URL": scoped, "INVESTMENT_ASSISTANT_CONFIG": filepath.Join(work, "none.json"),
		"INVESTMENT_ASSISTANT_RUNTIME_BASE": filepath.Join(work, "runtime"),
		"INVESTMENT_ASSISTANT_PI_BIN":       filepath.Join(work, "no-pi"), "INVESTMENT_ASSISTANT_PI_DIR": filepath.Join(work, "pi"),
		"IA_RESEARCH_ADDR": strings.TrimPrefix(facts.URL, "http://"), "IA_PORTFOLIO_ADDR": strings.TrimPrefix(owner.URL, "http://"),
	} {
		t.Setenv(key, value)
	}
	command := func(args ...string) (int, map[string]any, string) {
		t.Helper()
		var out, errOut bytes.Buffer
		code := runBriefCommand(context.Background(), args, &out, &errOut)
		var line map[string]any
		if out.Len() > 0 {
			if strings.Count(out.String(), "\n") != 1 {
				t.Errorf("%v: not one line: %q", args, out.String())
			}
			if err := json.Unmarshal(out.Bytes(), &line); err != nil {
				t.Errorf("%v: %v %q", args, err, out.String())
			}
		}
		return code, line, errOut.String()
	}
	for _, args := range [][]string{nil, {"walk"}, {"run"}, {"run", "--session", "2026-13-01"}, {"run", "--session", "2026-11-04", "x"}} {
		if code, line, complaint := command(args...); code != 2 || line != nil || complaint == "" {
			t.Errorf("%v: exit %d %v %q", args, code, line, complaint)
		}
	}
	run := []string{"run", "--session", "2026-11-04"}
	if code, line, complaint := command(run...); code != 1 || line["error"] != "no_runtime_selected" || len(line) != 1 {
		t.Errorf("no runtime: exit %d %v %s", code, line, complaint)
	}
	exec("INSERT INTO v3_settings (key, value) VALUES ('runtime', 'pi'), ('provider', 'p'), ('model', 'm')")
	code, line, complaint := command(run...)
	if code != 1 || line["complete"] != false || line["attempts"] != 1.0 || line["error"] == nil {
		t.Errorf("a runtime that cannot start: exit %d %v %s", code, line, complaint)
	}
	// nothing left on the agenda: done without starting anything
	exec("UPDATE v3_signals SET outcome = 'unknown' WHERE session = '2026-11-04'",
		"INSERT INTO v3_holding_reviews (plan_id, session, verdict, reasons, agent_session) "+
			"VALUES (1, '2026-11-04', 'holds', 'r', 'test')",
		"INSERT INTO v3_briefs (session, status, summary) VALUES ('2026-11-04', 'draft', '好') "+
			"ON CONFLICT (session) DO UPDATE SET summary = '好'")
	if code, line, complaint := command(run...); code != 0 || line["complete"] != true || line["attempts"] != 0.0 || line["error"] != nil {
		t.Errorf("a finished day: exit %d %v %s", code, line, complaint)
	}
}
