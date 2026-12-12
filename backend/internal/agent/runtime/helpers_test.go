package runtime

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
)

var fake struct {
	once sync.Once
	path string
	err  error
}

var fakeAgyBin struct {
	once sync.Once
	path string
	err  error
}

// repoRoot is the repository root: four directories above this package.
func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// fakePi builds testdata/fakepi once and returns a copy of it in its own directory, so that each test can put the
// "auth check" configuration next to its binary.
func fakePi(t *testing.T) string {
	t.Helper()
	fake.once.Do(func() {
		dir, err := os.MkdirTemp("", "fakepi")
		if err != nil {
			fake.err = err
			return
		}
		fake.path = filepath.Join(dir, "pi")
		if out, err := exec.Command("go", "build", "-o", fake.path, "./testdata/fakepi").CombinedOutput(); err != nil {
			fake.err = &exec.Error{Name: string(out), Err: err}
		}
	})
	if fake.err != nil {
		t.Fatal(fake.err)
	}
	data, err := os.ReadFile(fake.path)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "pi")
	if err := os.WriteFile(path, data, 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// fakeAgy builds testdata/fakeagy once and returns a copy of it in its own directory, so each test can put fake.json
// next to its binary.
func fakeAgy(t *testing.T) string {
	t.Helper()
	fakeAgyBin.once.Do(func() {
		dir, err := os.MkdirTemp("", "fakeagy")
		if err != nil {
			fakeAgyBin.err = err
			return
		}
		fakeAgyBin.path = filepath.Join(dir, "agy")
		if out, err := exec.Command("go", "build", "-o", fakeAgyBin.path, "./testdata/fakeagy").CombinedOutput(); err != nil {
			fakeAgyBin.err = &exec.Error{Name: string(out), Err: err}
		}
	})
	if fakeAgyBin.err != nil {
		t.Fatal(fakeAgyBin.err)
	}
	data, err := os.ReadFile(fakeAgyBin.path)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "agy")
	if err := os.WriteFile(path, data, 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeJSON(t *testing.T, path string, value any) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// piHome points INVESTMENT_ASSISTANT_PI_DIR at a temporary directory holding the fake's configuration.
func piHome(t *testing.T, config map[string]any) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("INVESTMENT_ASSISTANT_PI_DIR", dir)
	writeJSON(t, filepath.Join(dir, "fake.json"), config)
	return dir
}

// collect runs one turn and returns its events.
func collect(t *testing.T, ctx context.Context, r Runtime, in RunInput, seen func(Event)) ([]Event, error) {
	t.Helper()
	out := make(chan Event)
	done := make(chan error, 1)
	go func() {
		done <- r.Run(ctx, in, out)
		close(out)
	}()
	var events []Event
	for event := range out {
		events = append(events, event)
		if seen != nil {
			seen(event)
		}
	}
	return events, <-done
}

func kinds(events []Event) []string {
	out := []string{}
	for _, event := range events {
		out = append(out, event.Kind)
	}
	return out
}

func TestMain(m *testing.M) {
	code := m.Run()
	if fake.path != "" {
		_ = os.RemoveAll(filepath.Dir(fake.path))
	}
	if fakeAgyBin.path != "" {
		_ = os.RemoveAll(filepath.Dir(fakeAgyBin.path))
	}
	os.Exit(code)
}
