// Package handler turns HTTP requests into view calls and writes the answers the way the Python routes do.
package handler

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/clients"
	"github.com/boreasward/Bearing/backend/internal/clients/marketdata"
	portfolioclient "github.com/boreasward/Bearing/backend/internal/clients/portfolio"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/research/facts"
	"github.com/boreasward/Bearing/backend/internal/research/view"
)

// Handler holds what the routes share.
type Handler struct {
	DB        *gorm.DB
	Clock     view.Clock
	Portfolio portfolioclient.Client
	// Marketdata is asked by the ensure_data tool to fetch a stock's data.
	Marketdata marketdata.Client
	// Facts is the facts job of the daily run, without its database.
	Facts func() (facts.Job, error)
}

// unavailable is the answer when the portfolio service cannot be asked.
var unavailable = &pyapi.Error{Status: http.StatusBadGateway, Code: "upstream_unavailable"}

// read runs fn in one read-only transaction (core_tx.read_only_tx).
func (h *Handler) read(c *gin.Context, fn func(tx *gorm.DB) error) error {
	return h.DB.WithContext(c.Request.Context()).Transaction(fn, &sql.TxOptions{ReadOnly: true})
}

// env is deps.web_env.
func (h *Handler) env(c *gin.Context) (view.Env, error) {
	return h.Clock.WebEnv(h.DB.WithContext(c.Request.Context()))
}

// answer writes body, or err: a refusal as its status and body, anything else as a plain 500 (and one log line).
func answer(c *gin.Context, body any, err error) {
	if err != nil {
		if _, refused := err.(*pyapi.Error); !refused {
			fmt.Fprintf(os.Stderr, "research: %s %s: %v\n", c.Request.Method, c.Request.URL.Path, err)
		}
		pyapi.Fail(c, err)
		return
	}
	pyapi.OK(c, body)
}

// upstream is the answer to a failed call of the portfolio service: its own refusal (4xx) as it is, else the 502 and
// one log line saying why.
func upstream(c *gin.Context, err error) error {
	var answered *clients.StatusError
	if errors.As(err, &answered) && answered.Refused() {
		return pyapi.Passthrough(answered.Status, answered.ContentType, answered.Body)
	}
	fmt.Fprintf(os.Stderr, "research: %s %s: %v\n", c.Request.Method, c.Request.URL.Path, err)
	return unavailable
}
