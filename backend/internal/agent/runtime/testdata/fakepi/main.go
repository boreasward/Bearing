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
	Exit   int             `json:"exit"`
	Auth   string          `json:"auth"` // the status "auth check" answers
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "sleep" {
		time.Sleep(time.Minute)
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
	if cfg.Call != nil {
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

// callTool starts the MCP server the session is configured with and calls one tool, as Pi would.
func callTool(cwd string, params json.RawMessage) string {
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
	server := file.Servers["ia"]
	cmd := exec.Command(server.Command, server.Args...)
	cmd.Dir, cmd.Stderr = server.Cwd, os.Stderr
	cmd.Stdin = strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":` + string(params) + "}\n")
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

func fail(err error) {
	fmt.Fprintln(os.Stderr, "fakepi:", err)
	os.Exit(70)
}
