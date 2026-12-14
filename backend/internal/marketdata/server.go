// Package marketdata is the service that owns external data collection (Yahoo, SEC, FRED, Nasdaq, the stock
// universe) and the tables it fills.
package marketdata

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/boreasward/Bearing/backend/internal/marketdata/handler"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
)

// New builds the internal API. It has no authentication: it only ever listens on loopback.
func New(cfg config.Config, service handler.Service) *gin.Engine {
	engine := gin.New()
	engine.RedirectTrailingSlash = false
	engine.RedirectFixedPath = false
	engine.Use(gin.Recovery())
	engine.GET("/internal/healthz", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok"}) })
	// the same address the collection connects to, opened on the first question
	store := &database{url: cfg.DatabaseURL}
	engine.GET("/internal/dbid", db.DBID(store.open))
	handler.Register(engine, service)
	if foundation, ok := service.(handler.FoundationService); ok {
		handler.RegisterFoundation(engine, foundation)
	}
	engine.NoRoute(func(c *gin.Context) { c.JSON(http.StatusNotFound, gin.H{"error": "not found"}) })
	return engine
}
