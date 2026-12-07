// Package handler turns HTTP requests into service calls and writes the answers the way the Python routes do.
package handler

import (
	"database/sql"
	"fmt"
	"os"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	researchclient "github.com/boreasward/Bearing/backend/internal/clients/research"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/portfolio/service"
)

// Handler holds what the routes share.
type Handler struct {
	DB       *gorm.DB
	Clock    service.Clock
	Research researchclient.Client
}

// read runs fn in one read-only transaction (core_tx.read_only_tx).
func (h *Handler) read(c *gin.Context, fn func(tx *gorm.DB) error) error {
	return h.DB.WithContext(c.Request.Context()).Transaction(fn, &sql.TxOptions{ReadOnly: true})
}

// env is deps.web_env.
func (h *Handler) env(c *gin.Context) (service.Env, error) {
	return h.Clock.WebEnv(h.DB.WithContext(c.Request.Context()))
}

// answer writes body, or err: a refusal as its status and body, anything else as a plain 500 (and one log line).
func answer(c *gin.Context, body any, err error) {
	if err != nil {
		logUnexpected(c, err)
		pyapi.Fail(c, err)
		return
	}
	pyapi.OK(c, body)
}

func logUnexpected(c *gin.Context, err error) {
	if _, refused := err.(*pyapi.Error); !refused {
		fmt.Fprintf(os.Stderr, "portfolio: %s %s: %v\n", c.Request.Method, c.Request.URL.Path, err)
	}
}
