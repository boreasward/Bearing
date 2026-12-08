// Package handler turns HTTP requests into service calls and writes the answers the way the Python routes do.
package handler

import (
	"database/sql"
	"fmt"
	"os"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
)

// Handler holds what the routes share.
type Handler struct {
	DB        *gorm.DB
	Now       func() time.Time
	Assistant func() (config.Assistant, error)
	PiDir     string
}

// read runs fn in one read-only transaction (core_tx.read_only_tx).
func (h *Handler) read(c *gin.Context, fn func(tx *gorm.DB) error) error {
	return h.DB.WithContext(c.Request.Context()).Transaction(fn, &sql.TxOptions{ReadOnly: true})
}

// answer writes body, or err: a refusal as its status and body, anything else as a plain 500 (and one log line).
func answer(c *gin.Context, body any, err error) {
	if err != nil {
		if _, refused := err.(*pyapi.Error); !refused {
			fmt.Fprintf(os.Stderr, "agent: %s %s: %v\n", c.Request.Method, c.Request.URL.Path, err)
		}
		pyapi.Fail(c, err)
		return
	}
	pyapi.OK(c, body)
}

// limit reads ?limit= (default 30) and refuses what is not between 1 and 100.
func limit(c *gin.Context) (int64, bool) {
	params := pyapi.NewParams(c)
	value := params.QueryInt("limit", 30)
	if err := params.Err(); err != nil {
		pyapi.Fail(c, err)
		return 0, false
	}
	if value < 1 || value > 100 {
		pyapi.Fail(c, pyapi.BadArgument("limit 必须是 1–100 之间的整数"))
		return 0, false
	}
	return value, true
}
