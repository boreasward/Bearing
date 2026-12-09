package scripts_test

// deploy/cutover-lib.sh, the functions the cutover manual sources. Nothing here touches launchd: launchctl is a fake
// placed first on PATH that keeps its state in files and logs every call, and the "services" are httptest servers.
// Each case runs under bash and, when the machine has it, again under zsh.

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fakeLaunchctl keeps one file per loaded label in $FAKE_STATE. bootout removes the label FAKE_GONE_DELAY seconds
// later (print keeps succeeding until then); bootstrap fails for the labels in FAKE_FAIL_BOOTSTRAP.
const fakeLaunchctl = `#!/bin/bash
now() { perl -MTime::HiRes=time -e 'printf "%.3f", time'; }
echo "$(now) $*" >> "$FAKE_LOG"
uid="$(id -u)"
settle() { # a label whose removal time has come is gone
  local label="$1"
  if [ -f "$FAKE_STATE/$label.gone" ] && perl -e 'exit(!($ARGV[0] >= $ARGV[1]))' "$(now)" "$(cat "$FAKE_STATE/$label.gone")"; then
    rm -f "$FAKE_STATE/$label" "$FAKE_STATE/$label.gone"
  fi
}
case "$1" in
  print)
    label="${2##*/}"
    settle "$label"
    [ -f "$FAKE_STATE/$label" ] || exit 113
    case "$label" in
      *.daily) echo "state = not running" ;;
      *) echo "state = running" ;;
    esac
    ;;
  bootout)
    label="${2##*/}"
    settle "$label"
    [ -f "$FAKE_STATE/$label" ] || exit 113
    perl -MTime::HiRes=time -e 'printf "%.3f", time + $ARGV[0]' "${FAKE_GONE_DELAY:-0}" > "$FAKE_STATE/$label.gone"
    settle "$label"
    ;;
  bootstrap)
    [ "$2" = "gui/$uid" ] || exit 2
    label="$(basename "$3" .plist)"
    case ",${FAKE_FAIL_BOOTSTRAP:-}," in *",$label,"*) exit 5 ;; esac
    [ -f "$3" ] || exit 6
    echo loaded > "$FAKE_STATE/$label"
    ;;
  *) exit 64 ;;
esac
`

type shellEnv struct {
	t      *testing.T
	shell  string
	root   string
	bin    string
	state  string
	log    string
	agents string
	src    string
}

func shells() []string {
	out := []string{"bash"}
	if _, err := exec.LookPath("zsh"); err == nil {
		out = append(out, "zsh")
	}
	return out
}

func newShellEnv(t *testing.T, shell string) *shellEnv {
	t.Helper()
	root := t.TempDir()
	e := &shellEnv{t: t, shell: shell, root: root, bin: filepath.Join(root, "bin"), state: filepath.Join(root, "state"),
		log: filepath.Join(root, "calls.log"), agents: filepath.Join(root, "LaunchAgents"), src: filepath.Join(root, "src")}
	for _, dir := range []string{e.bin, e.state, e.agents, e.src} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(e.bin, "launchctl"), []byte(fakeLaunchctl), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.log, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return e
}

// label registers a loaded label with a plist both in the source directory and in $AGENTS.
func (e *shellEnv) label(name string, loaded bool) {
	e.t.Helper()
	for _, dir := range []string{e.src, e.agents} {
		if err := os.WriteFile(filepath.Join(dir, name+".plist"), []byte("<plist/>"), 0o600); err != nil {
			e.t.Fatal(err)
		}
	}
	if loaded {
		if err := os.WriteFile(filepath.Join(e.state, name), []byte("loaded"), 0o600); err != nil {
			e.t.Fatal(err)
		}
	}
}

