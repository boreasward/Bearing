// Package runtime runs one agent conversation: the Pi launcher or the scripted fake, the lock they share, the runtime
// settings and the MCP configuration of a session.
package runtime

import (
	"encoding/json"
	"fmt"
	"os"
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
