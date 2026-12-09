package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var keys = []string{
	"INVESTMENT_ASSISTANT_DATABASE_URL", "INVESTMENT_ASSISTANT_TEST_DATABASE_URL",
	"INVESTMENT_ASSISTANT_ALLOW_DROP_V2_TABLES", "HERMES_DASHBOARD_HOST", "HERMES_DASHBOARD_PORT",
	"HERMES_DASHBOARD_USER", "SERVER_PWD", "HERMES_DASHBOARD_PASSWORD", "HERMES_DASHBOARD_ALLOW_PUBLIC",
	"IA_SERVER_PORT", "IA_PYTHON_UPSTREAM", "IA_STATIC_DIR", "IA_MIGRATIONS_DIR", "IA_MARKETDATA_ADDR",
	"IA_PORTFOLIO_ADDR", "IA_RESEARCH_ADDR", "IA_AGENT_ADDR", "INVESTMENT_ASSISTANT_CONFIG",
	"IA_SCHEDULER_ADDR",
}

// clearEnv removes every variable Load reads, restoring them when the test ends.
func clearEnv(t *testing.T) {
	t.Helper()
	for _, key := range keys {
		t.Setenv(key, "")
		os.Unsetenv(key)
	}
}

// load reads a configuration whose env file holds exactly content (never the repository's own .env).
func load(t *testing.T, content string) Config {
	t.Helper()
	file := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(file)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestLoadDefaults(t *testing.T) {
	clearEnv(t)
	cfg, err := Load(filepath.Join(t.TempDir(), "absent.env"))
	if err != nil {
		t.Fatal(err)
	}
	root, err := RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		MigrationsDir:       filepath.Join(root, "backend", "migrations"),
		StaticDir:           filepath.Join(root, "frontend", "dist"),
		PythonUpstream:      "", // none: the gateway forwards nothing it has no route for
		MarketdataAddr:      "127.0.0.1:8791",
		PortfolioAddr:       "127.0.0.1:8793",
		ResearchAddr:        "127.0.0.1:8792",
		AgentAddr:           "127.0.0.1:8794",
		SchedulerAddr:       "127.0.0.1:8795",
		AssistantConfigPath: "/opt/hermes-investment-assistant/config/investment-assistant.json",
		Server:              ServerConfig{Host: "127.0.0.1", Port: 8790, User: "jianjustin"},
	}
	if cfg != want {
		t.Fatalf("got %+v\nwant %+v", cfg, want)
	}
	if !strings.HasSuffix(cfg.MigrationsDir, "/backend/migrations") {
		t.Fatalf("MigrationsDir = %q", cfg.MigrationsDir)
	}
}

func TestLoadIgnoresDashboardPort(t *testing.T) {
	clearEnv(t)
	t.Setenv("HERMES_DASHBOARD_PORT", "8787")
	if got := load(t, "HERMES_DASHBOARD_PORT=8787\n").Server.Port; got != 8790 {
		t.Fatalf("Port = %d, want 8790", got)
	}
	t.Setenv("IA_SERVER_PORT", "9000")
	if got := load(t, "").Server.Port; got != 9000 {
		t.Fatalf("Port = %d, want 9000", got)
	}
}

func TestLoadRejectsBadPort(t *testing.T) {
	clearEnv(t)
	for _, value := range []string{"http", "0", "70000"} {
		t.Setenv("IA_SERVER_PORT", value)
		_, err := Load(filepath.Join(t.TempDir(), "absent.env"))
		if err == nil || !strings.Contains(err.Error(), "IA_SERVER_PORT") {
			t.Fatalf("IA_SERVER_PORT=%s: err = %v", value, err)
		}
	}
}

func TestPasswordPrecedence(t *testing.T) {
	clearEnv(t)
	t.Setenv("SERVER_PWD", "a")
	t.Setenv("HERMES_DASHBOARD_PASSWORD", "b")
	if got := load(t, "").Server.Password; got != "a" {
		t.Fatalf("Password = %q, want a", got)
	}
	t.Setenv("SERVER_PWD", "")
	if got := load(t, "").Server.Password; got != "b" {
		t.Fatalf("empty SERVER_PWD: Password = %q, want b", got)
	}
}

func TestEnvFileUnderEnv(t *testing.T) {
	clearEnv(t)
	content := "INVESTMENT_ASSISTANT_DATABASE_URL=file\nHERMES_DASHBOARD_USER=from-file\n"
	if got := load(t, content).DatabaseURL; got != "file" {
		t.Fatalf("DatabaseURL = %q, want file", got)
	}
	t.Setenv("INVESTMENT_ASSISTANT_DATABASE_URL", "env")
	cfg := load(t, content)
	if cfg.DatabaseURL != "env" || cfg.Server.User != "from-file" {
		t.Fatalf("got DatabaseURL %q, User %q", cfg.DatabaseURL, cfg.Server.User)
	}
	if _, leaked := os.LookupEnv("HERMES_DASHBOARD_USER"); leaked {
		t.Fatal("Load wrote the env file into the process environment")
	}
}