func (e *shellEnv) run(extra []string, script string) (string, error, time.Duration) {
	e.t.Helper()
	lib := filepath.Join(repository(e.t), "deploy", "cutover-lib.sh")
	command := exec.Command(e.shell, "-c", fmt.Sprintf("source %q\n%s", lib, script))
	command.Env = append([]string{"PATH=" + e.bin + ":" + os.Getenv("PATH"), "HOME=" + e.root, "AGENTS=" + e.agents,
		"FAKE_STATE=" + e.state, "FAKE_LOG=" + e.log}, extra...)
	command.Dir = e.root
	start := time.Now()
	out, err := command.CombinedOutput()
	return string(out), err, time.Since(start)
}

func (e *shellEnv) calls() []string {
	e.t.Helper()
	data, err := os.ReadFile(e.log)
	if err != nil {
		e.t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func eachShell(t *testing.T, f func(t *testing.T, shell string)) {
	for _, shell := range shells() {
		t.Run(shell, func(t *testing.T) { f(t, shell) })
	}
}

// R5-D3 (AC-4): one failing bootstrap stops the loop; nothing after it, and the removal of the old worktree that
// the manual chains onto the loop with &&, happens.
func TestCutoverReinstallStopsAtFailure(t *testing.T) {
	eachShell(t, func(t *testing.T, shell string) {
		e := newShellEnv(t, shell)
		for _, name := range []string{"A", "B", "C"} {
			e.label(name, true)
		}
		removed := filepath.Join(e.root, "removed")
		out, err, _ := e.run([]string{"FAKE_FAIL_BOOTSTRAP=B"}, fmt.Sprintf("ia_reinstall %q A B C && touch %q", e.src, removed))
		if err == nil {
			t.Fatalf("a failing bootstrap did not stop the loop:\n%s", out)
		}
		if !strings.Contains(out, "停在 B") {
			t.Errorf("the output does not say where it stopped:\n%s", out)
		}
		for _, call := range e.calls() {
			if strings.HasSuffix(call, "/C") || strings.HasSuffix(call, "/C.plist") {
				t.Errorf("C was touched after B failed: %s", call)
			}
		}
		if _, err := os.Stat(removed); err == nil {
			t.Error("the command after the loop ran")
		}
		if _, err := os.Stat(filepath.Join(e.state, "A")); err != nil {
			t.Error("A was not reinstalled before the failure")
		}
	})
}

// R5-D3 (AC-4): bootstrap is only called once the label is gone.
func TestCutoverWaitsForGone(t *testing.T) {
	eachShell(t, func(t *testing.T, shell string) {
		e := newShellEnv(t, shell)
		e.label("A", true)
		out, err, _ := e.run([]string{"FAKE_GONE_DELAY=2"}, fmt.Sprintf("ia_reinstall %q A", e.src))
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		var bootout, bootstrap float64
		for _, call := range e.calls() {
			fields := strings.Fields(call)
			stamp, _ := strconv.ParseFloat(fields[0], 64)
			switch fields[1] {
			case "bootout":
				bootout = stamp
			case "bootstrap":
				bootstrap = stamp
			}
		}
		if bootout == 0 || bootstrap == 0 || bootstrap-bootout < 2 {
			t.Errorf("bootstrap came %.2fs after bootout, want at least 2s\n%s", bootstrap-bootout, strings.Join(e.calls(), "\n"))
		}
		if _, err := os.Stat(filepath.Join(e.state, "A")); err != nil {
			t.Error("A is not loaded at the end")
		}
	})
}

// The daily job is a calendar job: loaded is enough, it is not running between its days.
func TestCutoverInstallDailyOnlyLoaded(t *testing.T) {
	eachShell(t, func(t *testing.T, shell string) {
		e := newShellEnv(t, shell)
		e.label("local.investment-assistant.go.daily", false)
		e.label("local.investment-assistant.go.agent", false)
		out, err, _ := e.run(nil, fmt.Sprintf("ia_install %q local.investment-assistant.go.daily local.investment-assistant.go.agent && ia_check_loaded local.investment-assistant.go.daily", e.src))
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		// already loaded: only checked, no second bootstrap
		before := len(e.calls())
		if out, err, _ := e.run(nil, fmt.Sprintf("ia_install %q local.investment-assistant.go.daily", e.src)); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		for _, call := range e.calls()[before:] {
			if strings.Contains(call, "bootstrap") {
				t.Errorf("a loaded label was bootstrapped again: %s", call)
			}
		}
	})
}

func TestCutoverNeedsAgentsDir(t *testing.T) {
	eachShell(t, func(t *testing.T, shell string) {
		e := newShellEnv(t, shell)
		e.label("A", true)
		for _, call := range []string{"ia_remove A", "ia_install " + e.src + " A", "ia_reinstall " + e.src + " A"} {
			out, err, _ := e.run(nil, "unset AGENTS; "+call)
			if err == nil {
				t.Errorf("%s ran without AGENTS:\n%s", call, out)
			}
		}
		if len(e.calls()) != 1 || e.calls()[0] != "" {
			t.Errorf("launchctl was called: %v", e.calls())
		}
	})
}

// R5-D6 (AC-7): the check retries every second until the service answers 200.
func TestCutoverWaitReady(t *testing.T) {
	eachShell(t, func(t *testing.T, shell string) {
		t.Run("late", func(t *testing.T) {
			t.Parallel()
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			address := listener.Addr().String()
			listener.Close()
			go func() {
				time.Sleep(3 * time.Second)
				l, err := net.Listen("tcp", address)
				if err != nil {
					return
				}
				http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ok") }))
			}()
			e := newShellEnv(t, shell)
			out, err, took := e.run(nil, "ia_wait_ready http://"+address+"/ 30")
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if took < 2500*time.Millisecond || took > 5*time.Second {
				t.Errorf("took %v, want about 3s", took)
			}
		})
		t.Run("never", func(t *testing.T) {
			t.Parallel()
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			address := listener.Addr().String()
			listener.Close()
			e := newShellEnv(t, shell)
			out, err, took := e.run(nil, "ia_wait_ready http://"+address+"/ 30")
			if err == nil {
				t.Fatalf("a service that never listens passed:\n%s", out)
			}
			if took < 28*time.Second || took > 32*time.Second {
				t.Errorf("took %v, want 30s ± 2s", took)
			}
			if !strings.Contains(out, "没有就绪") || !strings.Contains(out, "回滚") {
				t.Errorf("the failure does not point to the rollback:\n%s", out)
			}
		})
		t.Run("not-200", func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
			defer server.Close()
			e := newShellEnv(t, shell)
			if out, err, _ := e.run(nil, "ia_wait_ready "+server.URL+" 2"); err == nil || !strings.Contains(out, "503") {
				t.Errorf("a 503 passed or is not reported: %v\n%s", err, out)
			}
		})
	})
}

// R5-D4 (AC-5): the status codes are compared before the bodies.
func TestCutoverCompare(t *testing.T) {
	serve := func(status int, body string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			fmt.Fprint(w, body)
		}))
	}
	eachShell(t, func(t *testing.T, shell string) {
		e := newShellEnv(t, shell)
		compare := func(py, goServer *httptest.Server) (string, error) {
			out, err, _ := e.run(nil, "ia_compare /api/x "+py.URL+" "+goServer.URL)
			py.Close()
			goServer.Close()
			return out, err
		}
		out, err := compare(serve(401, `{"error":"unauthorized"}`), serve(401, `{"error":"unauthorized"}`))
		if err == nil || !strings.Contains(out, "失败") || strings.Contains(out, "一致 ") {
			t.Errorf("two 401s with the same body were not a failure: %v\n%s", err, out)
		}
		out, err = compare(serve(200, `{"a":1}`), serve(500, `{"a":1}`))
		if err == nil || !strings.Contains(out, "失败") {
			t.Errorf("200 against 500 was not a failure: %v\n%s", err, out)
		}
		out, err = compare(serve(200, `{"b":[1,2],"cutoff_at":"2026-12-09","a":{"cutoff_at":"x","k":1}}`),
			serve(200, `{"a":{"k":1,"cutoff_at":"y"},"cutoff_at":"2026-12-10","b":[1,2]}`))
		if err != nil || !strings.Contains(out, "一致 /api/x") {
			t.Errorf("bodies that differ only in cutoff_at and key order: %v\n%s", err, out)
		}
		out, err = compare(serve(200, `{"a":1}`), serve(200, `{"a":2}`))
		if err == nil || !strings.Contains(out, "不一致") {
			t.Errorf("different bodies matched: %v\n%s", err, out)
		}
		out, err = compare(serve(200, `not json`), serve(200, `not json`))
		if err == nil || !strings.Contains(out, "失败") {
			t.Errorf("a body that is not JSON passed: %v\n%s", err, out)
		}
	})
}

