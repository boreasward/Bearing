package main

// `ia shadow-run --legacy-root`: the Python drivers come from a checkout that still has Python (68e8a440), not from
// this repository, and a missing or incomplete one is refused before anything else happens.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// recorder is a stand-in for the Python interpreter: it records that it ran.
func recorder(t *testing.T) (script, marker string) {
	t.Helper()
	dir := t.TempDir()
	marker = filepath.Join(dir, "ran")
	script = filepath.Join(dir, "python")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho \"$@\" >> '"+marker+"'\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return script, marker
}

// fakeLegacy is a directory shaped like a checkout of 68e8a440: investment_assistant/ and the named driver scripts.
func fakeLegacy(t *testing.T, scripts ...string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "investment_assistant"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range scripts {
		path := filepath.Join(root, "scripts", "shadow", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("# stand-in\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func resolved(t *testing.T, path string) string {
	t.Helper()
	out, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// AC-33: without --legacy-root nothing starts: not the server check, not the credentials, not a process.
func TestShadowRunNeedsLegacyRoot(t *testing.T) {
	python, marker := recorder(t)
	t.Setenv("INVESTMENT_ASSISTANT_DATABASE_URL", "postgresql://nobody@db.invalid/real") // never read
	unsafe := "postgresql://real@127.0.0.1:5432/x"                                       // the server check would refuse it
	for name, args := range map[string][]string{
		"facts":  {"--dump", "x.dump", "--session", "2026-11-04"},
		"daily":  {"--daily", "--dump", "x.dump", "--session", "2026-11-06"},
		"seeded": {"--daily", "--seed"},
	} {
		code, stdout, stderr := runIA(t, append([]string{"shadow-run", "--server", unsafe, "--python", python}, args...)...)
		if code != 2 || stdout != "" {
			t.Errorf("%s: exit %d, stdout %q", name, code, stdout)
		}
		for _, want := range []string{"--legacy-root", "investment_assistant/", "68e8a440", "git worktree add --detach"} {
			if !strings.Contains(stderr, want) {
				t.Errorf("%s: the message lacks %q: %s", name, want, stderr)
			}
		}
		if strings.Contains(stderr, "拒绝使用这个数据库地址") {
			t.Errorf("%s: the server was checked before the legacy root: %s", name, stderr)
		}
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the Python stand-in was run")
	}
}

func TestShadowRunLegacyRootMissingPieces(t *testing.T) {
	absent := filepath.Join(t.TempDir(), "absent")
	if _, err := legacyRoot(absent, false, false); err == nil || !strings.Contains(err.Error(), absent) {
		t.Errorf("a directory that is not there: %v", err)
	}
	empty := t.TempDir()
	if _, err := legacyRoot(empty, false, false); err == nil || !strings.Contains(err.Error(), "investment_assistant/") ||
		!strings.Contains(err.Error(), resolved(t, empty)) {
		t.Errorf("no investment_assistant/: %v", err)
	}
	bare := fakeLegacy(t)
	for _, c := range []struct {
		name          string
		daily, seed   bool
		present       []string
		missing       string
		stillAccepted bool
	}{
		{name: "facts", missing: "scripts/shadow/py_facts.py"},
		{name: "daily", daily: true, missing: "scripts/shadow/py_daily.py"},
		{name: "seeded daily with no seed builder", daily: true, seed: true, present: []string{"py_daily.py"},
			missing: "scripts/shadow/build_input.py"},
		{name: "daily needs no seed builder", daily: true, present: []string{"py_daily.py"}, stillAccepted: true},
		{name: "facts needs no daily driver", present: []string{"py_facts.py"}, stillAccepted: true},
		{name: "seeded daily", daily: true, seed: true, present: []string{"py_daily.py", "build_input.py"}, stillAccepted: true},
	} {
		root := bare
		if len(c.present) > 0 {
			root = fakeLegacy(t, c.present...)
		}
		got, err := legacyRoot(root, c.daily, c.seed)
		switch {
		case c.stillAccepted && (err != nil || got != resolved(t, root)):
			t.Errorf("%s: %q %v", c.name, got, err)
		case !c.stillAccepted && (err == nil || !strings.Contains(err.Error(), "--legacy-root "+resolved(t, root)+" 里缺 "+c.missing)):
			t.Errorf("%s: %v", c.name, err)
		}
	}

	// the message and the answer carry the resolved absolute path: a relative one, one with a trailing slash, a link
	root := fakeLegacy(t, "py_facts.py")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	relative, err := filepath.Rel(cwd, root)
	if err != nil {
		t.Fatal(err)
	}
	for _, given := range []string{root + "/", link, relative} {
		got, err := legacyRoot(given, false, false)
		if err != nil || got != resolved(t, root) {
			t.Errorf("%q: %q %v", given, got, err)
		}
	}
	for _, given := range []string{root + "/", link, relative} {
		_, err := legacyRoot(given, true, false)
		if err == nil || !strings.Contains(err.Error(), "--legacy-root "+resolved(t, root)+" 里缺 scripts/shadow/py_daily.py") {
			t.Errorf("%q: %v", given, err)
		}
	}
}

// AC-35: the interpreter is run on the driver script in the legacy checkout, there, with that checkout on PYTHONPATH.
func TestShadowRunUsesLegacyScripts(t *testing.T) {
	root := fakeLegacy(t, "py_facts.py")
	note := filepath.Join(t.TempDir(), "note")
	script := "echo \"argv0=$0\" > '" + note + "'\necho \"pwd=$(pwd -P)\" >> '" + note + "'\necho \"pythonpath=$PYTHONPATH\" >> '" + note + "'\n" +
		"while [ $# -gt 0 ]; do [ \"$1\" = --out ] && out=\"$2\"; shift; done\necho '{}' > \"$out\"\n"
	if err := os.WriteFile(filepath.Join(root, "scripts", "shadow", "py_facts.py"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	side := shadowSide{name: "py", dir: t.TempDir()}
	plan := shadowPlan{legacyRoot: resolved(t, root), python: "/bin/sh", now: time.Date(2026, 11, 5, 14, 0, 0, 0, time.UTC)}
	if _, err := pythonShadow(context.Background(), plan, side); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(note)
	if err != nil {
		t.Fatal(err)
	}
	want := resolved(t, root)
	for _, line := range []string{"argv0=" + filepath.Join(want, "scripts", "shadow", "py_facts.py"), "pwd=" + want, "pythonpath=" + want} {
		if !strings.Contains(string(data), line+"\n") {
			t.Errorf("the stand-in recorded\n%s\nwant a line %q", data, line)
		}
	}
	// every driver goes through the one helper
	command := legacyCommand(context.Background(), plan, "build_input.py", "--offline")
	if got := command.Args[1]; got != filepath.Join(want, "scripts", "shadow", "build_input.py") || command.Dir != want {
		t.Errorf("%v in %s", command.Args, command.Dir)
	}
}

// AC-34: moving rollback.sql into the command changed no byte of it. The hash is that of
// `git show 68e8a440:scripts/shadow/rollback.sql`.
func TestShadowRollbackEmbedded(t *testing.T) {
	const want = "c72e7c5bfe1e84e814033e463228552a3a0575a7562c185717f3caef3a2c4068"
	sum := sha256.Sum256([]byte(rollbackSQL))
	if got := hex.EncodeToString(sum[:]); got != want {
		t.Errorf("shadow_rollback.sql hashes to %s, want %s", got, want)
	}
	if !strings.Contains(rollbackSQL, "\n-- 步骤：") {
		t.Error("no step in the embedded script")
	}
}
