package handler

import (
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/research/view"
)

// Market is GET /api/market. It reads no configuration.
func (h *Handler) Market(c *gin.Context) {
	now := h.Clock.Now().UTC()
	run, err := view.LatestOKRun(h.DB.WithContext(c.Request.Context()))
	if err != nil {
		answer(c, nil, err)
		return
	}
	plans, err := h.Portfolio.PlanContext(c.Request.Context(), run.Session, now)
	if err != nil {
		answer(c, nil, upstream(c, err))
		return
	}
	var out map[string]any
	err = h.read(c, func(tx *gorm.DB) (err error) {
		out, err = view.ReadMarket(tx, run, now, plans)
		return err
	})
	answer(c, out, err)
}
