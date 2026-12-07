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

	portfolioclient "github.com/boreasward/Bearing/backend/internal/clients/portfolio"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/research/view"
)

// Handler holds what the routes share. Python is the proxy to the Python service, or nil.
type Handler struct {
	DB        *gorm.DB
	Clock     view.Clock
	Portfolio portfolioclient.Client
	Python    http.Handler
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

// upstream logs why the portfolio service did not answer and gives the 502.
func upstream(c *gin.Context, err error) error {
	fmt.Fprintf(os.Stderr, "research: %s %s: %v\n", c.Request.Method, c.Request.URL.Path, err)
	return unavailable
}

// forward hands the whole request to Python (view.ErrNeedsCheckup).
func (h *Handler) forward(c *gin.Context) {
	if h.Python == nil {
		answer(c, nil, errors.New("no Python upstream for a check-up computed on the fly"))
		return
	}
	// gin's writer claims http.CloseNotifier whatever it wraps; hide it from the proxy, which uses the request context
	h.Python.ServeHTTP(struct {
		http.ResponseWriter
		http.Flusher
	}{c.Writer, c.Writer}, c.Request)
}
