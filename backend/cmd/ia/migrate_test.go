package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
)

func TestRunMigrateNeedsDatabaseURL(t *testing.T) {
	var out bytes.Buffer
	err := runMigrate(config.Config{}, &out)
	if err == nil || err.Error() != "INVESTMENT_ASSISTANT_DATABASE_URL is required to run migrations" {
		t.Fatalf("err = %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("stdout = %q", out.String())
	}
}

func TestRunMigratePrintsTheSameShapeAsPython(t *testing.T) {
	url, _ := dbtest.SchemaURL(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "001_a.sql"), []byte("CREATE TABLE a(id int);"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{DatabaseURL: url, MigrationsDir: dir}
	for _, want := range []string{`{"applied":["001_a.sql"],"count":1}`, `{"applied":[],"count":0}`} {
		var out bytes.Buffer
		if err := runMigrate(cfg, &out); err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(out.String()); got != want {
			t.Fatalf("stdout = %s, want %s", got, want)
		}
		if !json.Valid(out.Bytes()) {
			t.Fatal("stdout is not JSON")
		}
	}
}

func TestRunMigrateRejectsMissingDirectory(t *testing.T) {
	url, _ := dbtest.SchemaURL(t)
	cfg := config.Config{DatabaseURL: url, MigrationsDir: filepath.Join(t.TempDir(), "absent")}
	if err := runMigrate(cfg, &bytes.Buffer{}); err == nil {
		t.Fatal("a missing migrations directory must not look like an up-to-date database")
	}
}

func TestRootCommandListsOnlyOperationalSubcommands(t *testing.T) {
	var names []string
	for _, command := range newRootCommand().Commands() {
		names = append(names, command.Name())
	}
	if !slices.Contains(names, "migrate") || slices.Contains(names, "completion") {
		t.Fatalf("subcommands = %v", names)
	}
	for _, name := range names {
		if name != "migrate" && name != "yahoo-compare" && name != "facts" && name != "collect-parity" && name != "shadow-run" &&
			name != "daily" {
			t.Fatalf("unexpected subcommand %q", name)
		}
	}
}
