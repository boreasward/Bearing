// Package research is the service behind the pages that study the market: the watchlist, the signal scores, the market
// snapshot, the run history and the backtest results; it also runs the agent's market and watchlist tools. Its pages only
// read. It listens on loopback and has no authentication of its own: the gateway is the public entry.
package research

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/clients/marketdata"
	portfolioclient "github.com/boreasward/Bearing/backend/internal/clients/portfolio"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/research/handler"
	"github.com/boreasward/Bearing/backend/internal/research/view"
)

// Deps is what the service is built from. Now and Assistant are read once per request.
type Deps struct {
	DB        *gorm.DB
	Now       func() time.Time
	Assistant func() (config.Assistant, error)
	Portfolio portfolioclient.Client
	// Marketdata fetches data for the ensure_data tool.
	Marketdata marketdata.Client
}

// New builds the engine.
func New(d Deps) *gin.Engine {
	engine := gin.New()
	engine.RedirectTrailingSlash = false
	engine.RedirectFixedPath = false
	engine.Use(gin.CustomRecovery(func(c *gin.Context, _ any) {
		pyapi.Fail(c, pyapi.Internal)
		c.Abort()
	}))
	h := &handler.Handler{DB: d.DB, Clock: view.Clock{Now: d.Now, Assistant: d.Assistant}, Portfolio: d.Portfolio,
		Marketdata: d.Marketdata}

	engine.GET("/internal/healthz", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok"}) })
	engine.GET("/api/watchlist", h.Watchlist)
	engine.GET("/api/watchlist/:ticker", h.WatchlistDetail)
	engine.GET("/api/signals/stats", h.SignalStats)
	engine.GET("/api/market", h.Market)
	engine.GET("/api/runs", h.Runs)
	engine.GET("/api/backtest", h.Backtest)
	engine.GET("/api/backtest/reference", h.BacktestReference)
	engine.GET("/api/backtest/history", h.BacktestHistory)
	engine.GET("/internal/signals/today", h.SignalsToday)
	engine.POST("/internal/tools/:name", h.Tool)
	engine.NoRoute(func(c *gin.Context) { c.JSON(http.StatusNotFound, gin.H{"detail": "Not Found"}) })
	return engine
}
