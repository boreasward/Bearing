package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
	"github.com/boreasward/Bearing/backend/internal/platform/runlock"
	"github.com/boreasward/Bearing/backend/internal/scheduler/service"
)

// runIA runs the command in this process.
func runIA(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	command := newRootCommand()
	command.SetArgs(args)
	command.SetOut(&out)
	command.SetErr(&errOut)
	if err := command.Execute(); err != nil {
		var status exitStatus
		if !errors.As(err, &status) {
			t.Fatalf("%v: %v", args, err)
		}
		code = int(status)
	}
	return code, out.String(), errOut.String()
}

// dailySchema is a migrated schema of its own and the environment that points the command at it.
func dailySchema(t *testing.T) (*gorm.DB, string) {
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
	if _, err := db.Migrate(conn, filepath.Join(contracttest.Root(t), "backend", "migrations"), false); err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	file := filepath.Join(work, "assistant.json")
	if err := os.WriteFile(file, []byte(`{"v3":{"briefs_dir":"`+filepath.Join(work, "run", "briefs")+`"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{"INVESTMENT_ASSISTANT_DATABASE_URL": url, "INVESTMENT_ASSISTANT_CONFIG": file,
		"DISCORD_WEBHOOK_SIGNALS": "", "DISCORD_WEBHOOK_EARNINGS": ""} {
		t.Setenv(key, value)
	}
	return conn, work
}

type cliCase struct {
	exit           int
	stdout, stderr string
}

func cliGolden(t *testing.T, name string) cliCase {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(contracttest.Root(t), "backend", "testdata", "cli", "daily", name+".txt"))
	if err != nil {
		t.Fatal(err)
	}
	head, rest, _ := strings.Cut(string(data), "\n--- stdout\n")
	var out cliCase
	if _, err := fmt.Sscanf(head, "exit: %d", &out.exit); err != nil {
		t.Fatal(err)
	}
	out.stdout, out.stderr, _ = strings.Cut(rest, "--- stderr\n")
	return out
}

// said is what stderr says to the user: the Go job's step lines (AC-39) aside, and for an argument error what follows
// its usage line, where only the program's name differs.
func said(stderr string) string {
	kept := ""
	for _, line := range strings.SplitAfter(stderr, "\n") {
		if !strings.HasPrefix(line, "daily: step=") {
			kept += line
		}
	}
	stderr = kept
	if _, after, found := strings.Cut(stderr, ": error: "); found && strings.HasPrefix(stderr, "usage: ") {
		return after
	}
	return stderr
}

func sameAsPython(t *testing.T, name string, args ...string) {
	t.Helper()
	want := cliGolden(t, name)
	code, stdout, stderr := runIA(t, append([]string{"daily"}, args...)...)
	if code != want.exit || stdout != want.stdout || said(stderr) != said(want.stderr) {
		t.Errorf("%s:\n exit %d, want %d\n stdout %q\n   want %q\n stderr %q\n   want %q", name, code, want.exit,
			stdout, want.stdout, stderr, want.stderr)
	}
}

func TestDailySettings(t *testing.T) {
	conn, work := dailySchema(t)
	// the made-up Pi directory of the exporter
	for name, content := range map[string]string{
		"models.json": `{"providers": {"zeta": {"models": [{"id": "z-1"}, {"id": 7}, {"id": ""}, {}]}, "alpha": {"models": []}, "中文": {"models": [{"id": "<模型>&"}]}}}`,
		"auth.json":   `{"beta": {}, "alpha": {}}`,
		"pi":          "#!/bin/sh\necho '{\"status\": \"missing\"}'\n",
	} {
		if err := os.WriteFile(filepath.Join(work, name), []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("INVESTMENT_ASSISTANT_PI_DIR", work)
	t.Setenv("INVESTMENT_ASSISTANT_PI_BIN", filepath.Join(work, "pi"))
	t.Setenv("INVESTMENT_ASSISTANT_AGY_BIN", filepath.Join(work, "no-agy"))
	stored := func() (n int) {
		conn.Raw("SELECT count(*) FROM v3_settings").Scan(&n)
		return n
	}
	set := func(runtime, provider, model string) []string {
		return []string{"settings", "set", "--runtime", runtime, "--provider", provider, "--model", model}
	}
	sameAsPython(t, "settings_show_empty", "settings", "show")
	sameAsPython(t, "settings_options", "settings", "options")
	sameAsPython(t, "settings_set_pi_not_ready", set("pi", "nope", "m")...)
	sameAsPython(t, "settings_set_empty_value", set("pi", "", "m")...)
	sameAsPython(t, "settings_set_missing_arguments", "settings", "set", "--runtime", "fake")
	sameAsPython(t, "settings_set_unknown_runtime", set("other", "p", "m")...)
	if code, _, stderr := runIA(t, "daily", "settings", "set", "--runtime", "other", "--provider", "p", "--model", "m"); code != 2 ||
		!strings.Contains(stderr, "--runtime {pi,agy,fake}") {
		t.Errorf("settings set usage: %d %q", code, stderr)
	}
	t.Setenv("INVESTMENT_ASSISTANT_PI_BIN", "/nonexistent/pi")
	sameAsPython(t, "settings_set_pi_missing", set("pi", "nope", "m")...)
	if stored() != 0 {
		t.Fatalf("a refused selection was stored: %d", stored())
	}
	sameAsPython(t, "settings_set_saved", set("fake", "prov-a", "model-a1")...)
	sameAsPython(t, "settings_show_saved", "settings", "show")
	if stored() != 3 {
		t.Errorf("%d", stored())
	}
	t.Setenv("INVESTMENT_ASSISTANT_DATABASE_URL", "")
	sameAsPython(t, "settings_show_no_database", "settings", "show")
}

func TestDailySettingsAgy(t *testing.T) {
	_, work := dailySchema(t)
	t.Setenv("INVESTMENT_ASSISTANT_PI_DIR", work)
	t.Setenv("INVESTMENT_ASSISTANT_AGY_BIN", filepath.Join(work, "no-agy"))

	// missing agy binary
	if code, stdout, stderr := runIA(t, "daily", "settings", "set", "--runtime", "agy", "--provider", "antigravity", "--model", "gemini-4-neon-high"); code != 2 ||
		stdout != "" || !strings.Contains(stderr, "无法运行 agy login --status") {
		t.Fatalf("missing binary: %d %q %q", code, stdout, stderr)
	}

	// agy login --status fails
	failBin := filepath.Join(work, "agy-fail")
	if err := os.WriteFile(failBin, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("INVESTMENT_ASSISTANT_AGY_BIN", failBin)
	if code, stdout, stderr := runIA(t, "daily", "settings", "set", "--runtime", "agy", "--provider", "antigravity", "--model", "gemini-4-neon-high"); code != 2 ||
		stdout != "" || !strings.Contains(stderr, "agy 未登录") {
		t.Fatalf("not logged in: %d %q %q", code, stdout, stderr)
	}
	if code, stdout, stderr := runIA(t, "daily", "settings", "set", "--runtime", "agy", "--provider", "xai", "--model", "gemini-4-neon-high"); code != 2 ||
		stdout != "" || !strings.Contains(stderr, "agy 运行时的提供方必须为 antigravity") {
		t.Fatalf("wrong provider: %d %q %q", code, stdout, stderr)
	}

	// agy login --status succeeds
	okBin := filepath.Join(work, "agy-ok")
	if err := os.WriteFile(okBin, []byte("#!/bin/sh\nif [ \"$1\" = \"login\" ] && [ \"$2\" = \"--status\" ]; then exit 0; fi\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("INVESTMENT_ASSISTANT_AGY_BIN", okBin)
	if code, stdout, stderr := runIA(t, "daily", "settings", "set", "--runtime", "agy", "--provider", "antigravity", "--model", "gemini-4-neon-high"); code != 0 ||
		stdout != "已保存。\n" || stderr != "" {
		t.Fatalf("save agy: %d %q %q", code, stdout, stderr)
	}
	if code, stdout, stderr := runIA(t, "daily", "settings", "show"); code != 0 ||
		stdout != `{"runtime": "agy", "provider": "antigravity", "model": "gemini-4-neon-high"}`+"\n" || stderr != "" {
		t.Fatalf("show agy: %d %q %q", code, stdout, stderr)
	}
}

func TestDailyRunAgySpec(t *testing.T) {
	dailySchema(t)
	var asked service.Options
	runDailyJob = func(_ context.Context, _ service.Deps, o service.Options) (service.RunResult, error) {
		asked = o
		return service.RunResult{Status: "draft"}, nil
	}
	t.Cleanup(func() { runDailyJob = service.RunDaily })

	code, _, stderr := runIA(t, "daily", "run", "--no-collect", "--runtime", "agy", "--provider", "antigravity", "--model", "gemini-4-neon-high")
	if code != 0 || stderr != "" || asked.Spec == nil || asked.Spec.Runtime != "agy" ||
		asked.Spec.Provider != "antigravity" || asked.Spec.Model != "gemini-4-neon-high" {
		t.Fatalf("run agy: exit %d, stderr %q, spec %+v", code, stderr, asked.Spec)
	}
	if code, _, stderr := runIA(t, "daily", "run", "--runtime", "other"); code != 2 ||
		!strings.Contains(stderr, "[--runtime {pi,agy,fake}]") {
		t.Errorf("run usage: %d %q", code, stderr)
	}
}

func TestDailyRunArgs(t *testing.T) {
	conn, work := dailySchema(t)
	sameAsPython(t, "run_partial_one", "run", "--runtime", "fake")
	sameAsPython(t, "run_partial_two", "run", "--provider", "p", "--model", "m")
	sameAsPython(t, "run_unknown_runtime", "run", "--runtime", "other")
	for _, args := range [][]string{{"run", "--nothing"}, {"run", "extra"}, {"run", "--model"}, {}, {"other"}} {
		if code, stdout, stderr := runIA(t, append([]string{"daily"}, args...)...); code != 2 || stdout != "" ||
			!strings.Contains(stderr, ": error: ") {
			t.Errorf("%v: %d %q %q", args, code, stdout, stderr)
		}
	}
	var rows int
	conn.Raw("SELECT (SELECT count(*) FROM v3_briefs) + (SELECT count(*) FROM v3_runs)").Scan(&rows)
	if _, err := os.Stat(filepath.Join(work, "run")); rows != 0 || !os.IsNotExist(err) {
		t.Errorf("a refused command wrote something: %d %v", rows, err)
	}
	t.Setenv("INVESTMENT_ASSISTANT_DATABASE_URL", "")
	sameAsPython(t, "run_no_database", "run", "--no-collect")
}

// standIns answers as research, portfolio, agent and marketdata do, on the command's database.
func standIns(t *testing.T, conn *gorm.DB, work string, facts *string, print *string) {
	t.Helper()
	own, err := db.Fingerprint(conn)
	if err != nil {
		t.Fatal(err)
	}
	*print = own
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		out := map[string]any{"status": "ok"}
		switch r.URL.Path {
		case "/internal/dbid":
			out = map[string]any{"fingerprint": *print}
		case "/internal/facts/run":
			conn.Exec("INSERT INTO v3_runs (run_id, session, trigger, status, draft_md, started_at, finished_at) VALUES "+
				"('r', '2026-11-04', 'scheduled', ?, 'd', now(), now()) ON CONFLICT (run_id) DO NOTHING", *facts)
			out = map[string]any{"session": "2026-11-04", "status": *facts, "run_id": "r", "draft_md": "d",
				"draft_path": filepath.Join(work, "run", "briefs", "2026-11-04.draft.md")}
			if *facts == "error" {
				out["error"] = "基准日线缺失"
			}
		case "/internal/signals/close-unprocessed":
			out = map[string]any{"closed": 0}
		case "/internal/brief/render":
			out = map[string]any{"markdown": "m\n", "discord_lines": []string{"x"}}
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(server.Close)
	for _, key := range []string{"IA_RESEARCH_ADDR", "IA_PORTFOLIO_ADDR", "IA_AGENT_ADDR", "IA_MARKETDATA_ADDR"} {
		t.Setenv(key, strings.TrimPrefix(server.URL, "http://"))
	}
}

func TestDailyRunPrintsResult(t *testing.T) {
	conn, work := dailySchema(t)
	facts, print := "ok", ""
	standIns(t, conn, work, &facts, &print)
	code, stdout, stderr := runIA(t, "daily", "run")
	want := `{"session": "2026-11-04", "status": "draft", "attempts": 0, "complete": false, "pushed": false, ` +
		`"weekly_pushed": false, "brief_path": "` + filepath.Join(work, "run", "briefs", "2026-11-04.md") + `"}` + "\n"
	if code != 0 || stdout != want || !strings.Contains(stderr, "daily: step=facts status=ok") {
		t.Errorf("%d\n%q\n%q\n%s", code, stdout, want, stderr)
	}

	// an error day with nowhere to push it: the reason, no result
	facts = "error"
	code, stdout, stderr = runIA(t, "daily", "run", "--no-collect")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "\n推送失败：错误通知：") {
		t.Errorf("%d %q %s", code, stdout, stderr)
	}

	facts, print = "ok", strings.Repeat("0", 64)
	if code, stdout, stderr = runIA(t, "daily", "run"); code != 2 || stdout != "" ||
		!strings.Contains(stderr, "数据库不一致：research 连的库与本进程不同") {
		t.Errorf("%d %q %s", code, stdout, stderr)
	}

	cfg, err := config.LoadAssistant("")
	if err != nil {
		t.Fatal(err)
	}
	base, err := runlock.RuntimeBase(cfg)
	if err != nil {
		t.Fatal(err)
	}
	release, err := runlock.Acquire(base, "chat")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	code, stdout, _ = runIA(t, "daily", "run")
	if code != 3 || stdout != `{"session": null, "status": "busy", "attempts": 0, "complete": false, "pushed": false, `+
		`"weekly_pushed": false, "brief_path": null}`+"\n" {
		t.Errorf("%d %q", code, stdout)
	}
}

// --env-file names the database; the process environment still wins over it (load_dotenv).
func TestDailyRunEnvFile(t *testing.T) {
	_, work := dailySchema(t)
	url := os.Getenv("INVESTMENT_ASSISTANT_DATABASE_URL")
	file := filepath.Join(work, "env")
	if err := os.WriteFile(file, []byte("INVESTMENT_ASSISTANT_DATABASE_URL='"+url+"'\nIA_RESEARCH_ADDR=127.0.0.1:1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("IA_RESEARCH_ADDR", "") // restored, and unset for this test
	t.Setenv("INVESTMENT_ASSISTANT_DATABASE_URL", "")
	os.Unsetenv("INVESTMENT_ASSISTANT_DATABASE_URL")
	os.Unsetenv("IA_RESEARCH_ADDR")
	code, _, stderr := runIA(t, "daily", "run", "--env-file", file)
	if code != 2 || !strings.Contains(stderr, "数据库不可用：research 服务不可达") {
		t.Errorf("%d %s", code, stderr)
	}
}

// R5-S2: --timeout and IA_DAILY_TIMEOUT reach the job as its time limit; a value that is no duration is refused with
// the reason before anything is locked.
func TestDailyRunTimeout(t *testing.T) {
	dailySchema(t)
	var asked service.Options
	runDailyJob = func(_ context.Context, _ service.Deps, o service.Options) (service.RunResult, error) {
		asked = o
		return service.RunResult{Status: "draft"}, nil
	}
	t.Cleanup(func() { runDailyJob = service.RunDaily })

	t.Setenv("IA_DAILY_TIMEOUT", "")
	if code, _, stderr := runIA(t, "daily", "run", "--no-collect", "--timeout", "2s"); code != 0 || asked.Timeout != 2*time.Second {
		t.Errorf("--timeout 2s: exit %d, %v, %s", code, asked.Timeout, stderr)
	}
	t.Setenv("IA_DAILY_TIMEOUT", "90m")
	if code, _, stderr := runIA(t, "daily", "run", "--no-collect"); code != 0 || asked.Timeout != 90*time.Minute {
		t.Errorf("IA_DAILY_TIMEOUT: exit %d, %v, %s", code, asked.Timeout, stderr)
	}
	if code, _, stderr := runIA(t, "daily", "run", "--no-collect", "--timeout", "5m"); code != 0 || asked.Timeout != 5*time.Minute {
		t.Errorf("--timeout wins over the environment: exit %d, %v, %s", code, asked.Timeout, stderr)
	}

	// refused: exit 1, the reason in Chinese, and the job (which takes the lock) is not started
	asked = service.Options{Timeout: -1}
	for _, c := range []struct{ flag, env string }{{"abc", ""}, {"0s", ""}, {"-1m", ""}, {"", "abc"}} {
		t.Setenv("IA_DAILY_TIMEOUT", c.env)
		args := []string{"daily", "run", "--no-collect"}
		if c.flag != "" {
			args = append(args, "--timeout", c.flag)
		}
		code, stdout, stderr := runIA(t, args...)
		if code != 1 || stdout != "" || !strings.Contains(stderr, "总时限") || asked.Timeout != -1 {
			t.Errorf("%v %q: exit %d, stdout %q, stderr %q, job started: %v", args, c.env, code, stdout, stderr, asked.Timeout != -1)
		}
	}
}
