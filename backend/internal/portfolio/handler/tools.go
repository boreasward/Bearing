package handler

import (
	"fmt"
	"net/http"
	"os"

	"github.com/gin-gonic/gin"

	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/platform/toolapi"
	"github.com/boreasward/Bearing/backend/internal/portfolio/service"
)

// Tool is POST /internal/tools/{name}.
func (h *Handler) Tool(c *gin.Context) {
	name := c.Param("name")
	run, known := service.Tools[name]
	if !known {
		pyapi.Write(c, http.StatusNotFound, map[string]any{"error": "unknown_tool"})
		return
	}
	bound, err := toolapi.ParseRequest(c)
	if err != nil {
		pyapi.Fail(c, err)
		return
	}
	env, err := h.Clock.NewEnv(bound.Session) // the configuration; the cutoff is the caller's
	if err != nil {
		toolapi.Answer(c, nil, err)
		return
	}
	env.CutoffAt, env.Mode, env.Origin = bound.CutoffAt, bound.Mode, bound.Origin
	env.AgentSession, env.KnownRefs = bound.AgentSession, bound.KnownRefs
	data, err := func() (data any, err error) {
		defer func() {
			if failure := recover(); failure != nil {
				err = fmt.Errorf("%v", failure)
			}
		}()
		return run(h.DB.WithContext(c.Request.Context()), env, bound.Args)
	}()
	if err != nil {
		if _, refused := err.(*pyapi.Error); !refused {
			fmt.Fprintf(os.Stderr, "portfolio: tool %s: %v\n", name, err)
		}
	}
	toolapi.Answer(c, data, err)
}
