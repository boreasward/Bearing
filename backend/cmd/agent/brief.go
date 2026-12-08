package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/boreasward/Bearing/backend/internal/agent"
	"github.com/boreasward/Bearing/backend/internal/agent/runtime"
	"github.com/boreasward/Bearing/backend/internal/agent/service"
	researchclient "github.com/boreasward/Bearing/backend/internal/clients/research"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
)

// runBriefCommand is `agent brief run --session YYYY-MM-DD`: the brief session in this process. It prints one JSON line,
// the result or {"error": …}, and exits 0 when the agenda is complete, 1 when it is not, 2 for bad arguments.
func runBriefCommand(ctx context.Context, args []string, out, errOut io.Writer) int {
	usage := func(format string, a ...any) int {
		fmt.Fprintf(errOut, "agent brief: "+format+"\n", a...)
		return 2
	}
	if len(args) == 0 || args[0] != "run" {
		return usage("usage: agent brief run --session YYYY-MM-DD")
	}
	flags := flag.NewFlagSet("agent brief run", flag.ContinueOnError)
	flags.SetOutput(errOut)
	session := flags.String("session", "", "交易日 YYYY-MM-DD")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() > 0 {
		return usage("unrecognized arguments: %v", flags.Args())
	}
	day, err := time.Parse(time.DateOnly, *session)
	if err != nil {
		return usage("--session 需为 YYYY-MM-DD：%q", *session)
	}

	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)
	fail := func(err error) int {
		reason := err.Error()
		var refused *pyapi.Error
		if errors.As(err, &refused) {
			reason = refused.Code
		} else {
			fmt.Fprintf(errOut, "agent brief: %v\n", err)
		}
		_ = encoder.Encode(map[string]string{"error": reason})
		return 1
	}
	host, closeDB, err := briefHost()
	if err != nil {
		return fail(err)
	}
	defer closeDB()
	defer runtime.KillAll()
	result, err := service.RunSelectedBrief(ctx, host, service.BriefRequest{Session: basis.DateOf(day)})
	if err != nil {
		return fail(err)
	}
	if err := encoder.Encode(result); err != nil {
		return fail(err)
	}
	if !result.Complete {
		return 1
	}
	return 0
}

// briefHost builds what the service would hold, from the same settings.
func briefHost() (service.BriefHost, func(), error) {
	none := service.BriefHost{}
	cfg, err := config.Load("")
	if err != nil {
		return none, nil, err
	}
	if cfg.DatabaseURL == "" {
		return none, nil, errors.New("INVESTMENT_ASSISTANT_DATABASE_URL is not set")
	}
	root, err := config.RepoRoot()
	if err != nil {
		return none, nil, fmt.Errorf("a brief session needs agent/ of the repository: %w", err)
	}
	conn, err := db.Open(cfg.DatabaseURL)
	if err != nil {
		return none, nil, fmt.Errorf("open the database: %w", err)
	}
	deps := agent.Deps{
		DB:        conn,
		Assistant: func() (config.Assistant, error) { return config.LoadAssistant(cfg.AssistantConfigPath) },
		MCP: runtime.MCPInput{DatabaseURL: cfg.DatabaseURL, ConfigPath: cfg.AssistantConfigPath,
			PortfolioAddr: cfg.PortfolioAddr, ResearchAddr: cfg.ResearchAddr, MarketdataAddr: cfg.MarketdataAddr},
		Knowledge: filepath.Join(root, "docs", "knowledge"),
	}
	tools := agent.ToolCaller(deps)
	host := service.BriefHost{
		DB: conn, Assistant: deps.Assistant, MCP: deps.MCP, AgentDir: filepath.Join(root, "agent"),
		Runtimes: func(spec runtime.Spec) (runtime.Runtime, error) { return runtime.Build(spec, tools) },
		Research: researchclient.New("http://"+cfg.ResearchAddr, nil),
	}
	return host, func() {
		if pool, err := conn.DB(); err == nil {
			_ = pool.Close()
		}
	}, nil
}
