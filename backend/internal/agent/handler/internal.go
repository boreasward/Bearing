package handler

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/boreasward/Bearing/backend/internal/agent/runtime"
	"github.com/boreasward/Bearing/backend/internal/agent/service"
	researchclient "github.com/boreasward/Bearing/backend/internal/clients/research"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
)

// BriefRun is POST /internal/brief/run {"session": "YYYY-MM-DD", "lease"?, "spec"?, "budget_seconds"?}: it answers when
// the brief session has ended. A caller that goes away cancels the session.
func (h *Handler) BriefRun(c *gin.Context) {
	body, refused := pyapi.DecodeObjectBody(c.Request)
	if refused != nil {
		pyapi.Fail(c, refused)
		return
	}
	request, bad := briefRequest(body)
	if bad != "" {
		pyapi.Fail(c, pyapi.BadArgument(bad))
		return
	}
	result, err := service.RunSelectedBrief(c.Request.Context(), service.BriefHost{
		DB: h.DB, Assistant: h.config, Runtimes: h.Runtimes, MCP: h.MCP, AgentDir: filepath.Dir(h.Playbook),
		Research: researchclient.New("http://"+h.MCP.ResearchAddr, nil), Turns: h.Turns,
	}, request)
	// An agent that is stopping has cancelled the session: that is not a session that ended, and the caller must not
	// finish its day on it.
	if h.Turns != nil && h.Turns.Closed() {
		pyapi.Fail(c, &pyapi.Error{Status: http.StatusServiceUnavailable, Code: "agent_shutting_down"})
		return
	}
	answer(c, result, err)
}

// briefRequest reads the body; bad says what is wrong with it.
func briefRequest(body pyapi.Object) (out service.BriefRequest, bad string) {
	text, _ := body.Decoded("session").(string)
	day, err := time.Parse(time.DateOnly, text)
	if err != nil {
		return out, "session 需为 YYYY-MM-DD"
	}
	out.Session = basis.DateOf(day)
	// optional reports whether the key is there and not null, and decodes it
	optional := func(key string, into any) bool {
		raw := body.Raw(key)
		if !body.Has(key) || string(raw) == "null" || bad != "" {
			return false
		}
		if json.Unmarshal(raw, into) != nil {
			bad = key + " 的类型不对"
			return false
		}
		return true
	}
	var lease string
	if optional("lease", &lease) {
		out.Lease = lease
	}
	var spec runtime.Spec
	var given struct{ Runtime, Provider, Model string }
	if optional("spec", &given) {
		if given.Runtime == "" || given.Provider == "" || given.Model == "" {
			return out, "spec 需要 runtime、provider、model 全部给出"
		}
		spec = runtime.Spec{Runtime: given.Runtime, Provider: given.Provider, Model: given.Model}
		out.Spec = &spec
	}
	var seconds int
	if optional("budget_seconds", &seconds) {
		if seconds < 0 {
			return out, "budget_seconds 不能为负"
		}
		budget := time.Duration(seconds) * time.Second
		out.Budget = &budget
	}
	return out, bad
}
