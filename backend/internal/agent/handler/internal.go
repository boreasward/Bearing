package handler

import (
	"path/filepath"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/boreasward/Bearing/backend/internal/agent/service"
	researchclient "github.com/boreasward/Bearing/backend/internal/clients/research"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
)

// BriefRun is POST /internal/brief/run {"session": "YYYY-MM-DD"}: it answers when the brief session has ended. A caller
// that goes away cancels the session.
func (h *Handler) BriefRun(c *gin.Context) {
	body, refused := pyapi.DecodeObjectBody(c.Request)
	if refused != nil {
		pyapi.Fail(c, refused)
		return
	}
	text, _ := body.Decoded("session").(string)
	day, err := time.Parse(time.DateOnly, text)
	if err != nil {
		pyapi.Fail(c, pyapi.BadArgument("session 需为 YYYY-MM-DD"))
		return
	}
	result, err := service.RunSelectedBrief(c.Request.Context(), service.BriefHost{
		DB: h.DB, Assistant: h.config, Runtimes: h.Runtimes, MCP: h.MCP, AgentDir: filepath.Dir(h.Playbook),
		Research: researchclient.New("http://"+h.MCP.ResearchAddr, nil), Turns: h.Turns,
	}, basis.DateOf(day))
	answer(c, result, err)
}
