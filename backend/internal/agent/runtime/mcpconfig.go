package runtime

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/runlock"
)

// The per-run <workdir>/.pi/mcp.json (runtime/mcpconfig.py): one tool surface process per run, pinned to one trading
// session, one mode and one agent session. Pi starts it with its allow-listed environment, which holds no database
// URL, so the host writes what the process needs to a file only the owner can read, <workdir>/.pi/ia.env, and removes
// it when the run ends. The values are the ones this process runs with: the tools read and write the same database as
// the service (AC-52).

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
	Exposure string   `json:"exposure,omitempty"`
}

// WriteMCPConfig writes both files and returns the path of mcp.json and what removes the env file again. The user and
// password of a URL are written percent-encoded (db.Normalize); a value the env file still cannot carry unchanged
// refuses the session (env_file_unsafe: <name>) and writes nothing.
func WriteMCPConfig(workdir string, in MCPInput) (path string, cleanup func(), err error) {
	cleanup = func() {}
	workdir, err = filepath.Abs(workdir)
	if err != nil {
		return "", cleanup, err
	}
	configPath := in.ConfigPath
	if configPath != "" {
		if configPath, err = filepath.Abs(configPath); err != nil {
			return "", cleanup, err
		}
	}
	var env strings.Builder
	escape := strings.NewReplacer(`\`, `\\`, `'`, `\'`) // what dotenv undoes between single quotes
	for _, entry := range [][2]string{
		{"INVESTMENT_ASSISTANT_DATABASE_URL", db.Normalize(in.DatabaseURL)}, {"INVESTMENT_ASSISTANT_CONFIG", configPath},
		{"IA_PORTFOLIO_ADDR", in.PortfolioAddr}, {"IA_RESEARCH_ADDR", in.ResearchAddr},
		{"IA_MARKETDATA_ADDR", in.MarketdataAddr},
	} {
		// a line break would end the value; ${ } is expanded even between single quotes and has no escape
		if strings.ContainsAny(entry[1], "\r\n") || strings.Contains(entry[1], "${") {
			return "", cleanup, fmt.Errorf("env_file_unsafe: %s", entry[0])
		}
		fmt.Fprintf(&env, "%s='%s'\n", entry[0], escape.Replace(entry[1]))
	}

	executable, err := os.Executable()
	if err != nil {
		return "", cleanup, err
	}
	cwd, err := config.RepoRoot()
	if err != nil {
		cwd = workdir
	}
	dir := filepath.Join(workdir, ".pi")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", cleanup, err
	}
	envFile := filepath.Join(dir, envFileName)
	if err := writeFile(envFile, []byte(env.String()), 0o600); err != nil {
		return "", cleanup, err
	}
	remove := func() { _ = os.Remove(envFile) }
	args := []string{"mcp", "--session", in.Session.String(), "--mode", in.Mode, "--agent-session", in.AgentSession,
		"--env-file", envFile}
	var file mcpFile
	file.Servers.IA = mcpServer{Command: executable, Cwd: cwd, Exposure: "direct", Args: args}
	body, err := encodeMCPFile(file)
	if err != nil {
		remove()
		return "", cleanup, err
	}
	path = filepath.Join(dir, "mcp.json")
	if err := writeFile(path, body, 0o644); err != nil {
		remove()
		return "", cleanup, err
	}

	agentsDir := filepath.Join(workdir, ".agents")
	if err := os.MkdirAll(agentsDir, 0o755); err != nil {
		remove()
		return "", cleanup, err
	}
	var agyFile mcpFile
	agyFile.Servers.IA = mcpServer{Command: executable, Cwd: cwd, Args: args}
	agyBody, err := encodeMCPFile(agyFile)
	if err != nil {
		remove()
		return "", cleanup, err
	}
	if err := writeFile(filepath.Join(agentsDir, "mcp_config.json"), agyBody, 0o644); err != nil {
		remove()
		return "", cleanup, err
	}
	return path, remove, nil
}

func encodeMCPFile(file mcpFile) ([]byte, error) {
	var body bytes.Buffer
	encoder := json.NewEncoder(&body)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(file); err != nil {
		return nil, err
	}
	return body.Bytes(), nil
}

// envFileName is the file that holds the database address.
const envFileName = "ia.env"

// SweepEnvFiles removes the env files a killed process left under the runtime directory. While a session holds the
// lock its file may not have been read yet, so nothing is touched then.
func SweepEnvFiles(base string) error {
	if _, held := runlock.Holder(base); held {
		return nil
	}
	var failed error
	for _, workdirs := range []string{filepath.Join("chats", "*"), filepath.Join("briefs", "*", "attempt-*")} {
		found, err := filepath.Glob(filepath.Join(base, workdirs, ".pi", envFileName))
		if err != nil {
			return err
		}
		for _, path := range found {
			if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				failed = err
			}
		}
	}
	return failed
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
