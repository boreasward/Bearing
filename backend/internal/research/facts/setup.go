package facts

import (
	"path/filepath"
	"time"

	"github.com/boreasward/Bearing/backend/internal/clients/marketdata"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/universe"
)

// Setup is the job as the configuration describes it, without its database: what ia facts run and the research
// service's POST /internal/facts/run share. The files are read on each call.
func Setup(cfg config.Config) (Job, error) {
	var out Job
	assistant, err := config.LoadAssistant(cfg.AssistantConfigPath)
	if err != nil {
		return out, err
	}
	credentials, err := config.LoadCredentials("")
	if err != nil {
		return out, err
	}
	briefs, err := config.BriefsDir(assistant, "")
	if err != nil {
		return out, err
	}
	root, err := config.RepoRoot()
	if err != nil {
		return out, err
	}
	return Job{Marketdata: marketdata.New("http://"+cfg.MarketdataAddr, nil), Config: assistant, BriefsDir: briefs,
		UniversePath:   filepath.Join(root, universe.DefaultPath),
		FREDConfigured: credentials.FREDAPIKey != "", Clock: func() time.Time { return time.Now().UTC() }}, nil
}
