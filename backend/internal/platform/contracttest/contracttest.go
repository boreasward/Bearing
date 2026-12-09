// Package contracttest is the test-side counterpart of scripts/contracts: it reads the HTTP snapshots and the golden
// files that the Python system exported, rebuilds the database they were taken on, and compares a Go response with a
// snapshot the way two JSON documents of the same meaning compare. It is imported by tests only.
package contracttest

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
)

// SeedNow is the moment the seed and the page clock of the Python export stand at (tests.seed_support.NOW). Services
// under test use it as their clock.
var SeedNow = time.Date(2026, 11, 5, 3, 30, 0, 0, time.UTC)

// Request is the request a snapshot was taken with.
type Request struct {
	Method string            `json:"method"`
	Path   string            `json:"path"`
	Query  map[string]string `json:"query"`
}

// Snap is one exported response: testdata/http/<Name>.
type Snap struct {
	Name    string
	Request Request         `json:"request"`
	Status  int             `json:"status"`
	Body    json.RawMessage `json:"body"`
}

// Target is the request URI the snapshot's request is made with (path and encoded query).
func (s Snap) Target() string {
	if len(s.Request.Query) == 0 {
		return s.Request.Path
	}
	values := url.Values{}
	for key, value := range s.Request.Query {
		values.Set(key, value)
	}
	return s.Request.Path + "?" + values.Encode()
}

// Root is the repository root (the directory with backend/migrations/ above the test's working directory).
func Root(t testing.TB) string {
	t.Helper()
	root, err := config.RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// Testdata is backend/testdata/<parts…> of the repository: the frozen answers and fixtures the tests read.
func Testdata(t testing.TB, parts ...string) string {
	t.Helper()
	return filepath.Join(append([]string{Root(t), "backend", "testdata"}, parts...)...)
}

// Snapshot reads testdata/http/<name>, e.g. "GET_plans.json" or "empty/GET_today.json".
func Snapshot(t testing.TB, name string) Snap {
	t.Helper()
	return readSnap(t, Testdata(t, "http", filepath.FromSlash(name)), name)
}

// Snapshots reads every testdata/http/<dir>/GET_*.json (dir is "" for the seeded set, "empty" for the empty database),
// sorted by name. The test fails when there are none.
func Snapshots(t testing.TB, dir string) []Snap {
	t.Helper()
	folder := Testdata(t, "http", dir)
	matches, err := filepath.Glob(filepath.Join(folder, "GET_*.json"))
	if err != nil || len(matches) == 0 {
		t.Fatalf("no snapshots in %s (%v)", folder, err)
	}
	sort.Strings(matches)
	snaps := make([]Snap, 0, len(matches))
	for _, match := range matches {
		snaps = append(snaps, readSnap(t, match, filepath.ToSlash(filepath.Join(dir, filepath.Base(match)))))
	}
	return snaps
}

func readSnap(t testing.TB, path, name string) Snap {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read snapshot %s: %v", name, err)
	}
	var snap Snap
	if err := json.Unmarshal(data, &snap); err != nil {
		t.Fatalf("parse snapshot %s: %v", name, err)
	}
	snap.Name = name
	return snap
}
