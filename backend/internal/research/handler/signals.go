package handler

import (
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/research/view"
)

// SignalStats is GET /api/signals/stats.
func (h *Handler) SignalStats(c *gin.Context) {
	env, err := h.env(c)
	if err != nil {
		answer(c, nil, err)
		return
	}
	var out view.Stats
	err = h.read(c, func(tx *gorm.DB) (err error) {
		out, err = view.SignalStats(tx, env.Cfg.V3.SignalHorizons, env.Cfg.V3.SignalMinSample)
		return err
	})
	answer(c, out, err)
}

// SignalsToday is GET /internal/signals/today?session=YYYY-MM-DD.
func (h *Handler) SignalsToday(c *gin.Context) {
	day, err := time.Parse("2006-01-02", c.Query("session"))
	if err != nil {
		answer(c, nil, pyapi.BadArgument("session must be YYYY-MM-DD"))
		return
	}
	var out struct {
		Signals []view.TodaySignal `json:"signals"`
	}
	err = h.read(c, func(tx *gorm.DB) (err error) {
		out.Signals, err = view.SignalsToday(tx, basis.DateOf(day))
		return err
	})
	answer(c, out, err)
}
