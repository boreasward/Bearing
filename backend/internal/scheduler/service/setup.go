package service

import (
	"fmt"
	"io"
	"time"

	agentclient "github.com/boreasward/Bearing/backend/internal/clients/agent"
	portfolioclient "github.com/boreasward/Bearing/backend/internal/clients/portfolio"
	researchclient "github.com/boreasward/Bearing/backend/internal/clients/research"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/runlock"
	"github.com/boreasward/Bearing/backend/internal/scheduler/notify"
)

// TimeoutFromEnv reads IA_DAILY_TIMEOUT, the time limit of a run as a Go duration ("90m"); unset is 0, the default.
func TimeoutFromEnv(getenv func(string) string) (time.Duration, error) {
	value := getenv("IA_DAILY_TIMEOUT")
	if value == "" {
		return 0, nil
	}
	limit, err := time.ParseDuration(value)
	if err != nil || limit <= 0 {
		return 0, fmt.Errorf("IA_DAILY_TIMEOUT（每日任务总时限）要写成大于 0 的时长（例如 90m），现在是 %q", value)
	}
	return limit, nil
}

// Setup is the job as the configuration describes it, without its database: what ia daily run and the scheduler
// service share. The files are read on each call.
func Setup(cfg config.Config, log io.Writer) (Deps, error) {
	var out Deps
	assistant, err := config.LoadAssistant(cfg.AssistantConfigPath)
	if err != nil {
		return out, err
	}
	briefs, err := config.BriefsDir(assistant, "")
	if err != nil {
		return out, err
	}
	base, err := runlock.RuntimeBase(assistant)
	if err != nil {
		return out, err
	}
	sender, ok := SinkOverride(log)
	if !ok {
		variables, err := config.Variables("")
		if err != nil {
			return out, err
		}
		sender = notify.NewDiscord(notify.WebhooksFrom(assistant, variables), time.Sleep)
	}
	services := map[string]string{"research": "http://" + cfg.ResearchAddr, "portfolio": "http://" + cfg.PortfolioAddr,
		"agent": "http://" + cfg.AgentAddr, "marketdata": "http://" + cfg.MarketdataAddr}
	return Deps{Base: base, BriefsDir: briefs, Config: assistant, Services: services, Notify: sender, Log: log,
		Research:  researchclient.NewDaily(services["research"], nil),
		Portfolio: portfolioclient.NewDaily(services["portfolio"], nil),
		Agent:     agentclient.New(services["agent"], nil)}, nil
}