// R5-D2 (AC-3): the worktree must be exactly at the accepted commit, otherwise nothing is merged.
func TestCutoverAcceptedSha(t *testing.T) {
	eachShell(t, func(t *testing.T, shell string) {
		e := newShellEnv(t, shell)
		main := filepath.Join(e.root, "main")
		git := func(dir string, args ...string) string {
			t.Helper()
			command := exec.Command("git", append([]string{"-C", dir}, args...)...)
			command.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid",
				"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid", "GIT_CONFIG_GLOBAL=/dev/null")
			out, err := command.CombinedOutput()
			if err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
			return strings.TrimSpace(string(out))
		}
		if err := os.MkdirAll(main, 0o700); err != nil {
			t.Fatal(err)
		}
		git(main, "init", "-q", "-b", "main")
		git(main, "commit", "-q", "--allow-empty", "-m", "first")
		first := git(main, "rev-parse", "HEAD")
		git(main, "checkout", "-q", "-b", "feature")
		git(main, "commit", "-q", "--allow-empty", "-m", "second")
		second := git(main, "rev-parse", "HEAD")
		git(main, "checkout", "-q", "main")
		goTree := filepath.Join(e.root, "go")
		git(main, "worktree", "add", "-q", "--detach", goTree, first)

		out, err, _ := e.run(nil, fmt.Sprintf("ia_check_accepted %q %s && git -C %q merge --ff-only %s", goTree, second, main, second))
		if err == nil {
			t.Fatalf("a worktree that is not at the accepted commit passed:\n%s", out)
		}
		if !strings.Contains(out, first) || !strings.Contains(out, second) {
			t.Errorf("the refusal does not name both commits:\n%s", out)
		}
		if got := git(main, "rev-parse", "main"); got != first {
			t.Errorf("main moved to %s", got)
		}
		if out, err, _ := e.run(nil, fmt.Sprintf("ia_check_accepted %q %s", goTree, first)); err != nil {
			t.Errorf("the accepted commit was refused: %v\n%s", err, out)
		}
		if out, err, _ := e.run(nil, fmt.Sprintf("ia_check_accepted %q deadbeef", goTree)); err == nil {
			t.Errorf("an unknown commit passed:\n%s", out)
		}
		if err := os.WriteFile(filepath.Join(goTree, "edited.txt"), []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err, _ := e.run(nil, fmt.Sprintf("ia_check_accepted %q %s", goTree, first)); err != nil {
			t.Errorf("an untracked file refused the accepted commit: %v\n%s", err, out)
		}
		git(goTree, "add", "edited.txt")
		out, err, _ = e.run(nil, fmt.Sprintf("ia_check_accepted %q %s", goTree, first))
		if err == nil {
			t.Errorf("a worktree with uncommitted tracked changes passed:\n%s", out)
		}
		if !strings.Contains(out, "未提交的改动") || !strings.Contains(out, "edited.txt") {
			t.Errorf("the refusal does not say what is uncommitted:\n%s", out)
		}
	})
}
