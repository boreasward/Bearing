// Command scheduler runs the scheduler service. The timers do not need it: they run ia daily run, the same job.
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

	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/httpserver"
	"github.com/boreasward/Bearing/backend/internal/platform/runlock"
	"github.com/boreasward/Bearing/backend/internal/scheduler"
	"github.com/boreasward/Bearing/backend/internal/scheduler/service"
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
	if err := httpserver.RequireLoopback(cfg.SchedulerAddr); err != nil {
		return fmt.Errorf("IA_SCHEDULER_ADDR: %w", err)
	}
	if cfg.DatabaseURL == "" {
		return errors.New("INVESTMENT_ASSISTANT_DATABASE_URL is not set: the scheduler service needs a database")
	}
	conn, err := db.Open(cfg.DatabaseURL)
	if err != nil {
		return errors.New("open the database: it cannot be reached") // never the address
	}
	engine := scheduler.New(scheduler.Deps{
		Context: ctx,
		RuntimeBase: func() (string, error) {
			assistant, err := config.LoadAssistant(cfg.AssistantConfigPath)
			if err != nil {
				return "", err
			}
			return runlock.RuntimeBase(assistant)
		},
		Run: func(ctx context.Context, o service.Options) (service.RunResult, error) {
			deps, err := service.Setup(cfg, os.Stderr)
			if err != nil {
				return service.RunResult{}, err
			}
			deps.DB = conn
			if now, ok, err := service.NowOverride(os.Stderr); err != nil {
				return service.RunResult{}, err
			} else if ok {
				o.Now = now
			}
			return service.RunDaily(ctx, deps, o)
		},
	})
	srv := &http.Server{Addr: cfg.SchedulerAddr, Handler: engine, ReadHeaderTimeout: 10 * time.Second}
	fmt.Fprintf(os.Stderr, "scheduler listening on http://%s\n", cfg.SchedulerAddr)
	return httpserver.Run(ctx, srv, httpserver.Grace)
}
