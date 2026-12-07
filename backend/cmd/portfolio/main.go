// Command portfolio runs the portfolio service.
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

	researchclient "github.com/boreasward/Bearing/backend/internal/clients/research"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/httpserver"
	"github.com/boreasward/Bearing/backend/internal/portfolio"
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
	if err := httpserver.RequireLoopback(cfg.PortfolioAddr); err != nil {
		return fmt.Errorf("IA_PORTFOLIO_ADDR: %w", err)
	}
	if cfg.DatabaseURL == "" {
		return errors.New("INVESTMENT_ASSISTANT_DATABASE_URL is not set: the portfolio service needs a database")
	}
	conn, err := db.Open(cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("open the database: %w", err)
	}
	engine := portfolio.New(portfolio.Deps{
		DB:        conn,
		Now:       time.Now,
		Assistant: func() (config.Assistant, error) { return config.LoadAssistant(cfg.AssistantConfigPath) },
		Research:  researchclient.New("http://"+cfg.ResearchAddr, nil),
	})
	srv := &http.Server{Addr: cfg.PortfolioAddr, Handler: engine, ReadHeaderTimeout: 10 * time.Second}
	fmt.Fprintf(os.Stderr, "portfolio listening on http://%s\n", cfg.PortfolioAddr)
	return httpserver.Run(ctx, srv, httpserver.Grace)
}
