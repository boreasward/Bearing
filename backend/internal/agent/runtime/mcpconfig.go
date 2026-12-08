package runtime

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
)

// The per-run <workdir>/.pi/mcp.json (runtime/mcpconfig.py): one tool surface process per run, pinned to one trading
// session, one mode and one agent session. Pi starts it with its allow-listed environment, which holds no database
// URL, so the host writes what the process needs to a file only the owner can read, <workdir>/.pi/ia.env. The values
// are the ones this process runs with: the tools read and write the same database as the service (AC-52).

// MCPInput is the session and the connection settings of the tool surface.
type MCPInput struct {
	Session      basis.Date
	Mode         string // brief | chat
	AgentSession string

	DatabaseURL, ConfigPath                     string
	PortfolioAddr, ResearchAddr, MarketdataAddr string
}

type mcpFile struct {
	Servers struct {
		IA mcpServer `json:"ia"`
	} `json:"mcpServers"`
}

type mcpServer struct {
	Command  string   `json:"command"`
	Args     []string `json:"args"`
	Cwd      string   `json:"cwd"`
	Exposure string   `json:"exposure"`
}

// WriteMCPConfig writes both files and returns the path of mcp.json. A value the env file cannot carry unchanged
// refuses the session (env_file_unsafe: <name>) and writes nothing.
func WriteMCPConfig(workdir string, in MCPInput) (string, error) {
	workdir, err := filepath.Abs(workdir)
	if err != nil {
		return "", err
	}
	configPath := in.ConfigPath
	if configPath != "" {
		if configPath, err = filepath.Abs(configPath); err != nil {
			return "", err
		}
	}
	var env strings.Builder
	for _, entry := range [][2]string{
		{"INVESTMENT_ASSISTANT_DATABASE_URL", in.DatabaseURL}, {"INVESTMENT_ASSISTANT_CONFIG", configPath},
		{"IA_PORTFOLIO_ADDR", in.PortfolioAddr}, {"IA_RESEARCH_ADDR", in.ResearchAddr},
		{"IA_MARKETDATA_ADDR", in.MarketdataAddr},
	} {
		// a quote or a line break would end the value; ${ } is expanded even between single quotes
		if strings.ContainsAny(entry[1], "'\r\n") || strings.Contains(entry[1], "${") {
			return "", fmt.Errorf("env_file_unsafe: %s", entry[0])
		}
		fmt.Fprintf(&env, "%s='%s'\n", entry[0], strings.ReplaceAll(entry[1], `\`, `\\`))
	}

	executable, err := os.Executable()
	if err != nil {
		return "", err
	}
	cwd, err := config.RepoRoot()
	if err != nil {
		cwd = workdir
	}
	dir := filepath.Join(workdir, ".pi")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	envFile := filepath.Join(dir, "ia.env")
	if err := writeFile(envFile, []byte(env.String()), 0o600); err != nil {
		return "", err
	}
	var file mcpFile
	file.Servers.IA = mcpServer{Command: executable, Cwd: cwd, Exposure: "direct", Args: []string{"mcp",
		"--session", in.Session.String(), "--mode", in.Mode, "--agent-session", in.AgentSession, "--env-file", envFile}}
	var body bytes.Buffer
	encoder := json.NewEncoder(&body)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(file); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "mcp.json")
	return path, writeFile(path, body.Bytes(), 0o644)
}

// writeFile replaces path in one step, with exactly this mode.
func writeFile(path string, data []byte, mode os.FileMode) error {
	temporary, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(temporary.Name())
	_, err = temporary.Write(data)
	if err == nil {
		err = temporary.Chmod(mode)
	}
	if closed := temporary.Close(); err == nil {
		err = closed
	}
	if err != nil {
		return err
	}
	return os.Rename(temporary.Name(), path)
}
