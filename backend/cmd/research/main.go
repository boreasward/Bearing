// Command research runs the research service.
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

	"github.com/boreasward/Bearing/backend/internal/clients/marketdata"
	portfolioclient "github.com/boreasward/Bearing/backend/internal/clients/portfolio"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/httpserver"
	"github.com/boreasward/Bearing/backend/internal/research"
	"github.com/boreasward/Bearing/backend/internal/research/facts"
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
	if err := httpserver.RequireLoopback(cfg.ResearchAddr); err != nil {
		return fmt.Errorf("IA_RESEARCH_ADDR: %w", err)
	}
	if cfg.DatabaseURL == "" {
		return errors.New("INVESTMENT_ASSISTANT_DATABASE_URL is not set: the research service needs a database")
	}
	conn, err := db.Open(cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("open the database: %w", err)
	}
	engine := research.New(research.Deps{
		DB:        conn,
		Now:       time.Now,
		Assistant: func() (config.Assistant, error) { return config.LoadAssistant(cfg.AssistantConfigPath) },
		Portfolio: portfolioclient.New("http://"+cfg.PortfolioAddr, nil),
		// a collection takes minutes: no deadline but the request's
		Marketdata: marketdata.New("http://"+cfg.MarketdataAddr, nil),
		Facts:      func() (facts.Job, error) { return facts.Setup(cfg) },
	})
	srv := &http.Server{Addr: cfg.ResearchAddr, Handler: engine, ReadHeaderTimeout: 10 * time.Second}
	fmt.Fprintf(os.Stderr, "research listening on http://%s\n", cfg.ResearchAddr)
	return httpserver.Run(ctx, srv, httpserver.Grace)
}
