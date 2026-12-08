// Package agent is the service that owns the conversations with the model: the briefs and chats pages, the runtime
// settings, the chat turns and the MCP tool surface. It listens on loopback only and has no authentication of its own:
// the gateway is the public entry.
package agent

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/agent/handler"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
)

// Deps is what the service is built from. Now and Assistant are read once per request.
type Deps struct {
	DB        *gorm.DB
	Now       func() time.Time
	Assistant func() (config.Assistant, error)
	PiDir     string // the dedicated Pi configuration directory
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
	h := &handler.Handler{DB: d.DB, Now: d.Now, Assistant: d.Assistant, PiDir: d.PiDir}

	engine.GET("/internal/healthz", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok"}) })
	engine.GET("/api/briefs", h.Briefs)
	engine.GET("/api/briefs/latest", h.LatestBrief)
	engine.GET("/api/briefs/:session", h.Brief)
	engine.GET("/api/chats", h.Chats)
	engine.GET("/api/chats/:chat_id", h.Chat)
	engine.GET("/api/chats/:chat_id/calls", h.ToolCall)
	engine.GET("/api/settings", h.Settings)
	engine.GET("/api/settings/options", h.SettingsOptions)
	engine.NoRoute(func(c *gin.Context) { c.JSON(http.StatusNotFound, gin.H{"detail": "Not Found"}) })
	return engine
}
