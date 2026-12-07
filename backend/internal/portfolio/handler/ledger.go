package handler

import (
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/portfolio/service"
)

// Ledger is GET /api/ledger: the latest rows of the four ledger tables.
func (h *Handler) Ledger(c *gin.Context) {
	params := pyapi.NewParams(c)
	limit := params.QueryInt("limit", 20)
	if err := params.Err(); err != nil {
		pyapi.Fail(c, err)
		return
	}
	if limit < 1 || limit > 100 {
		pyapi.Fail(c, pyapi.New("invalid_argument: limit 必须是 1–100 之间的整数"))
		return
	}
	var page service.LedgerPage
	err := h.read(c, func(tx *gorm.DB) (err error) {
		page, err = service.ReadLedgerPage(tx, int(limit))
		return err
	})
	answer(c, page, err)
}
