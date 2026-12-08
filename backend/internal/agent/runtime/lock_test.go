package runtime

import (
	"bufio"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
)

// Review focus 2: what a dead session left in the file does not hold the lock.
func TestHolderIgnoresStaleFile(t *testing.T) {
	base := t.TempDir()
	if kind, held := Holder(base); held {
		t.Fatalf("no file: held by %q", kind)
	}
	if err := os.WriteFile(filepath.Join(base, "pi.lock"), []byte("brief"), 0o644); err != nil {
		t.Fatal(err)
	}
	if kind, held := Holder(base); held {
		t.Fatalf("stale file: held by %q", kind)
	}
}

func TestAcquireBusy(t *testing.T) {
	base := filepath.Join(t.TempDir(), "not", "yet")
	release, err := Acquire(base, "chat")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	var busy *Busy
	if _, err := Acquire(base, "chat"); !errors.As(err, &busy) || busy.Kind != "chat" {
		t.Fatalf("err = %v", err)
	}
	if kind, held := Holder(base); !held || kind != "chat" {
		t.Fatalf("holder %q %v", kind, held)
	}
	if err := os.Truncate(filepath.Join(base, "pi.lock"), 0); err != nil {
		t.Fatal(err)
	}
	if kind, held := Holder(base); !held || kind != "unknown" {
		t.Fatalf("empty file: holder %q %v", kind, held)
	}
	release()
	release() // releasing twice is harmless
	again, err := Acquire(base, "brief")
	if err != nil {
		t.Fatal(err)
	}
	defer again()
	if kind, _ := Holder(base); kind != "brief" {
		t.Fatalf("holder %q", kind)
	}
}

func testPython(t *testing.T) string {
	t.Helper()
	python := os.Getenv("IA_TEST_PYTHON")
	if python == "" {
		t.Skip("IA_TEST_PYTHON is not set: no Python interpreter to compare with")
	}
	return python
}

// pythonCommand runs code with the worktree's Python sources.
func pythonCommand(t *testing.T, python, code string, env ...string) *exec.Cmd {
	t.Helper()
	root := repoRoot(t)
	cmd := exec.Command(python, "-c", code)
	cmd.Dir = root
	cmd.Env = append([]string{"PYTHONPATH=" + root, "PYTHONDONTWRITEBYTECODE=1", "HOME=" + os.Getenv("HOME"),
		"INVESTMENT_ASSISTANT_DATABASE_URL="}, env...)
	cmd.Stderr = os.Stderr
	return cmd
}

func TestLockInteropWithPython(t *testing.T) {
	python := testPython(t)
	base := t.TempDir()
	env := []string{"INVESTMENT_ASSISTANT_RUNTIME_BASE=" + base,
		"INVESTMENT_ASSISTANT_CONFIG=" + filepath.Join(base, "absent.json")}

	// Python holds the brief lock
	holding := pythonCommand(t, python, `
import sys
from investment_assistant.config import load_config
from investment_assistant.runtime import lock
with lock.acquire('brief', cfg=load_config()):
    print('held', flush=True)
    sys.stdin.readline()
`, env...)
	in, err := holding.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := holding.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := holding.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holding.Process.Kill() }()
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "held\n" {
		t.Fatalf("python: %q %v", line, err)
	}
	if kind, held := Holder(base); !held || kind != "brief" {
		t.Fatalf("holder %q %v", kind, held)
	}
	var busy *Busy
	if _, err := Acquire(base, "chat"); !errors.As(err, &busy) {
		t.Fatalf("err = %v", err)
	}
	_, _ = io.WriteString(in, "\n")
	if err := holding.Wait(); err != nil {
		t.Fatal(err)
	}

	// Go holds the chat lock
	release, err := Acquire(base, "chat")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	asked, err := pythonCommand(t, python, `
from investment_assistant.api.routes.chats import _busy_code
from investment_assistant.config import load_config
from investment_assistant.runtime import lock
holder = lock.holder(load_config())
print(holder, _busy_code(holder))
try:
    with lock.acquire('brief', cfg=load_config()):
        print('acquired')
except lock.Busy:
    print('busy')
`, env...).Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Fields(string(asked)); strings.Join(got, " ") != "chat chat_running busy" {
		t.Fatalf("python says %q", got)
	}
}

func TestRuntimeBaseMatchesPython(t *testing.T) {
	python := testPython(t)
	given := t.TempDir()
	for name, c := range map[string]struct{ env, briefs string }{
		"default":            {},
		"runtime base":       {env: given},
		"relative base":      {env: "some/base"},
		"relative briefs":    {briefs: "rel/briefs"},
		"absolute briefs":    {env: given, briefs: filepath.Join(given, "mine", "briefs")},
		"briefs one segment": {briefs: "briefs"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "assistant.json")
			writeJSON(t, path, map[string]any{"v3": map[string]any{"briefs_dir": c.briefs}})
			t.Setenv("INVESTMENT_ASSISTANT_RUNTIME_BASE", c.env)
			if c.env == "" {
				os.Unsetenv("INVESTMENT_ASSISTANT_RUNTIME_BASE")
			}
			t.Setenv("INVESTMENT_ASSISTANT_CONFIG", path)
			cfg, err := config.LoadAssistant(path)
			if err != nil {
				t.Fatal(err)
			}
			got, err := RuntimeBase(cfg) // from this package's directory, below backend/
			if err != nil {
				t.Fatal(err)
			}
			env := []string{"INVESTMENT_ASSISTANT_CONFIG=" + path}
			if c.env != "" {
				env = append(env, "INVESTMENT_ASSISTANT_RUNTIME_BASE="+c.env)
			}
			want, err := pythonCommand(t, python, `
import os
from investment_assistant.config import load_config
from investment_assistant.runtime import lock
print(os.path.abspath(lock.runtime_base(load_config())))
`, env...).Output()
			if err != nil {
				t.Fatal(err)
			}
			if got != strings.TrimSpace(string(want)) {
				t.Errorf("Go %s, Python %s", got, want)
			}
		})
	}
}
