// Package gateway is the only public entry point: it authenticates, hosts the built frontend and forwards /api/ to the
// service the route table names. It has no business handlers and never touches the database.
package gateway

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/url"

	"github.com/gin-gonic/gin"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/httpserver"
)

// New builds the gateway. GET /healthz needs no authentication; everything else goes, in order, through Basic Auth,
// the route table, the static files and the final 404.
func New(cfg config.Config) (*gin.Engine, error) {
	// without a Python upstream nothing is forwarded for what no rule names, least of all to the gateway's own port
	var python http.Handler = http.HandlerFunc(noUpstream)
	if cfg.PythonUpstream != "" {
		upstream, err := parseUpstream(cfg.PythonUpstream)
		if err != nil {
			return nil, fmt.Errorf("IA_PYTHON_UPSTREAM: %w", err)
		}
		python = httpserver.NewProxy(upstream)
	}
	proxies := map[Target]http.Handler{TargetPython: python}
	for target, addr := range map[Target]struct{ name, value string }{
		TargetPortfolio: {"IA_PORTFOLIO_ADDR", cfg.PortfolioAddr},
		TargetResearch:  {"IA_RESEARCH_ADDR", cfg.ResearchAddr},
		TargetAgent:     {"IA_AGENT_ADDR", cfg.AgentAddr},
	} {
		upstream, err := parseUpstream("http://" + addr.value)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", addr.name, err)
		}
		proxies[target] = httpserver.NewProxy(upstream)
	}
	for _, route := range Routes {
		if proxies[route.Target] == nil {
			return nil, fmt.Errorf("route %s %s names destination %q, which has no proxy",
				route.Method, route.Prefix+route.Pattern, route.Target)
		}
	}

	engine := gin.New()
	engine.RedirectTrailingSlash = false
	engine.RedirectFixedPath = false
	engine.HandleMethodNotAllowed = false
	engine.Use(recovery())
	engine.GET("/healthz", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok"}) })
	// Everything else is one NoRoute chain, so the route table is the only place destinations are decided and no gin
	// wildcard can conflict with it.
	engine.NoRoute(basicAuth(cfg.Server), func(c *gin.Context) {
		if target, found := Resolve(c.Request.Method, c.Request.URL.Path); found {
			// An upstream may answer while its request is still being copied to it. Without full duplex the server takes
			// the unread body for itself as the answer starts, and the answer is cut off. The error only says a writer
			// cannot switch, which HTTP/2 does not need to. Known cost: when the upstream answers without reading a body of
			// 256 KB or more, the server closes the connection after the answer without saying so (net/http skips its
			// "Connection: close" for full duplex), and a client reusing that connection can see "server closed idle
			// connection". Everything the pages send through here is small JSON, so this is left as it is.
			_ = http.NewResponseController(c.Writer).EnableFullDuplex()
			proxies[target].ServeHTTP(c.Writer, c.Request)
			c.Writer.WriteHeaderNow() // an empty upstream 404 must not get gin's own 404 body appended
			return
		}
		if serveStatic(c, cfg.StaticDir) {
			return
		}
		notFound(c)
	})
	return engine, nil
}

func notFound(c *gin.Context) { c.JSON(http.StatusNotFound, gin.H{"error": "not found"}) }

// noUpstream is the same 404 as notFound, for a route that names Python when there is none.
func noUpstream(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte(`{"error":"not found"}`))
}

func parseUpstream(raw string) (*url.URL, error) {
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, fmt.Errorf("an http(s) URL is required, got %q", raw)
	}
	return parsed, nil
}

// recovery is gin.Recovery except that http.ErrAbortHandler keeps propagating: the reverse proxy panics with it when
// an upstream stream breaks off, and the client's connection must then be cut rather than closed as if complete.
func recovery() gin.HandlerFunc {
	return gin.CustomRecoveryWithWriter(nil, func(c *gin.Context, recovered any) {
		if recovered == http.ErrAbortHandler {
			panic(recovered)
		}
		slog.Error("panic in gateway", "path", c.Request.URL.Path, "error", recovered)
		c.AbortWithStatus(http.StatusInternalServerError)
	})
}
