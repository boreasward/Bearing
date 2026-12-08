package handler

import (
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/agent/runtime"
	"github.com/boreasward/Bearing/backend/internal/agent/service"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
)

// Settings is GET /api/settings.
func (h *Handler) Settings(c *gin.Context) {
	var out service.StoredSettings
	err := h.read(c, func(tx *gorm.DB) (err error) {
		out, err = service.Settings(tx)
		return err
	})
	answer(c, out, err)
}

// SettingsOptions is GET /api/settings/options.
func (h *Handler) SettingsOptions(c *gin.Context) { pyapi.OK(c, runtime.Options(h.PiDir)) }
