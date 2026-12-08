package runtime

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
	"github.com/boreasward/Bearing/backend/internal/platform/runlock"
)

func TestWriteMCPConfig(t *testing.T) {
	workdir := filepath.Join(t.TempDir(), "chats", "abc")
	in := MCPInput{
		Session: basis.DateOf(time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC)), Mode: "chat", AgentSession: "chat-abc-3",
		DatabaseURL: `postgresql://u:p$W0RD#\x\\@127.0.0.1:55433/db?a=1`, ConfigPath: "rel/assistant.json",
		PortfolioAddr: "127.0.0.1:8793", ResearchAddr: "127.0.0.1:8792", MarketdataAddr: "127.0.0.1:8791",
	}
	path, _, err := WriteMCPConfig(workdir, in)
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(workdir, ".pi", "mcp.json") {
		t.Fatalf("path %s", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]map[string]map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	envFile := filepath.Join(workdir, ".pi", "ia.env")
	want := map[string]any{
		"command": executable,
		"args": []any{"mcp", "--session", "2026-11-04", "--mode", "chat", "--agent-session", "chat-abc-3",
			"--env-file", envFile},
		"cwd":      repoRoot(t),
		"exposure": "direct",
	}
	if !reflect.DeepEqual(got["mcpServers"]["ia"], want) {
		t.Errorf("%v\nwant %v", got["mcpServers"]["ia"], want)
	}

	info, err := os.Stat(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", info.Mode())
	}
	read, err := config.ReadEnvFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	absolute, _ := filepath.Abs("rel/assistant.json")
	if !reflect.DeepEqual(read, map[string]string{
		"INVESTMENT_ASSISTANT_DATABASE_URL": db.Normalize(in.DatabaseURL), "INVESTMENT_ASSISTANT_CONFIG": absolute,
		"IA_PORTFOLIO_ADDR": "127.0.0.1:8793", "IA_RESEARCH_ADDR": "127.0.0.1:8792",
		"IA_MARKETDATA_ADDR": "127.0.0.1:8791",
	}) {
		t.Errorf("read back %v", read)
	}
	// a second turn rewrites both files and keeps the mode
	if err := os.Chmod(envFile, 0o644); err != nil {
		t.Fatal(err)
	}
	in.AgentSession = "chat-abc-5"
	if _, _, err := WriteMCPConfig(workdir, in); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(envFile); info.Mode().Perm() != 0o600 {
		t.Errorf("mode after rewrite %v", info.Mode())
	}
}

func TestWriteMCPConfigRefusesWhatTheFileCannotHold(t *testing.T) {
	for name, url := range map[string]string{
		"newline": "postgresql://h/db\nX=1", "return": "a\rb",
		"variable outside the userinfo": "postgresql://h/db?application_name=${HOME}",
		"variable in a keyword address": "host=h password=${HOME}",
	} {
		t.Run(name, func(t *testing.T) {
			workdir := t.TempDir()
			_, _, err := WriteMCPConfig(workdir, MCPInput{Mode: "chat", DatabaseURL: url})
			if err == nil || err.Error() != "env_file_unsafe: INVESTMENT_ASSISTANT_DATABASE_URL" {
				t.Fatalf("err = %v", err)
			}
			for _, file := range []string{"ia.env", "mcp.json"} {
				if _, err := os.Stat(filepath.Join(workdir, ".pi", file)); err == nil {
					t.Errorf("%s was written", file)
				}
			}
		})
	}
}

// AC-4: whatever the password holds, the tool surface reads the env file back to an address that connects to the same
// database as the one the host runs with.
func TestMCPConfigPasswordCharacters(t *testing.T) {
	address, schema := dbtest.SchemaURL(t)
	t.Setenv("HOME", t.TempDir()) // ${HOME} would show if it were expanded
	for _, password := range []string{`it's`, `a$b`, `a#b`, `${HOME}`, `100%`, `with space`, `q"uo\te`, `'';x='`} {
		typed := strings.Replace(address, "://test@", "://test:"+password+"@", 1)
		if typed == address {
			t.Fatalf("the test database address has changed shape: %s", address)
		}
		workdir := t.TempDir()
		_, cleanup, err := WriteMCPConfig(workdir, MCPInput{Mode: "chat", DatabaseURL: typed})
		if err != nil {
			t.Errorf("%q: %v", password, err)
			continue
		}
		read, err := config.ReadEnvFile(filepath.Join(workdir, ".pi", "ia.env"))
		if err != nil {
			t.Fatal(err)
		}
		got := read["INVESTMENT_ASSISTANT_DATABASE_URL"]
		if got != db.Normalize(typed) {
			t.Errorf("%q: read back %q", password, got)
			continue
		}
		conn, err := db.Open(got)
		if err != nil {
			t.Errorf("%q: %v", password, err)
			continue
		}
		var current string
		if err := conn.Raw("SELECT current_schema()").Scan(&current).Error; err != nil || current != schema {
			t.Errorf("%q: connected to %q, want %q (%v)", password, current, schema, err)
		}
		if pool, err := conn.DB(); err == nil {
			_ = pool.Close()
		}
		cleanup()
		if _, err := os.Stat(filepath.Join(workdir, ".pi", "ia.env")); !os.IsNotExist(err) {
			t.Errorf("%q: the env file stays after cleanup", password)
		}
	}
}

