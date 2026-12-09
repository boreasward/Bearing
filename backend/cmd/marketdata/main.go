// Command marketdata runs the market data service.
package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/boreasward/Bearing/backend/internal/marketdata"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/httpserver"
)

// adoptProxy takes the proxy variables of a dotenv file, where the Python collectors read them: Yahoo, Nasdaq and the
// SEC are reached through them, and the LaunchAgent carries none.
func adoptProxy(envFile string) error {
	return config.AdoptEnvFile(envFile, func(key string) bool { return strings.Contains(strings.ToLower(key), "proxy") })
}

func main() {
	var err error
	if root, found := config.RepoRoot(); found == nil {
		err = adoptProxy(filepath.Join(root, ".env"))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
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
	if err := httpserver.RequireLoopback(cfg.MarketdataAddr); err != nil {
		return fmt.Errorf("IA_MARKETDATA_ADDR: %w", err)
	}
	load := func() (config.Assistant, config.Credentials, error) {
		assistant, err := config.LoadAssistant("")
		if err != nil {
			return assistant, config.Credentials{}, err
		}
		credentials, err := config.LoadCredentials("")
		return assistant, credentials, err
	}
	if _, _, err := load(); err != nil { // a broken file stops the start, not only the first collection
		return err
	}
	service, closeSources, err := marketdata.NewService(cfg, load)
	if err != nil {
		return err
	}
	defer closeSources()
	srv := &http.Server{Addr: cfg.MarketdataAddr, Handler: marketdata.New(cfg, service), ReadHeaderTimeout: 10 * time.Second}
	fmt.Fprintf(os.Stderr, "marketdata listening on http://%s\n", cfg.MarketdataAddr)
	return httpserver.Run(ctx, srv, httpserver.Grace)
}
