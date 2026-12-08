// Command gateway is the public entry point of the Go backend.
package main

import (
	"cmp"
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/boreasward/Bearing/backend/internal/gateway"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/httpserver"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load("")
	if err != nil {
		return err
	}
	host, err := gateway.ResolveBindHost(cfg.Server)
	if err != nil {
		return err
	}
	gin.SetMode(gin.ReleaseMode)
	handler, err := gateway.New(cfg)
	if err != nil {
		return err
	}
	addr := net.JoinHostPort(host, strconv.Itoa(cfg.Server.Port))
	// No write timeout: chat streams stay open for as long as the answer takes.
	srv := &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fmt.Fprintf(os.Stderr, "gateway listening on http://%s (python → %s, portfolio → %s, research → %s, agent → %s)\n",
		addr, cmp.Or(cfg.PythonUpstream, "无"), cfg.PortfolioAddr, cfg.ResearchAddr, cfg.AgentAddr)
	return httpserver.Run(ctx, srv, httpserver.Grace)
}