// A quote in a value that is not the userinfo is escaped as dotenv reads it.
func TestMCPConfigQuotesInOtherValues(t *testing.T) {
	workdir := t.TempDir()
	config_ := "/tmp/it's here\\/assistant.json"
	_, _, err := WriteMCPConfig(workdir, MCPInput{Mode: "chat", DatabaseURL: "host=h password='a b'", ConfigPath: config_})
	if err != nil {
		t.Fatal(err)
	}
	read, err := config.ReadEnvFile(filepath.Join(workdir, ".pi", "ia.env"))
	if err != nil {
		t.Fatal(err)
	}
	if read["INVESTMENT_ASSISTANT_DATABASE_URL"] != "host=h password='a b'" || read["INVESTMENT_ASSISTANT_CONFIG"] != config_ {
		t.Errorf("read back %v", read)
	}
}

// AC-45: the configuration Pi reads is the one investment_assistant/runtime/mcpconfig.py writes, with `agent mcp` in
// the place of `python -m investment_assistant.toolsurface`.
func TestMCPConfigMatchesPython(t *testing.T) {
	python := os.Getenv("IA_TEST_PYTHON")
	if python == "" {
		t.Skip("IA_TEST_PYTHON is not set: no Python interpreter to compare with")
	}
	root := repoRoot(t)
	ours, theirs := t.TempDir(), t.TempDir()
	path, _, err := WriteMCPConfig(ours, MCPInput{Session: basis.DateOf(time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC)),
		Mode: "brief", AgentSession: "brief-2026-11-04-1", DatabaseURL: "postgresql://h/db"})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(python, "-c", `
import sys
from datetime import date
from pathlib import Path
from investment_assistant.runtime import mcpconfig
work, root = Path(sys.argv[1]), Path(sys.argv[2])
mcpconfig.write(work, repo_root=root, session=date(2026, 11, 4), mode="brief", agent_session="brief-2026-11-04-1",
                env_file=Path(sys.argv[3]))
`, theirs, root, filepath.Join(ours, ".pi", "ia.env"))
	cmd.Dir, cmd.Stderr = root, os.Stderr
	cmd.Env = []string{"PYTHONPATH=" + root, "PYTHONDONTWRITEBYTECODE=1", "HOME=" + os.Getenv("HOME")}
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	read := func(path string) (servers map[string]map[string]any) {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var file struct {
			Servers map[string]map[string]any `json:"mcpServers"`
		}
		if err := json.Unmarshal(data, &file); err != nil {
			t.Fatal(err)
		}
		return file.Servers
	}
	goServers, pyServers := read(path), read(filepath.Join(theirs, ".pi", "mcp.json"))
	if len(goServers) != 1 || len(pyServers) != 1 || goServers["ia"] == nil || pyServers["ia"] == nil {
		t.Fatalf("servers %v / %v", goServers, pyServers)
	}
	goArgs, pyArgs := goServers["ia"]["args"].([]any), pyServers["ia"]["args"].([]any)
	if goArgs[0] != "mcp" || pyArgs[0] != "-m" || pyArgs[1] != "investment_assistant.toolsurface" ||
		!reflect.DeepEqual(goArgs[1:], pyArgs[2:]) {
		t.Errorf("args\n %v\n %v", goArgs, pyArgs)
	}
	for _, key := range []string{"cwd", "exposure"} {
		if goServers["ia"][key] != pyServers["ia"][key] {
			t.Errorf("%s: %v / %v", key, goServers["ia"][key], pyServers["ia"][key])
		}
	}
	if len(goServers["ia"]) != len(pyServers["ia"]) {
		t.Errorf("keys differ: %v / %v", goServers["ia"], pyServers["ia"])
	}
}

// What a killed process left behind is removed; other files of the working directories stay.
func TestSweepEnvFiles(t *testing.T) {
	base := t.TempDir()
	gone := []string{"chats/abc/.pi/ia.env", "briefs/2026-11-04/attempt-1/.pi/ia.env", "briefs/2026-11-04/attempt-12/.pi/ia.env"}
	kept := []string{"chats/abc/.pi/mcp.json", "briefs/2026-11-04.md", "pi.lock"}
	for _, name := range append(append([]string{}, gone...), kept...) {
		path := filepath.Join(base, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := SweepEnvFiles(base); err != nil {
		t.Fatal(err)
	}
	for _, name := range gone {
		if _, err := os.Stat(filepath.Join(base, name)); !os.IsNotExist(err) {
			t.Errorf("%s stays", name)
		}
	}
	for _, name := range kept {
		if _, err := os.Stat(filepath.Join(base, name)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// a held lock means a session may be about to read its file: nothing is touched
	path := filepath.Join(base, gone[0])
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	release, err := runlock.Acquire(base, "chat")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := SweepEnvFiles(base); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("swept under a held lock: %v", err)
	}
}
