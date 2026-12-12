// Command agent runs the agent service; `agent mcp` is its tool surface over stdio and `agent brief run` runs the brief
// session of one trading day.
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/boreasward/Bearing/backend/internal/agent"
	"github.com/boreasward/Bearing/backend/internal/agent/runtime"
	"github.com/boreasward/Bearing/backend/internal/agent/service"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/httpserver"
	"github.com/boreasward/Bearing/backend/internal/platform/runlock"
)

// piVariables are what the agent runtimes (Pi and agy) inherit from the repository's .env.
func piVariables(key string) bool {
	return key == "INVESTMENT_ASSISTANT_PI_BIN" || key == "INVESTMENT_ASSISTANT_PI_DIR" ||
		key == "INVESTMENT_ASSISTANT_AGY_BIN" || key == "INVESTMENT_ASSISTANT_AGY_HOME" ||
		strings.Contains(strings.ToLower(key), "proxy")
}

// stopSignals end a process of this command in an orderly way: the terminal's, the supervisor's and a hang-up.
var stopSignals = []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}

// `agent pi-guard` is dispatched by the runtime package before main runs (internal/agent/runtime/guard.go).
func main() {
	// the tool surface Pi starts: it takes nothing from the repository's .env
	if len(os.Args) > 1 && os.Args[1] == "mcp" {
		// told to stop, it finishes the call in flight first; Pi being gone must not end it while it writes either
		signal.Ignore(syscall.SIGPIPE)
		ctx, stop := signal.NotifyContext(context.Background(), stopSignals...)
		code := runMCP(ctx, os.Args[2:], os.Stdin, os.Stdout, os.Stderr)
		stop()
		os.Exit(code)
	}
	if root, err := config.RepoRoot(); err == nil {
		if err := config.AdoptEnvFile(filepath.Join(root, ".env"), piVariables); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	if len(os.Args) > 1 && os.Args[1] == "brief" {
		ctx, stop := signal.NotifyContext(context.Background(), stopSignals...)
		code := runBriefCommand(ctx, os.Args[2:], os.Stdout, os.Stderr)
		stop()
		os.Exit(code)
	}
	cfg, err := config.Load("")
	if err == nil {
		ctx, stop := signal.NotifyContext(context.Background(), stopSignals...)
		defer stop()
		gin.SetMode(gin.ReleaseMode)
		err = run(ctx, cfg)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cfg config.Config) error {
	if err := httpserver.RequireLoopback(cfg.AgentAddr); err != nil {
		return fmt.Errorf("IA_AGENT_ADDR: %w", err)
	}
	if cfg.DatabaseURL == "" {
		return errors.New("INVESTMENT_ASSISTANT_DATABASE_URL is not set: the agent service needs a database")
	}
	conn, err := db.Open(cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("open the database: %w", err)
	}
	root, err := config.RepoRoot()
	if err != nil {
		return fmt.Errorf("the agent service needs agent/playbook.md of the repository: %w", err)
	}
	sweepEnvFiles(cfg)
	turns := service.NewTurns()
	engine := agent.New(agent.Deps{
		DB:        conn,
		Now:       time.Now,
		Assistant: func() (config.Assistant, error) { return config.LoadAssistant(cfg.AssistantConfigPath) },
		PiDir:     runtime.DefaultPiDir(),
		Turns:     turns,
		MCP: runtime.MCPInput{DatabaseURL: cfg.DatabaseURL, ConfigPath: cfg.AssistantConfigPath,
			PortfolioAddr: cfg.PortfolioAddr, ResearchAddr: cfg.ResearchAddr, MarketdataAddr: cfg.MarketdataAddr},
		Playbook:  filepath.Join(root, "agent", "playbook.md"),
		Knowledge: filepath.Join(root, "docs", "knowledge"),
	})
	srv := &http.Server{Addr: cfg.AgentAddr, Handler: engine, ReadHeaderTimeout: 10 * time.Second}
	fmt.Fprintf(os.Stderr, "agent listening on http://%s\n", cfg.AgentAddr)
	// on SIGINT, SIGTERM or SIGHUP the running turns are cancelled (their streams end, their rows are written) and no Pi
	// process is left behind
	defer context.AfterFunc(ctx, turns.Shutdown)()
	err = httpserver.Run(ctx, srv, httpserver.Grace)
	turns.Shutdown()
	turns.Wait(500 * time.Millisecond)
	runtime.KillAll()
	return err
}

// sweepEnvFiles removes what a process that was killed mid-run left of the database address. It never stops the start.
func sweepEnvFiles(cfg config.Config) {
	assistant, err := config.LoadAssistant(cfg.AssistantConfigPath)
	if err != nil {
		return // the requests that need the configuration report it
	}
	base, err := runlock.RuntimeBase(assistant)
	if err == nil {
		err = runtime.SweepEnvFiles(base)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "agent: env files of earlier runs were not removed: %v\n", err)
	}
}
