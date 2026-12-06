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

	"github.com/joho/godotenv"
)

// Config is everything the Go services and ia read. Nothing is validated here: a service without a database still
// starts; whoever needs DatabaseURL checks it.
type Config struct {
	DatabaseURL     string // INVESTMENT_ASSISTANT_DATABASE_URL
	TestDatabaseURL string // INVESTMENT_ASSISTANT_TEST_DATABASE_URL
	MigrationsDir   string // IA_MIGRATIONS_DIR, default <repo>/migrations
	StaticDir       string // IA_STATIC_DIR, default <repo>/frontend/dist
	PythonUpstream  string // IA_PYTHON_UPSTREAM
	MarketdataAddr  string // IA_MARKETDATA_ADDR
	AllowDropV2     bool   // INVESTMENT_ASSISTANT_ALLOW_DROP_V2_TABLES == "1"
	Server          ServerConfig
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
	defaultPythonUpstream = "http://127.0.0.1:8787"
	defaultMarketdataAddr = "127.0.0.1:8791"
)

// Load reads envFile (the repository's .env when empty; a missing file is not an error). A variable set in the
// process environment wins over the file, and the file is never written into the process environment.
func Load(envFile string) (Config, error) {
	root, err := RepoRoot()
	if err != nil {
		return Config{}, err
	}
	if envFile == "" {
		envFile = filepath.Join(root, ".env")
	}
	file, err := godotenv.Read(envFile)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Config{}, fmt.Errorf("read %s: %w", envFile, err)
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
		DatabaseURL:     get("INVESTMENT_ASSISTANT_DATABASE_URL"),
		TestDatabaseURL: get("INVESTMENT_ASSISTANT_TEST_DATABASE_URL"),
		MigrationsDir:   or(get("IA_MIGRATIONS_DIR"), filepath.Join(root, "migrations")),
		StaticDir:       or(get("IA_STATIC_DIR"), filepath.Join(root, "frontend", "dist")),
		PythonUpstream:  or(get("IA_PYTHON_UPSTREAM"), defaultPythonUpstream),
		MarketdataAddr:  or(get("IA_MARKETDATA_ADDR"), defaultMarketdataAddr),
		AllowDropV2:     get("INVESTMENT_ASSISTANT_ALLOW_DROP_V2_TABLES") == "1",
		Server: ServerConfig{
			Host:        or(get("HERMES_DASHBOARD_HOST"), defaultHost),
			Port:        port,
			User:        or(get("HERMES_DASHBOARD_USER"), defaultUser),
			Password:    or(get("SERVER_PWD"), get("HERMES_DASHBOARD_PASSWORD")),
			AllowPublic: allowPublic,
		},
	}, nil
}

// RepoRoot is the first directory, from the working directory upwards, that holds both migrations/ and backend/.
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
		if isDir(filepath.Join(dir, "migrations")) && isDir(filepath.Join(dir, "backend")) {
			return dir, nil
		}
		if filepath.Dir(dir) == dir {
			return "", fmt.Errorf("repository root (a directory with migrations/ and backend/) not found above %s", start)
		}
	}
}
