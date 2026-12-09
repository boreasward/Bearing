// Command fakepi stands in for the Pi launcher in tests: it never talks to a model. What it does is read from
// $PI_CODING_AGENT_DIR/fake.json (for "auth check", which the host runs with its own environment, from fake.json next
// to the binary).
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type config struct {
	Replay string          `json:"replay"` // JSONL printed on stdout
	Record string          `json:"record"` // where argv, environment, cwd, pids and the tool reply go
	Hang   bool            `json:"hang"`   // stay alive after replaying
	Fork   bool            `json:"fork"`   // leave a grandchild holding stdout
	Call   json.RawMessage `json:"call"`   // {"name":…,"arguments":…}: call it through the server of .pi/mcp.json
	// CallAsync sends the call and does not wait for the answer: the tool is still running while Pi is.
	CallAsync bool `json:"call_async"`
	// Drain leaves a helper that, like the tool surface, lives until its stdin ends and then writes this file.
	Drain string `json:"drain"`
	Exit  int    `json:"exit"`
	Auth  string `json:"auth"` // the status "auth check" answers
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "sleep" {
		time.Sleep(time.Minute)
		return
	}
	if len(os.Args) > 2 && os.Args[1] == "drain" {
		_, _ = io.Copy(io.Discard, os.Stdin)
		time.Sleep(200 * time.Millisecond) // the call that was in flight
		if err := os.WriteFile(os.Args[2], []byte("drained"), 0o600); err != nil {
			fail(err)
		}
		return
	}
	var cfg config
	dir := os.Getenv("PI_CODING_AGENT_DIR")
	if len(os.Args) > 2 && os.Args[1] == "auth" && os.Args[2] == "check" {
		dir = filepath.Dir(os.Args[0])
	}
	if data, err := os.ReadFile(filepath.Join(dir, "fake.json")); err == nil {
		if err := json.Unmarshal(data, &cfg); err != nil {
			fail(err)
		}
	}
	cwd, _ := os.Getwd()
	record := map[string]any{"argv": os.Args[1:], "env": os.Environ(), "cwd": cwd, "pid": os.Getpid()}
	save := func() {
		if cfg.Record != "" {
			data, _ := json.Marshal(record)
			if err := os.WriteFile(cfg.Record+".tmp", data, 0o600); err != nil {
				fail(err)
			}
			if err := os.Rename(cfg.Record+".tmp", cfg.Record); err != nil {
				fail(err)
			}
		}
	}
	if len(os.Args) > 2 && os.Args[1] == "auth" {
		save()
		fmt.Printf(`{"status": %s}`+"\n", strconv.Quote(cfg.Auth))
		os.Exit(cfg.Exit)
	}
	if cfg.Fork {
		child := exec.Command(os.Args[0], "sleep")
		child.Stdout = os.Stdout
		if err := child.Start(); err != nil {
			fail(err)
		}
		record["grandchild"] = child.Process.Pid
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
		record["drainer"] = child.Process.Pid
	}
	if cfg.Call != nil && cfg.CallAsync {
		record["server"] = startCall(cwd, cfg.Call)
	} else if cfg.Call != nil {
		record["tool_reply"] = callTool(cwd, cfg.Call)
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
	}
	if cfg.Hang {
		time.Sleep(time.Minute)
	}
	os.Exit(cfg.Exit)
}

// held keeps the pipes to the helpers open for as long as this process lives.
var held []io.Closer

// server is the MCP server the session is configured with.
func server(cwd string) *exec.Cmd {
	data, err := os.ReadFile(filepath.Join(cwd, ".pi", "mcp.json"))
	if err != nil {
		fail(err)
	}
	var file struct {
		Servers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
			Cwd     string   `json:"cwd"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		fail(err)
	}
	configured := file.Servers["ia"]
	cmd := exec.Command(configured.Command, configured.Args...)
	cmd.Dir, cmd.Stderr = configured.Cwd, os.Stderr
	return cmd
}

func request(params json.RawMessage) string {
	return `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":` + string(params) + "}\n"
}

// callTool starts the MCP server and calls one tool, as Pi would.
func callTool(cwd string, params json.RawMessage) string {
	cmd := server(cwd)
	cmd.Stdin = strings.NewReader(request(params))
	out, err := cmd.StdoutPipe()
	if err != nil {
		fail(err)
	}
	if err := cmd.Start(); err != nil {
		fail(err)
	}
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		fail(fmt.Errorf("no reply from the tool server: %w", err))
	}
	_ = cmd.Wait()
	return line
}

// startCall sends the request and leaves the server running; its pid is returned.
func startCall(cwd string, params json.RawMessage) int {
	cmd := server(cwd)
	in, err := cmd.StdinPipe()
	if err != nil {
		fail(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		fail(err)
	}
	held = append(held, in, out)
	if err := cmd.Start(); err != nil {
		fail(err)
	}
	if _, err := io.WriteString(in, request(params)); err != nil {
		fail(err)
	}
	return cmd.Process.Pid
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "fakepi:", err)
	os.Exit(70)
}
