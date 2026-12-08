package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/clients"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/portfolio/service"
)

// unavailable is the answer when another service cannot be asked.
var unavailable = &pyapi.Error{Status: http.StatusBadGateway, Code: "upstream_unavailable"}

// signals asks research for the day's buy signals.
func (h *Handler) signals(c *gin.Context, session basis.Date) ([]json.RawMessage, error) {
	if h.Research == nil {
		return nil, errors.New("no research client")
	}
	raw, err := h.Research.SignalsToday(c.Request.Context(), session)
	var out []json.RawMessage
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	if err != nil {
		var answered *clients.StatusError
		if errors.As(err, &answered) && answered.Refused() { // research's own refusal, as it worded it
			return nil, pyapi.Passthrough(answered.Status, answered.ContentType, answered.Body)
		}
		fmt.Fprintf(os.Stderr, "portfolio: %s %s: %v\n", c.Request.Method, c.Request.URL.Path, err)
		return nil, unavailable
	}
	return out, nil
}

// Today is GET /api/today. Before the first run the page still opens, without a session.
func (h *Handler) Today(c *gin.Context) {
	env, err := h.env(c)
	withRun := true
	var refused *pyapi.Error
	if errors.As(err, &refused) && refused.Code == "no_run" {
		withRun = false
		env, err = h.Clock.NewEnv(basis.Date{})
	}
	// get_today swallows the ValueError of web_env and loads the configuration again outside any handler of its own, so
	// what load_config refuses is answered by app.py: the whole message, no detail.
	if errors.As(err, &refused) {
		message, _, _ := refused.Refusal()
		err = pyapi.Sentence(message)
	}
	var signals []json.RawMessage
	if err == nil && withRun {
		signals, err = h.signals(c, env.Session)
	}
	if err != nil {
		answer(c, nil, err)
		return
	}
	var out service.Today
	err = h.read(c, func(tx *gorm.DB) (err error) {
		out, err = service.ReadToday(tx, env, withRun, signals)
		return err
	})
	answer(c, out, err)
}
