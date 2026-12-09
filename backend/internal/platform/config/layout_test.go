package config_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
)

// chdir runs the rest of the test from dir.
func chdir(t *testing.T, dir string) {
	t.Helper()
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(previous) })
}

func mkdirs(t *testing.T, root string, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// resolved follows links (the temporary directory of a Mac is behind one), so that two spellings of a root compare.
func resolved(t *testing.T, path string) string {
	t.Helper()
	out, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Review focus 5: the root is the first directory above the working directory that has backend/migrations/, in the
// repository (tests run in backend/internal/…) and in the container (/app has no go.mod, only backend/bin,
// backend/migrations, agent/ and config/).
func TestRepoRootLayouts(t *testing.T) {
	t.Run("repository, from a test's directory", func(t *testing.T) {
		root := t.TempDir()
		mkdirs(t, root, "backend/migrations", "backend/internal/x")
		chdir(t, filepath.Join(root, "backend", "internal", "x"))
		got, err := config.RepoRoot()
		if err != nil || resolved(t, got) != resolved(t, root) {
			t.Errorf("%q %v, want %q", got, err, root)
		}
	})
	t.Run("container, from backend/bin", func(t *testing.T) {
		root := t.TempDir()
		mkdirs(t, root, "backend/bin", "backend/migrations", "agent", "config", "docs/knowledge")
		chdir(t, filepath.Join(root, "backend", "bin"))
		got, err := config.RepoRoot()
		if err != nil || resolved(t, got) != resolved(t, root) {
			t.Errorf("%q %v, want %q", got, err, root)
		}
		chdir(t, root)
		if got, err = config.RepoRoot(); err != nil || resolved(t, got) != resolved(t, root) {
			t.Errorf("from the root itself: %q %v", got, err)
		}
	})
	t.Run("the old layout is not a root", func(t *testing.T) {
		root := t.TempDir()
		mkdirs(t, root, "migrations", "backend/internal")
		chdir(t, filepath.Join(root, "backend", "internal"))
		_, err := config.RepoRoot()
		if err == nil || !strings.Contains(err.Error(), "backend/migrations") {
			t.Errorf("a root with only migrations/ was accepted or the error does not say what is looked for: %v", err)
		}
	})
	t.Run("the default migrations directory follows", func(t *testing.T) {
		root := t.TempDir()
		mkdirs(t, root, "backend/migrations", "frontend/dist")
		chdir(t, root)
		t.Setenv("IA_MIGRATIONS_DIR", "")
		t.Setenv("IA_STATIC_DIR", "")
		cfg, err := config.Load("")
		if err != nil || resolved(t, filepath.Dir(cfg.MigrationsDir)) != resolved(t, filepath.Join(root, "backend")) ||
			filepath.Base(cfg.MigrationsDir) != "migrations" {
			t.Errorf("%q %v", cfg.MigrationsDir, err)
		}
	})
}

// AC-21: what the Go code reads from the repository is there. The paths are those the packages resolve from RepoRoot:
// cmd/agent (agent/, docs/knowledge), marketdata/collect (config/sic_groups.json, config/sector_overrides.json),
// platform/universe (config/universes/nasdaq100.json), research/backtest (config/universes/backtest.json), and the
// migrations ia migrate reads.
func TestRepositoryLayout(t *testing.T) {
	root, err := config.RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"agent/playbook.md", "agent/instructions.md", "docs/knowledge/concepts",
		"config/sic_groups.json", "config/sector_overrides.json", "config/universes/nasdaq100.json",
		"config/universes/backtest.json", "backend/migrations"} {
		if _, err := os.Stat(filepath.Join(root, path)); err != nil {
			t.Errorf("%s: %v", path, err)
		}
	}
	entries, err := os.ReadDir(filepath.Join(root, "backend", "migrations"))
	if err != nil {
		t.Fatal(err)
	}
	var sql []string
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".sql") {
			t.Errorf("backend/migrations/%s is not a migration", entry.Name())
			continue
		}
		sql = append(sql, entry.Name())
	}
	if len(sql) != 41 {
		t.Fatalf("%d migrations, want 41 (001 – 041)", len(sql))
	}
	for i, name := range sql {
		if !strings.HasPrefix(name, fmt.Sprintf("%03d_", i+1)) {
			t.Errorf("migration %d is %s", i+1, name)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "migrations")); err == nil {
		t.Error("the migrations are still in the root's migrations/")
	}
}
