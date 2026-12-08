package handler

import (
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/agent/runtime"
	"github.com/boreasward/Bearing/backend/internal/agent/service"
	"github.com/boreasward/Bearing/backend/internal/domain/identity"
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

// PutSettings is PUT /api/settings.
func (h *Handler) PutSettings(c *gin.Context) {
	body, refused := pyapi.DecodeObjectBody(c.Request)
	if refused != nil {
		pyapi.Fail(c, refused)
		return
	}
	var missing []string
	for _, key := range []string{"runtime", "provider", "model"} {
		if value := body.Decoded(key); !pyapi.Truthy(value) || identity.Strip(pyapi.Str(value)) == "" {
			missing = append(missing, key)
		}
	}
	if len(missing) > 0 {
		pyapi.Fail(c, pyapi.BadArgument("缺少设置项 "+strings.Join(missing, "、")))
		return
	}
	spec := runtime.Spec{Runtime: pyapi.Str(body.Decoded("runtime")), Provider: pyapi.Str(body.Decoded("provider")),
		Model: pyapi.Str(body.Decoded("model"))}
	err := h.write(c, func(tx *gorm.DB) error {
		return service.SaveSettings(c.Request.Context(), tx, spec, h.PiDir)
	})
	answer(c, struct {
		Runtime  string `json:"runtime"`
		Provider string `json:"provider"`
		Model    string `json:"model"`
	}{spec.Runtime, spec.Provider, spec.Model}, err)
}
