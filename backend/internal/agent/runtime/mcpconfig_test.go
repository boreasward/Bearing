package runtime

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
)

func TestWriteMCPConfig(t *testing.T) {
	workdir := filepath.Join(t.TempDir(), "chats", "abc")
	in := MCPInput{
		Session: basis.DateOf(time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC)), Mode: "chat", AgentSession: "chat-abc-3",
		DatabaseURL: `postgresql://u:p$W0RD#\x\\@127.0.0.1:55433/db?a=1`, ConfigPath: "rel/assistant.json",
		PortfolioAddr: "127.0.0.1:8793", ResearchAddr: "127.0.0.1:8792", MarketdataAddr: "127.0.0.1:8791",
	}
	path, err := WriteMCPConfig(workdir, in)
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
		"INVESTMENT_ASSISTANT_DATABASE_URL": in.DatabaseURL, "INVESTMENT_ASSISTANT_CONFIG": absolute,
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
	if _, err := WriteMCPConfig(workdir, in); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(envFile); info.Mode().Perm() != 0o600 {
		t.Errorf("mode after rewrite %v", info.Mode())
	}
}

func TestWriteMCPConfigRefusesWhatTheFileCannotHold(t *testing.T) {
	for name, url := range map[string]string{
		"quote": "postgresql://u:it's@h/db", "newline": "postgresql://h/db\nX=1", "return": "a\rb",
		"variable": "postgresql://u:${HOME}@h/db",
	} {
		t.Run(name, func(t *testing.T) {
			workdir := t.TempDir()
			_, err := WriteMCPConfig(workdir, MCPInput{Mode: "chat", DatabaseURL: url})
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
