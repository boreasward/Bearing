package runtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

type wireEvent struct {
	Kind  string         `json:"kind"`
	Text  string         `json:"text"`
	Tool  string         `json:"tool"`
	Ref   string         `json:"ref"`
	Usage map[string]int `json:"usage"`
}

func wire(events []Event) []wireEvent {
	out := []wireEvent{}
	for _, e := range events {
		usage := e.Usage
		if usage == nil {
			usage = map[string]int{}
		}
		out = append(out, wireEvent{Kind: e.Kind, Text: e.Text, Tool: e.Tool, Ref: e.Ref, Usage: usage})
	}
	return out
}

func input(t *testing.T) RunInput {
	return RunInput{Prompt: "做今天的简报", Workdir: t.TempDir(), Timeout: 20 * time.Second,
		Spec: Spec{Runtime: "pi", Provider: "prov", Model: "mod"}}
}

func TestPiReplaysFixtures(t *testing.T) {
	root := repoRoot(t)
	data, err := os.ReadFile(filepath.Join(root, "backend", "testdata", "agent", "pi_events_expected.json"))
	if err != nil {
		t.Fatal(err)
	}
	var expected map[string][]wireEvent
	if err := json.Unmarshal(data, &expected); err != nil {
		t.Fatal(err)
	}
	if len(expected) != 5 {
		t.Fatalf("%d streams", len(expected))
	}
	binary := fakePi(t)
	for name, want := range expected {
		t.Run(filepath.Base(name), func(t *testing.T) {
			// the names in the frozen file are those of the Python repository, from before the move to backend/testdata
			moved := strings.NewReplacer("tests/fixtures/", "backend/testdata/fixtures/", "contracts/", "backend/testdata/").Replace(name)
			piHome(t, map[string]any{"replay": filepath.Join(root, moved)}) // exit status 0, whatever the stream says
			events, err := collect(t, context.Background(), NewPi(binary), input(t), nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := wire(events); !reflect.DeepEqual(got, want) {
				t.Errorf("got  %+v\nwant %+v", got, want)
			}
		})
	}
}

type record struct {
	Argv       []string `json:"argv"`
	Env        []string `json:"env"`
	Cwd        string   `json:"cwd"`
	Pid        int      `json:"pid"`
	Grandchild int      `json:"grandchild"`
}

func readRecord(t *testing.T, path string) record {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out record
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestPiArgvAndEnv(t *testing.T) {
	t.Setenv("INVESTMENT_ASSISTANT_DATABASE_URL", "postgresql://secret")
	t.Setenv("FRED_API_KEY", "secret-key")
	t.Setenv("https_proxy", "http://127.0.0.1:1")
	t.Setenv("NO_PROXY", "localhost")
	binary := fakePi(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	log := filepath.Join(t.TempDir(), "record.json")
	piDir := piHome(t, map[string]any{"record": log})

	in := input(t)
	if _, err := collect(t, context.Background(), NewPi(binary), in, nil); err != nil {
		t.Fatal(err)
	}
	common := []string{"--mode", "json", "--approve", "--no-extensions", "-e", "builtin:mcp", "--no-skills",
		"--no-prompt-templates", "--no-themes", "--no-context-files", "--tools", "mcp__ia__*", "--provider", "prov",
		"--model", "mod"}
	brief := readRecord(t, log)
	if want := append(slices.Clone(common), "--no-session", "--", "做今天的简报"); !slices.Equal(brief.Argv, want) {
		t.Errorf("brief argv %q", brief.Argv)
	}
	if want, _ := filepath.EvalSymlinks(in.Workdir); brief.Cwd != want && brief.Cwd != in.Workdir {
		t.Errorf("cwd %q", brief.Cwd)
	}
	env := map[string]string{}
	for _, entry := range brief.Env {
		name, value, _ := strings.Cut(entry, "=")
		env[name] = value
	}
	want := map[string]string{"HOME": home, "PI_CODING_AGENT_DIR": piDir, "PI_SKIP_VERSION_CHECK": "1",
		"PATH": home + "/.local/bin:/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin"}
	for _, entry := range os.Environ() {
		if name, value, _ := strings.Cut(entry, "="); strings.Contains(strings.ToLower(name), "proxy") {
			want[name] = value
		}
	}
	if _, added := env["PWD"]; added { // set by the exec package from Cmd.Dir; Python passes none
		if _, wanted := want["PWD"]; !wanted {
			t.Error("PWD was added to the environment")
		}
	}
	if !reflect.DeepEqual(env, want) {
		t.Errorf("env %v\nwant %v", env, want)
	}

	in.SessionID, in.EnvExtra = "chat-abc", map[string]string{"EXTRA": "1", "PATH": "/x"}
	if _, err := collect(t, context.Background(), NewPi(binary), in, nil); err != nil {
		t.Fatal(err)
	}
	chat := readRecord(t, log)
	wantArgv := append(slices.Clone(common), "--session-dir", filepath.Join(in.Workdir, "sessions"), "--session-id",
		"chat-abc", "--", "做今天的简报")
	if !slices.Equal(chat.Argv, wantArgv) {
		t.Errorf("chat argv %q", chat.Argv)
	}
	if !slices.Contains(chat.Env, "EXTRA=1") || !slices.Contains(chat.Env, "PATH=/x") {
		t.Errorf("env_extra is not applied last: %q", chat.Env)
	}
}

// gone waits for a process to disappear.
func gone(t *testing.T, pid int) {
	t.Helper()
	if pid == 0 {
		t.Fatal("no process id recorded")
	}
	for range 100 {
		if syscall.Kill(pid, 0) == syscall.ESRCH {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	t.Errorf("process %d is still alive", pid)
}

// helper waits until the stand-in's drain helper has seen its stdin end and finished: it was not killed with Pi.
func helper(t *testing.T, marker string) {
	t.Helper()
	for range 200 {
		if _, err := os.Stat(marker); err == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Error("the tool process did not finish what it was doing: it was killed with Pi, or never saw its stdin end")
}

// R4-A1: a cancel or a timeout kills Pi alone, as proc.kill() does in Python; what Pi started finds its pipe closed
// and finishes.
func TestPiTimeoutAndCancel(t *testing.T) {
	root := repoRoot(t)
	binary := fakePi(t)
	stream := filepath.Join(root, "backend", "testdata", "fixtures", "pi_events", "partial.jsonl")
	files := func(t *testing.T) (string, string) {
		dir := t.TempDir()
		return filepath.Join(dir, "record.json"), filepath.Join(dir, "drained")
	}

	t.Run("timeout", func(t *testing.T) {
		log, marker := files(t)
		piHome(t, map[string]any{"record": log, "replay": stream, "hang": true, "drain": marker})
		in := input(t)
		in.Timeout = time.Second
		events, err := collect(t, context.Background(), NewPi(binary), in, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(kinds(events), []string{"text", "error"}) || events[1].Text != "timeout" {
			t.Fatalf("%+v", events)
		}
		gone(t, readRecord(t, log).Pid)
		helper(t, marker)
	})

	t.Run("cancel", func(t *testing.T) {
		log, marker := files(t)
		piHome(t, map[string]any{"record": log, "replay": stream, "hang": true, "drain": marker})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		started := time.Now()
		events, err := collect(t, ctx, NewPi(binary), input(t), func(e Event) {
			if e.Kind == "text" {
				cancel()
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(kinds(events), []string{"text", "cancelled"}) || time.Since(started) > 10*time.Second {
			t.Fatalf("%+v after %s", events, time.Since(started))
		}
		gone(t, readRecord(t, log).Pid)
		helper(t, marker)
	})

	t.Run("a grandchild holding stdout ends the turn as a timeout and is left alone", func(t *testing.T) {
		log, _ := files(t)
		piHome(t, map[string]any{"record": log, "fork": true})
		in := input(t)
		in.Timeout = time.Second
		events, err := collect(t, context.Background(), NewPi(binary), in, nil)
		if err != nil {
			t.Fatal(err)
		}
		// the grandchild holds stdout open, so the stream never ends: Python reports a timeout too
		if !slices.Equal(kinds(events), []string{"error"}) {
			t.Fatalf("%+v", events)
		}
		grandchild := readRecord(t, log).Grandchild
		if err := syscall.Kill(grandchild, 0); err != nil {
			t.Errorf("the grandchild was killed: %v", err)
		}
		_ = syscall.Kill(grandchild, syscall.SIGKILL)
	})

	t.Run("kill all", func(t *testing.T) {
		log, marker := files(t)
		piHome(t, map[string]any{"record": log, "hang": true, "drain": marker})
		go func() {
			for range 500 {
				if _, err := os.Stat(log); err == nil {
					KillAll()
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
		}()
		started := time.Now()
		if _, err := collect(t, context.Background(), NewPi(binary), input(t), nil); err != nil {
			t.Fatal(err)
		}
		if time.Since(started) > 10*time.Second {
			t.Error("KillAll did not end the turn")
		}
		gone(t, readRecord(t, log).Pid)
		helper(t, marker)
	})
}

// R4-A7: whatever the question starts with, Pi reads it as the message, not as an option.
func TestPiPromptStartingWithDash(t *testing.T) {
	binary := fakePi(t)
	for _, prompt := range []string{"-3% 止损合理吗？", "--help", "--"} {
		log := filepath.Join(t.TempDir(), "record.json")
		piHome(t, map[string]any{"record": log})
		in := input(t)
		in.Prompt = prompt
		if _, err := collect(t, context.Background(), NewPi(binary), in, nil); err != nil {
			t.Fatal(err)
		}
		argv := readRecord(t, log).Argv
		if len(argv) < 2 || argv[len(argv)-1] != prompt || argv[len(argv)-2] != "--" {
			t.Errorf("%q arrived as %v", prompt, argv)
		}
	}
}

func TestPiThatCannotStart(t *testing.T) {
	absent := filepath.Join(t.TempDir(), "absent")
	events, err := collect(t, context.Background(), NewPi(absent), input(t), nil)
	if err == nil || err.Error() != "[Errno 2] No such file or directory: '"+absent+"'" || len(events) != 0 {
		t.Fatalf("events %v, err %v", events, err)
	}
}
