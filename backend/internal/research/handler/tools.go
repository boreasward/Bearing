package handler

import (
	"fmt"
	"net/http"
	"os"

	"github.com/gin-gonic/gin"

	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/platform/toolapi"
	"github.com/boreasward/Bearing/backend/internal/research/tools"
)

// Tool is POST /internal/tools/{name}.
func (h *Handler) Tool(c *gin.Context) {
	name := c.Param("name")
	run, known := tools.Registry[name]
	if !known {
		pyapi.Write(c, http.StatusNotFound, map[string]any{"error": "unknown_tool"})
		return
	}
	bound, err := toolapi.ParseRequest(c)
	if err != nil {
		pyapi.Fail(c, err)
		return
	}
	cfg, err := h.Clock.Config()
	if err != nil {
		toolapi.Answer(c, nil, err)
		return
	}
	env := tools.Env{
		Session: bound.Session, CutoffAt: bound.CutoffAt, Cfg: cfg, Mode: bound.Mode, Origin: bound.Origin,
		AgentSession: bound.AgentSession, KnownRefs: bound.KnownRefs, Now: h.Clock.Now, Portfolio: h.Portfolio,
		Marketdata: h.Marketdata,
	}
	data, err := func() (data any, err error) {
		defer func() {
			if failure := recover(); failure != nil {
				err = fmt.Errorf("%v", failure)
			}
		}()
		return run(c.Request.Context(), h.DB, env, bound.Args)
	}()
	if err != nil {
		if _, refused := err.(*pyapi.Error); !refused {
			fmt.Fprintf(os.Stderr, "research: tool %s: %v\n", name, err)
		}
	}
	toolapi.Answer(c, data, err)
}
