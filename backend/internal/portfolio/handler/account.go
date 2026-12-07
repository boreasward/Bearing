package handler

import (
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/portfolio/service"
)

// Account is GET /api/account.
func (h *Handler) Account(c *gin.Context) {
	env, err := h.env(c)
	if err != nil {
		answer(c, nil, err)
		return
	}
	var page service.AccountPage
	err = h.read(c, func(tx *gorm.DB) (err error) {
		page, err = service.ReadAccountPage(tx, env)
		return err
	})
	answer(c, page, err)
}