func TestOverrides(t *testing.T) {
	clearEnv(t)
	t.Setenv("IA_PYTHON_UPSTREAM", "http://127.0.0.1:9999")
	t.Setenv("IA_STATIC_DIR", "/tmp/static")
	t.Setenv("IA_MIGRATIONS_DIR", "/tmp/migrations")
	t.Setenv("IA_MARKETDATA_ADDR", "127.0.0.1:9001")
	t.Setenv("IA_PORTFOLIO_ADDR", "127.0.0.1:9003")
	t.Setenv("IA_RESEARCH_ADDR", "127.0.0.1:9002")
	t.Setenv("IA_AGENT_ADDR", "127.0.0.1:9004")
	t.Setenv("HERMES_DASHBOARD_HOST", "0.0.0.0")
	t.Setenv("INVESTMENT_ASSISTANT_TEST_DATABASE_URL", "test-url")
	cfg := load(t, "")
	if cfg.PythonUpstream != "http://127.0.0.1:9999" || cfg.StaticDir != "/tmp/static" ||
		cfg.MigrationsDir != "/tmp/migrations" || cfg.MarketdataAddr != "127.0.0.1:9001" ||
		cfg.PortfolioAddr != "127.0.0.1:9003" || cfg.ResearchAddr != "127.0.0.1:9002" || cfg.AgentAddr != "127.0.0.1:9004" ||
		cfg.Server.Host != "0.0.0.0" || cfg.TestDatabaseURL != "test-url" {
		t.Fatalf("got %+v", cfg)
	}
}

func TestFlags(t *testing.T) {
	clearEnv(t)
	for value, want := range map[string]bool{"1": true, "true": true, "YES": true, "0": false, "on": false} {
		t.Setenv("HERMES_DASHBOARD_ALLOW_PUBLIC", value)
		if got := load(t, "").Server.AllowPublic; got != want {
			t.Fatalf("ALLOW_PUBLIC=%q: %v", value, got)
		}
	}
	for value, want := range map[string]bool{"1": true, "true": false, "": false} {
		t.Setenv("INVESTMENT_ASSISTANT_ALLOW_DROP_V2_TABLES", value)
		if got := load(t, "").AllowDropV2; got != want {
			t.Fatalf("ALLOW_DROP_V2=%q: %v", value, got)
		}
	}
}

// chdirOutsideRepo runs the test from a directory that has no backend/migrations/ above it, the way a
// LaunchAgent or systemd unit starts the service.
func chdirOutsideRepo(t *testing.T) {
	t.Helper()
	start, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(start) })
}

// python-dotenv does not expand a bare $VAR and treats # as a comment only after whitespace.
func TestLoadDoesNotExpandBareVariables(t *testing.T) {
	clearEnv(t)
	t.Setenv("W0RD", "expanded")
	t.Setenv("HOME", "/home/someone")
	cfg := load(t, "INVESTMENT_ASSISTANT_DATABASE_URL=p$W0RD#x\nHERMES_DASHBOARD_USER=\"q$HOME\"\n")
	if cfg.DatabaseURL != "p$W0RD#x" {
		t.Fatalf("DatabaseURL = %q, want the literal p$W0RD#x", cfg.DatabaseURL)
	}
	if cfg.Server.User != "q$HOME" {
		t.Fatalf("User = %q, want the literal q$HOME", cfg.Server.User)
	}
}

func TestLoadExplicitDirsNeedNoRepoRoot(t *testing.T) {
	clearEnv(t)
	t.Setenv("IA_MIGRATIONS_DIR", "/srv/ia/migrations")
	t.Setenv("IA_STATIC_DIR", "/srv/ia/dist")
	chdirOutsideRepo(t)
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load outside the repository with both directories given: %v", err)
	}
	if cfg.MigrationsDir != "/srv/ia/migrations" || cfg.StaticDir != "/srv/ia/dist" {
		t.Fatalf("got %+v", cfg)
	}
}

func TestLoadDefaultsNeedRepoRoot(t *testing.T) {
	clearEnv(t)
	chdirOutsideRepo(t)
	if _, err := Load(""); err == nil || !strings.Contains(err.Error(), "repository root") {
		t.Fatalf("err = %v, want the repository root error", err)
	}
	t.Setenv("IA_MIGRATIONS_DIR", "/srv/ia/migrations") // the static default still needs the root
	if _, err := Load(""); err == nil || !strings.Contains(err.Error(), "repository root") {
		t.Fatalf("err = %v, want the repository root error", err)
	}
}

// The Python services call load_dotenv, so what Pi inherits may come from .env; AdoptEnvFile does that for the
// variables it is asked for and never overrides the process environment.
func TestAdoptEnvFile(t *testing.T) {
	clearEnv(t)
	for _, key := range []string{"IA_ADOPT_A", "IA_ADOPT_SET", "IA_ADOPT_OTHER"} {
		t.Setenv(key, "")
		os.Unsetenv(key)
	}
	t.Setenv("IA_ADOPT_SET", "")
	file := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(file, []byte("IA_ADOPT_A=1\nIA_ADOPT_SET=2\nIA_ADOPT_OTHER=3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wanted := func(key string) bool { return key != "IA_ADOPT_OTHER" }
	if err := AdoptEnvFile(file, wanted); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("IA_ADOPT_A"); got != "1" {
		t.Errorf("A = %q", got)
	}
	if got := os.Getenv("IA_ADOPT_SET"); got != "" {
		t.Errorf("a set (empty) variable was overridden: %q", got)
	}
	if _, found := os.LookupEnv("IA_ADOPT_OTHER"); found {
		t.Error("an unwanted variable was adopted")
	}
	if err := AdoptEnvFile(filepath.Join(t.TempDir(), "absent"), wanted); err != nil {
		t.Errorf("absent file: %v", err)
	}
}
