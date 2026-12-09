// Package scheduler is the service that runs the daily job.
package scheduler

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/boreasward/Bearing/backend/internal/scheduler/handler"
	"github.com/boreasward/Bearing/backend/internal/scheduler/service"
)

// Deps are what the service needs.
type Deps struct {
	// Context ends when the service is told to stop.
	Context context.Context
	Now     func() time.Time
	// RuntimeBase resolves the runtime directory (the one with pi.lock) as this service would, for /internal/healthz;
	// nil, or an error, reports none.
	RuntimeBase func() (string, error)
	// Getenv reads the environment (os.Getenv when nil).
	Getenv func(string) string
	// Run is one daily run.
	Run func(ctx context.Context, o service.Options) (service.RunResult, error)
}

// New builds the internal API. It has no authentication: it only ever listens on loopback.
func New(d Deps) *gin.Engine {
	if d.Context == nil {
		d.Context = context.Background()
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	engine := gin.New()
	engine.RedirectTrailingSlash = false
	engine.RedirectFixedPath = false
	engine.Use(gin.Recovery())
	h := &handler.Handler{Context: d.Context, Now: d.Now, Run: d.Run, Getenv: d.Getenv}
	engine.GET("/internal/healthz", func(c *gin.Context) {
		var base any
		if d.RuntimeBase != nil {
			if resolved, err := d.RuntimeBase(); err == nil {
				base = resolved
			}
		}
		c.JSON(http.StatusOK, gin.H{"status": "ok", "runtime_base": base})
	})
	engine.POST("/internal/daily/run", h.Daily)
	engine.NoRoute(func(c *gin.Context) { c.JSON(http.StatusNotFound, gin.H{"error": "not found"}) })
	return engine
}
