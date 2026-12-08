// Package runtime runs one agent conversation: the Pi launcher or the scripted fake, the lock they share, the runtime
// settings and the MCP configuration of a session.
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Names are the runtimes a user can pick.
var Names = []string{"pi", "fake"}

// DefaultPiDir is the dedicated Pi configuration directory: INVESTMENT_ASSISTANT_PI_DIR, else ~/.pi-ia.
func DefaultPiDir() string {
	return expandUser(envOr("INVESTMENT_ASSISTANT_PI_DIR", "~/.pi-ia"))
}

func envOr(key, fallback string) string {
	if value, set := os.LookupEnv(key); set {
		return value
	}
	return fallback
}

// expandUser replaces a leading "~" with the home directory.
func expandUser(path string) string {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return filepath.Join(home, strings.TrimPrefix(path, "~"))
}

// Choices is what GET /api/settings/options answers.
type Choices struct {
	Runtimes  []string            `json:"runtimes"`
	Providers []string            `json:"providers"`
	Models    map[string][]string `json:"models"`
}

// Options is what a user can pick: the providers known to the Pi directory (models.json and auth.json) and each
// provider's model ids from models.json. A file that cannot be read or understood counts as empty.
func Options(piDir string) Choices {
	models := modelsOf(filepath.Join(piDir, "models.json"))
	providers := []string{}
	for name := range models {
		providers = append(providers, name)
	}
	var auth map[string]json.RawMessage
	if data, err := os.ReadFile(filepath.Join(piDir, "auth.json")); err == nil && json.Unmarshal(data, &auth) == nil {
		for name := range auth {
			providers = append(providers, name)
		}
	}
	slices.Sort(providers)
	return Choices{Runtimes: slices.Clone(Names), Providers: slices.Compact(providers), Models: models}
}

// modelsOf reads {"providers": {name: {"models": [{"id": …}]}}}; one shape that is not understood empties the whole.
func modelsOf(path string) map[string][]string {
	empty := map[string][]string{}
	data, err := os.ReadFile(path)
	if err != nil {
		return empty
	}
	var file struct {
		Providers map[string]*struct {
			Models []map[string]any `json:"models"`
		} `json:"providers"`
	}
	if json.Unmarshal(data, &file) != nil {
		return empty
	}
	models := map[string][]string{}
	for name, provider := range file.Providers {
		models[name] = []string{}
		if provider == nil {
			continue
		}
		for _, entry := range provider.Models {
			switch id := entry["id"].(type) {
			case string:
				if id != "" {
					models[name] = append(models[name], id)
				}
			case float64:
				if id != 0 {
					models[name] = append(models[name], fmt.Sprint(id))
				}
			}
		}
	}
	return models
}

// Check says why spec cannot be saved; empty means it can. A provider of Pi that the dedicated directory does not know
// is asked about with "pi auth check", run with this process's own environment, as Python runs it.
func Check(ctx context.Context, spec Spec, piDir string) []string {
	var problems []string
	if !slices.Contains(Names, spec.Runtime) {
		problems = append(problems, unknownRuntime(spec.Runtime).Error())
	}
	if spec.Runtime != "pi" || slices.Contains(Options(piDir).Providers, spec.Provider) {
		return problems
	}
	binary := PiBinary()
	output, err := exec.CommandContext(ctx, binary, "auth", "check", "--provider", spec.Provider, "--json").Output()
	var exited *exec.ExitError
	if err != nil && !errors.As(err, &exited) { // it could not be started; an exit status does not matter
		return append(problems, "无法运行 pi auth check（"+osError(err, binary)+"）")
	}
	var answer struct {
		Status any `json:"status"`
	}
	if json.Unmarshal(output, &answer) != nil || answer.Status != "ready" {
		problems = append(problems, "提供方 "+spec.Provider+" 未登录也未定义（pi auth check 不是 ready）")
	}
	return problems
}

// osError words a failure to start a program as Python's OSError does.
func osError(err error, path string) string {
	switch {
	case errors.Is(err, fs.ErrNotExist) || errors.Is(err, exec.ErrNotFound):
		return "[Errno 2] No such file or directory: '" + path + "'"
	case errors.Is(err, fs.ErrPermission):
		return "[Errno 13] Permission denied: '" + path + "'"
	}
	return err.Error()
}

func unknownRuntime(name string) error {
	return fmt.Errorf("未知运行时：%s（可选 %s）", name, strings.Join(Names, "、"))
}

// Build is the implementation behind a runtime name; caller serves the tool calls of a scripted fake.
func Build(spec Spec, caller ToolCaller) (Runtime, error) {
	switch spec.Runtime {
	case "pi":
		return NewPi(""), nil
	case "fake":
		script, _ := ScriptFromEnv()
		return NewFake(script, caller), nil
	}
	return nil, unknownRuntime(spec.Runtime)
}
