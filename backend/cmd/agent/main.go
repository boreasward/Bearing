// Command agent runs the agent service.
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/boreasward/Bearing/backend/internal/agent"
	"github.com/boreasward/Bearing/backend/internal/agent/runtime"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/httpserver"
)

func main() {
	cfg, err := config.Load("")
	if err == nil {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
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
	engine := agent.New(agent.Deps{
		DB:        conn,
		Now:       time.Now,
		Assistant: func() (config.Assistant, error) { return config.LoadAssistant(cfg.AssistantConfigPath) },
		PiDir:     runtime.DefaultPiDir(),
	})
	srv := &http.Server{Addr: cfg.AgentAddr, Handler: engine, ReadHeaderTimeout: 10 * time.Second}
	fmt.Fprintf(os.Stderr, "agent listening on http://%s\n", cfg.AgentAddr)
	return httpserver.Run(ctx, srv, httpserver.Grace)
}
