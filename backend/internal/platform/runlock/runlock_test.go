package runlock

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
)

// Review focus 2 of phase 4: what a dead session left in the file does not hold the lock.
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
	if busy.Error() != "已有 chat 会话在运行" {
		t.Fatalf("message %q", busy.Error())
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

func TestLeaseExcludesOthers(t *testing.T) {
	base := filepath.Join(t.TempDir(), "base")
	lease, release, err := AcquireLease(base)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if len(lease.Token) != 64 {
		t.Fatalf("token %q is not 32 random bytes in hex", lease.Token)
	}
	var busy *Busy
	if _, err := Acquire(base, "chat"); !errors.As(err, &busy) {
		t.Fatalf("chat: err = %v", err)
	}
	if kind, held := Holder(base); !held || kind != "brief" {
		t.Fatalf("holder %q %v", kind, held)
	}
	if _, _, err := AcquireLease(base); !errors.As(err, &busy) || busy.Kind != "brief" {
		t.Fatalf("second lease: err = %v", err)
	}
	info, err := os.Stat(filepath.Join(base, "pi.lock.lease"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("lease file mode %v", info.Mode().Perm())
	}
}

func TestVerifyLease(t *testing.T) {
	base := t.TempDir()
	if VerifyLease(base, "") || VerifyLease(base, "anything") {
		t.Fatal("nothing was ever leased")
	}
	lease, release, err := AcquireLease(base)
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyLease(base, lease.Token) {
		t.Fatal("the right token is refused")
	}
	if !VerifyLease(base, lease.Token) {
		t.Fatal("verifying twice changes the answer")
	}
	wrong := "0" + lease.Token[1:]
	if wrong == lease.Token {
		wrong = "1" + lease.Token[1:]
	}
	for name, token := range map[string]string{"empty": "", "one digit off": wrong, "short": lease.Token[:10]} {
		if VerifyLease(base, token) {
			t.Fatalf("%s token accepted", name)
		}
	}
	if VerifyLease(t.TempDir(), lease.Token) {
		t.Fatal("the token of another runtime directory is accepted")
	}
	release()
	if VerifyLease(base, lease.Token) {
		t.Fatal("a released lease is accepted")
	}
	// someone else takes the lock without a lease: the old token stays refused
	other, err := Acquire(base, "brief")
	if err != nil {
		t.Fatal(err)
	}
	defer other()
	if VerifyLease(base, lease.Token) {
		t.Fatal("the old token is accepted under another holder")
	}
}

// TestHelperLease is not a test: it is the process TestLeaseStaleAfterHolderDies kills.
func TestHelperLease(t *testing.T) {
	base := os.Getenv("RUNLOCK_HELPER_BASE")
	if base == "" {
		t.Skip("helper process only")
	}
	lease, _, err := AcquireLease(base)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = os.Stdout.WriteString("token " + lease.Token + "\n")
	time.Sleep(time.Minute)
}

// Review focus 1: a lease whose holder was killed must not be honoured, even though the file is still there and
// another daily run (Python writes the same word) holds pi.lock.
func TestLeaseStaleAfterHolderDies(t *testing.T) {
	base := t.TempDir()
	helper := exec.Command(os.Args[0], "-test.run=^TestHelperLease$")
	helper.Env = append(os.Environ(), "RUNLOCK_HELPER_BASE="+base)
	out, err := helper.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := helper.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = helper.Process.Kill() }()
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	token, found := strings.CutPrefix(strings.TrimSpace(line), "token ")
	if !found {
		t.Fatalf("helper said %q", line)
	}
	if !VerifyLease(base, token) {
		t.Fatal("the live holder's token is refused")
	}
	if err := helper.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = helper.Wait()

	release, err := Acquire(base, "brief")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if data, err := os.ReadFile(filepath.Join(base, "pi.lock.lease")); err != nil || string(data) != token {
		t.Fatalf("the leftover lease file: %q %v", data, err)
	}
	if VerifyLease(base, token) {
		t.Fatal("a dead holder's token is accepted")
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

// repoRoot is four directories above this package.
func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	return root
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
	if _, _, err := AcquireLease(base); !errors.As(err, &busy) {
		t.Fatalf("lease: err = %v", err)
	}
	_, _ = io.WriteString(in, "\n")
	if err := holding.Wait(); err != nil {
		t.Fatal(err)
	}

	// Go holds the lease: Python sees a brief session
	_, release, err := AcquireLease(base)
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
    with lock.acquire('chat', cfg=load_config()):
        print('acquired')
except lock.Busy:
    print('busy')
`, env...).Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Fields(string(asked)); strings.Join(got, " ") != "brief brief_running busy" {
		t.Fatalf("python says %q", got)
	}
}

// AC-2: however the directory is written, both languages lock the same pi.lock and write to the same briefs
// directory.
func TestRuntimeBaseMatchesPython(t *testing.T) {
	given := t.TempDir()
	briefs := given + "/briefs"
	cases := map[string]struct{ env, briefs, base, dir string }{
		"trailing slash":      {briefs: briefs + "/", base: given, dir: briefs},
		"double slash":        {briefs: briefs + "//", base: given, dir: briefs},
		"slash dot":           {briefs: briefs + "/.", base: given, dir: briefs},
		"inner double slash":  {briefs: given + "//briefs", base: given, dir: briefs},
		"inner dot":           {briefs: given + "/./briefs", base: given, dir: briefs},
		"env trailing slash":  {env: given + "/", base: given, dir: briefs},
		"env slash dot":       {env: given + "/.", base: given, dir: briefs},
		"env double slash":    {env: given + "//", base: given, dir: briefs},
		"dot dot is kept":     {briefs: given + "/a/../briefs", base: given + "/a/..", dir: given + "/a/../briefs"},
		"relative trailing":   {briefs: "rel/briefs/", base: "rel", dir: "rel/briefs"},
		"relative env":        {env: "some/base/", base: "some/base", dir: "some/base/briefs"},
		"default":             {base: ".local/v3", dir: ".local/v3/briefs"},
		"briefs one segment":  {briefs: "briefs", base: ".", dir: "briefs"},
		"absolute with a env": {env: "/elsewhere", briefs: given + "/mine/briefs", base: given + "/mine", dir: given + "/mine/briefs"},
	}
	root := repoRoot(t)
	// wanted is a path as the table writes it, taken from the repository root when relative (without cleaning "..")
	wanted := func(path string) string {
		switch {
		case path == ".":
			return root
		case filepath.IsAbs(path):
			return path
		}
		return root + "/" + path
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "assistant.json")
			data, err := json.Marshal(map[string]any{"v3": map[string]any{"briefs_dir": c.briefs}})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("INVESTMENT_ASSISTANT_RUNTIME_BASE", c.env)
			if c.env == "" {
				os.Unsetenv("INVESTMENT_ASSISTANT_RUNTIME_BASE")
			}
			cfg, err := config.LoadAssistant(path)
			if err != nil {
				t.Fatal(err)
			}
			base, err := RuntimeBase(cfg) // from this package's directory, below backend/
			if err != nil {
				t.Fatal(err)
			}
			dir, err := config.BriefsDir(cfg, os.DevNull)
			if err != nil {
				t.Fatal(err)
			}
			if base != wanted(c.base) || dir != wanted(c.dir) {
				t.Errorf("base %s, briefs %s; want %s and %s", base, dir, wanted(c.base), wanted(c.dir))
			}

			python := os.Getenv("IA_TEST_PYTHON")
			if python == "" {
				return // the table above is what Python does; with an interpreter it is checked too
			}
			env := []string{"INVESTMENT_ASSISTANT_CONFIG=" + path}
			if c.env != "" {
				env = append(env, "INVESTMENT_ASSISTANT_RUNTIME_BASE="+c.env)
			}
			said, err := pythonCommand(t, python, `
from pathlib import Path
from investment_assistant.config import briefs_dir, load_config
from investment_assistant.runtime import lock
cfg = load_config()
print(Path.cwd() / lock.runtime_base(cfg))
print(Path.cwd() / briefs_dir(cfg))
`, env...).Output()
			if err != nil {
				t.Fatal(err)
			}
			if got := base + "\n" + dir + "\n"; got != string(said) {
				t.Errorf("Go:\n%sPython:\n%s", got, said)
			}
		})
	}
}
