// Command fakeagy stands in for the Antigravity CLI (agy) in tests: it never talks to a model.
// Configuration is read from $FAKE_AGY_CONFIG if set, otherwise fake.json next to the binary.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

type config struct {
	Record       string   `json:"record"`        // where argv, env, cwd, pid, grandchild, drainer are written
	Replay       string   `json:"replay"`        // NDJSON file printed on stdout
	Lines        []string `json:"lines"`         // inline NDJSON lines printed on stdout
	DelayMs      int      `json:"delay_ms"`      // optional delay between lines
	Hang         bool     `json:"hang"`          // stay alive after replaying
	Fork         bool     `json:"fork"`          // leave a grandchild holding stdout
	Drain        string   `json:"drain"`         // helper that waits for stdin EOF then writes this marker file
	Exit         int      `json:"exit"`          // exit code for prompt runs
	LoginExit    int      `json:"login_exit"`    // exit code for "login --status"
	LoginStdout  string   `json:"login_stdout"`  // stdout for "login --status"
	LoginStderr  string   `json:"login_stderr"`  // stderr for "login --status"
	ModelsExit   int      `json:"models_exit"`   // exit code for "models"
	ModelsStdout string   `json:"models_stdout"` // stdout for "models"
	ModelsStderr string   `json:"models_stderr"` // stderr for "models"
}

var held []io.Closer

func main() {
	if len(os.Args) > 1 && os.Args[1] == "sleep" {
		time.Sleep(time.Minute)
		return
	}
	if len(os.Args) > 2 && os.Args[1] == "drain" {
		_, _ = io.Copy(io.Discard, os.Stdin)
		time.Sleep(200 * time.Millisecond)
		if err := os.WriteFile(os.Args[2], []byte("drained"), 0o600); err != nil {
			fail(err)
		}
		return
	}

	var cfg config
	cfgPath := os.Getenv("FAKE_AGY_CONFIG")
	if cfgPath == "" {
		cfgPath = filepath.Join(filepath.Dir(os.Args[0]), "fake.json")
	}
	if data, err := os.ReadFile(cfgPath); err == nil {
		if err := json.Unmarshal(data, &cfg); err != nil {
			fail(err)
		}
	}

	cwd, _ := os.Getwd()
	rec := map[string]any{
		"argv": os.Args[1:],
		"env":  os.Environ(),
		"cwd":  cwd,
		"pid":  os.Getpid(),
	}
	save := func() {
		if cfg.Record == "" {
			return
		}
		data, _ := json.Marshal(rec)
		if err := os.WriteFile(cfg.Record+".tmp", data, 0o600); err != nil {
			fail(err)
		}
		if err := os.Rename(cfg.Record+".tmp", cfg.Record); err != nil {
			fail(err)
		}
	}

	if len(os.Args) > 1 && os.Args[1] == "login" {
		save()
		if cfg.LoginStdout != "" {
			_, _ = io.WriteString(os.Stdout, cfg.LoginStdout)
		}
		if cfg.LoginStderr != "" {
			_, _ = io.WriteString(os.Stderr, cfg.LoginStderr)
		}
		os.Exit(cfg.LoginExit)
	}
	if len(os.Args) > 1 && os.Args[1] == "models" {
		save()
		if cfg.ModelsStdout != "" {
			_, _ = io.WriteString(os.Stdout, cfg.ModelsStdout)
		}
		if cfg.ModelsStderr != "" {
			_, _ = io.WriteString(os.Stderr, cfg.ModelsStderr)
		}
		os.Exit(cfg.ModelsExit)
	}

	if cfg.Fork {
		child := exec.Command(os.Args[0], "sleep")
		child.Stdout = os.Stdout
		if err := child.Start(); err != nil {
			fail(err)
		}
		rec["grandchild"] = child.Process.Pid
	}
	if cfg.Drain != "" {
		child := exec.Command(os.Args[0], "drain", cfg.Drain)
		in, err := child.StdinPipe()
		if err != nil {
			fail(err)
		}
		held = append(held, in)
		if err := child.Start(); err != nil {
			fail(err)
		}
		rec["drainer"] = child.Process.Pid
	}
	save()

	if cfg.Replay != "" {
		file, err := os.Open(cfg.Replay)
		if err != nil {
			fail(err)
		}
		if _, err := io.Copy(os.Stdout, file); err != nil {
			fail(err)
		}
		_ = file.Close()
	}
	for _, line := range cfg.Lines {
		if cfg.DelayMs > 0 {
			time.Sleep(time.Duration(cfg.DelayMs) * time.Millisecond)
		}
		if _, err := fmt.Fprintln(os.Stdout, line); err != nil {
			fail(err)
		}
	}
	if cfg.Hang {
		time.Sleep(time.Minute)
	}
	os.Exit(cfg.Exit)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "fakeagy:", err)
	os.Exit(70)
}
