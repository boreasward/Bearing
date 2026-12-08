package handler

import (
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/agent/service"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
)

// Briefs is GET /api/briefs.
func (h *Handler) Briefs(c *gin.Context) {
	count, ok := limit(c)
	if !ok {
		return
	}
	var out []service.BriefSummary
	err := h.read(c, func(tx *gorm.DB) (err error) {
		out, err = service.Briefs(tx, count)
		return err
	})
	answer(c, gin.H{"briefs": out}, err)
}

// LatestBrief is GET /api/briefs/latest.
func (h *Handler) LatestBrief(c *gin.Context) {
	var out service.Brief
	err := h.read(c, func(tx *gorm.DB) (err error) {
		out, err = service.LatestBrief(tx)
		return err
	})
	answer(c, out, err)
}

// Brief is GET /api/briefs/{session}.
func (h *Handler) Brief(c *gin.Context) {
	params := pyapi.NewParams(c)
	session := params.PathDate("session")
	if err := params.Err(); err != nil {
		pyapi.Fail(c, err)
		return
	}
	var out service.Brief
	err := h.read(c, func(tx *gorm.DB) (err error) {
		out, err = service.BriefOf(tx, session)
		return err
	})
	answer(c, out, err)
}
