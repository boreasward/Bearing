// Package portfolio is the service that owns the user's ledger and trade plans: the account, the ledger, plans, the
// retrospect and the today page. It listens on loopback only and has no authentication of its own: the gateway is the
// public entry.
package portfolio

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	researchclient "github.com/boreasward/Bearing/backend/internal/clients/research"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/portfolio/handler"
	"github.com/boreasward/Bearing/backend/internal/portfolio/service"
)

// Deps is what the service is built from. Now and Assistant are read once per request.
type Deps struct {
	DB        *gorm.DB
	Now       func() time.Time
	Assistant func() (config.Assistant, error)
	Research  researchclient.Client // the today page's signals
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
	h := &handler.Handler{DB: d.DB, Clock: service.Clock{Now: d.Now, Assistant: d.Assistant}, Research: d.Research}

	engine.GET("/internal/healthz", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok"}) })
	engine.GET("/api/account", h.Account)
	engine.GET("/api/ledger", h.Ledger)
	engine.GET("/api/plans", h.Plans)
	engine.GET("/api/plans/:plan_id", h.Plan)
	engine.GET("/api/retrospect", h.Retrospect)
	engine.GET("/api/today", h.Today)
	engine.POST("/api/trades", h.Trade())
	engine.POST("/api/cash-flows", h.CashFlow())
	engine.POST("/api/reconcile", h.Reconcile())
	engine.POST("/api/voids", h.Void())
	engine.POST("/api/plans/:plan_id/stop-order", h.StopOrder())
	engine.POST("/api/plans/:plan_id/raise-stop", h.RaiseStop())
	engine.POST("/api/plans/:plan_id/cancel", h.Cancel())
	engine.GET("/internal/plan-context", h.PlanContext)
	engine.GET("/internal/active-plans", h.ActivePlans)
	engine.GET("/internal/plans/:plan_id", h.PlanRow)
	engine.GET("/internal/plans/:plan_id/card", h.PlanCard)
	engine.POST("/internal/tools/:name", h.Tool)
	engine.POST("/internal/weekly", h.Weekly)
	engine.GET("/internal/dbid", db.DBID(func() (*gorm.DB, error) { return d.DB, nil }))
	engine.NoRoute(func(c *gin.Context) { c.JSON(http.StatusNotFound, gin.H{"detail": "Not Found"}) })
	return engine
}
