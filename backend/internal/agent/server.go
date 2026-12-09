// Package agent is the service that owns the conversations with the model: the briefs and chats pages, the runtime
// settings, the chat turns and the MCP tool surface. It listens on loopback only and has no authentication of its own:
// the gateway is the public entry.
package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/agent/handler"
	"github.com/boreasward/Bearing/backend/internal/agent/mcp"
	"github.com/boreasward/Bearing/backend/internal/agent/runtime"
	"github.com/boreasward/Bearing/backend/internal/agent/service"
	portfolioclient "github.com/boreasward/Bearing/backend/internal/clients/portfolio"
	researchclient "github.com/boreasward/Bearing/backend/internal/clients/research"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/platform/runlock"
)

// Deps is what the service is built from. Now and Assistant are read once per request.
type Deps struct {
	DB        *gorm.DB
	Now       func() time.Time
	Assistant func() (config.Assistant, error)
	PiDir     string // the dedicated Pi configuration directory

	Runtimes handler.RuntimeFactory // nil: the runtime the chat names
	Tools    runtime.ToolCaller     // what serves the tool calls of the fake runtime; nil: ToolCaller(d)
	Turns    *service.Turns         // nil: a registry of its own
	MCP      runtime.MCPInput       // the connection settings of the tool surface
	Playbook string                 // the path of agent/playbook.md
	// Knowledge is docs/knowledge of the repository, for get_concept.
	Knowledge string
}

// ToolCaller runs tools in this process through the dispatcher `agent mcp` serves, over the same database and the
// services d.MCP names.
func ToolCaller(d Deps) runtime.ToolCaller {
	surface := &mcp.Dispatcher{
		DB: d.DB, Portfolio: portfolioclient.New("http://"+d.MCP.PortfolioAddr, nil),
		Research: researchclient.New("http://"+d.MCP.ResearchAddr, nil), KnowledgeDir: d.Knowledge,
	}
	return func(ctx context.Context, env runtime.ToolEnv, tool string, args json.RawMessage) map[string]any {
		cfg, err := d.Assistant()
		if err != nil {
			return map[string]any{"ref": "call:0", "error": "unavailable"}
		}
		return surface.Call(ctx, mcp.ToolEnv{Session: env.Session, CutoffAt: env.CutoffAt, Mode: env.Mode,
			AgentSession: env.AgentSession, Cfg: cfg}, tool, args)
	}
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
	if d.Turns == nil {
		d.Turns = service.NewTurns()
	}
	if d.Tools == nil {
		d.Tools = ToolCaller(d)
	}
	if d.Runtimes == nil {
		d.Runtimes = func(spec runtime.Spec) (runtime.Runtime, error) { return runtime.Build(spec, d.Tools) }
	}
	h := &handler.Handler{DB: d.DB, Now: d.Now, Assistant: d.Assistant, PiDir: d.PiDir, Runtimes: d.Runtimes,
		Turns: d.Turns, MCP: d.MCP, Playbook: d.Playbook}

	engine.GET("/internal/healthz", func(c *gin.Context) {
		// the runtime directory this agent resolved: its pi.lock is the one the daily job's lease is checked against
		var base any
		if d.Assistant != nil {
			if cfg, err := d.Assistant(); err == nil {
				if resolved, err := runlock.RuntimeBase(cfg); err == nil {
					base = resolved
				}
			}
		}
		c.JSON(http.StatusOK, gin.H{"status": "ok", "runtime_base": base})
	})
	engine.GET("/api/briefs", h.Briefs)
	engine.GET("/api/briefs/latest", h.LatestBrief)
	engine.GET("/api/briefs/:session", h.Brief)
	engine.GET("/api/chats", h.Chats)
	engine.GET("/api/chats/:chat_id", h.Chat)
	engine.GET("/api/chats/:chat_id/calls", h.ToolCall)
	engine.GET("/api/settings", h.Settings)
	engine.GET("/api/settings/options", h.SettingsOptions)
	engine.POST("/api/chats", h.CreateChat)
	engine.POST("/api/chats/:chat_id/messages", h.PostMessage)
	engine.POST("/api/chats/:chat_id/cancel", h.CancelTurn)
	engine.PUT("/api/settings", h.PutSettings)
	engine.POST("/internal/brief/run", h.BriefRun)
	engine.GET("/internal/dbid", db.DBID(func() (*gorm.DB, error) { return d.DB, nil }))
	engine.NoRoute(func(c *gin.Context) { c.JSON(http.StatusNotFound, gin.H{"detail": "Not Found"}) })
	return engine
}
