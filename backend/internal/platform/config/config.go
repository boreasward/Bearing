// Package config reads the environment and the repository's .env the way the Python services do.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Config is everything the Go services and ia read. Nothing is validated here: a service without a database still
// starts; whoever needs DatabaseURL checks it.
type Config struct {
	DatabaseURL     string // INVESTMENT_ASSISTANT_DATABASE_URL
	TestDatabaseURL string // INVESTMENT_ASSISTANT_TEST_DATABASE_URL
	MigrationsDir   string // IA_MIGRATIONS_DIR, default <repo>/backend/migrations
	StaticDir       string // IA_STATIC_DIR, default <repo>/frontend/dist
	PythonUpstream  string // IA_PYTHON_UPSTREAM; empty: no Python behind the gateway
	MarketdataAddr  string // IA_MARKETDATA_ADDR
	PortfolioAddr   string // IA_PORTFOLIO_ADDR
	ResearchAddr    string // IA_RESEARCH_ADDR
	AgentAddr       string // IA_AGENT_ADDR
	SchedulerAddr   string // IA_SCHEDULER_ADDR
	// AssistantConfigPath is the assistant configuration file (INVESTMENT_ASSISTANT_CONFIG, default the Python
	// deployment path); LoadAssistant reads it, and a missing file is the defaults.
	AssistantConfigPath string
	AllowDropV2         bool // INVESTMENT_ASSISTANT_ALLOW_DROP_V2_TABLES == "1"
	Server              ServerConfig
}

// ServerConfig is the public entry point (gateway).
type ServerConfig struct {
	Host        string // HERMES_DASHBOARD_HOST
	Port        int    // IA_SERVER_PORT; HERMES_DASHBOARD_PORT belongs to the Python service and is not read
	User        string // HERMES_DASHBOARD_USER
	Password    string // SERVER_PWD, else HERMES_DASHBOARD_PASSWORD
	AllowPublic bool   // HERMES_DASHBOARD_ALLOW_PUBLIC is 1, true or yes
}

const (
	defaultHost           = "127.0.0.1"
	defaultPort           = 8790
	defaultUser           = "jianjustin"
	defaultMarketdataAddr = "127.0.0.1:8791"
	defaultPortfolioAddr  = "127.0.0.1:8793"
	defaultResearchAddr   = "127.0.0.1:8792"
	defaultAgentAddr      = "127.0.0.1:8794"
	defaultSchedulerAddr  = "127.0.0.1:8795"
)

// Load reads envFile (the repository's .env when empty; a missing file is not an error). A variable set in the
// process environment wins over the file, and the file is never written into the process environment.
func Load(envFile string) (Config, error) {
	// The repository root is only looked for when something needs it: the default .env, or a default for a directory
	// that was not given. A service started elsewhere (LaunchAgent, systemd) with explicit directories never needs it.
	var (
		root      string
		rootErr   error
		rootFound bool
	)
	repoRoot := func() (string, error) {
		if !rootFound {
			root, rootErr = RepoRoot()
			rootFound = true
		}
		return root, rootErr
	}
	if envFile == "" {
		if dir, err := repoRoot(); err == nil {
			envFile = filepath.Join(dir, ".env")
		} // no repository above the working directory: there is no .env to read
	}
	var file map[string]string
	if envFile != "" {
		content, err := os.ReadFile(envFile)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return Config{}, fmt.Errorf("read %s: %w", envFile, err)
		}
		file = parseDotenv(string(content), os.LookupEnv)
	}
	get := func(key string) string {
		if value, ok := os.LookupEnv(key); ok {
			return value
		}
		return file[key]
	}
	or := func(value, fallback string) string {
		if value == "" {
			return fallback
		}
		return value
	}
	// dirOr is the value of key, else a path under the repository root.
	dirOr := func(key string, elems ...string) (string, error) {
		if value := get(key); value != "" {
			return value, nil
		}
		dir, err := repoRoot()
		if err != nil {
			return "", fmt.Errorf("%s is not set and %w", key, err)
		}
		return filepath.Join(append([]string{dir}, elems...)...), nil
	}
	migrationsDir, err := dirOr("IA_MIGRATIONS_DIR", "backend", "migrations")
	if err != nil {
		return Config{}, err
	}
	staticDir, err := dirOr("IA_STATIC_DIR", "frontend", "dist")
	if err != nil {
		return Config{}, err
	}
	// The assistant configuration file is where Python looks: INVESTMENT_ASSISTANT_CONFIG, else the deployment path
	// (investment_assistant/runtime_paths.py). A file that does not exist is the defaults, so no repository root is needed.
	assistantPath := or(get("INVESTMENT_ASSISTANT_CONFIG"), defaultAssistantPath)

	port := defaultPort
	if raw := get("IA_SERVER_PORT"); raw != "" {
		port, err = strconv.Atoi(raw)
		if err != nil || port < 1 || port > 65535 {
			return Config{}, fmt.Errorf("IA_SERVER_PORT must be a port number, got %q", raw)
		}
	}
	allowPublic := false
	switch strings.ToLower(get("HERMES_DASHBOARD_ALLOW_PUBLIC")) {
	case "1", "true", "yes":
		allowPublic = true
	}

	return Config{
		DatabaseURL:         get("INVESTMENT_ASSISTANT_DATABASE_URL"),
		TestDatabaseURL:     get("INVESTMENT_ASSISTANT_TEST_DATABASE_URL"),
		MigrationsDir:       migrationsDir,
		StaticDir:           staticDir,
		PythonUpstream:      get("IA_PYTHON_UPSTREAM"),
		MarketdataAddr:      or(get("IA_MARKETDATA_ADDR"), defaultMarketdataAddr),
		PortfolioAddr:       or(get("IA_PORTFOLIO_ADDR"), defaultPortfolioAddr),
		ResearchAddr:        or(get("IA_RESEARCH_ADDR"), defaultResearchAddr),
		AgentAddr:           or(get("IA_AGENT_ADDR"), defaultAgentAddr),
		SchedulerAddr:       or(get("IA_SCHEDULER_ADDR"), defaultSchedulerAddr),
		AssistantConfigPath: assistantPath,
		AllowDropV2:         get("INVESTMENT_ASSISTANT_ALLOW_DROP_V2_TABLES") == "1",
		Server: ServerConfig{
			Host:        or(get("HERMES_DASHBOARD_HOST"), defaultHost),
			Port:        port,
			User:        or(get("HERMES_DASHBOARD_USER"), defaultUser),
			Password:    or(get("SERVER_PWD"), get("HERMES_DASHBOARD_PASSWORD")),
			AllowPublic: allowPublic,
		},
	}, nil
}

// RepoRoot is the first directory, from the working directory upwards, that holds backend/migrations/. That is true of
// the repository (a test runs in backend/internal/…) and of the container, where /app has backend/bin, backend/migrations,
// agent/ and config/ and no go.mod.
func RepoRoot() (string, error) {
	start, err := os.Getwd()
	if err != nil {
		return "", err
	}
	isDir := func(path string) bool {
		info, err := os.Stat(path)
		return err == nil && info.IsDir()
	}
	for dir := start; ; dir = filepath.Dir(dir) {
		if isDir(filepath.Join(dir, "backend", "migrations")) {
			return dir, nil
		}
		if filepath.Dir(dir) == dir {
			return "", fmt.Errorf("repository root (a directory with backend/migrations/) not found above %s", start)
		}
	}
}
