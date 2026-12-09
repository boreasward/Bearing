package handler

import (
	"encoding/json"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/portfolio/service"
)

// Weekly is POST /internal/weekly: the weekly report the daily job stores and pushes.
func (h *Handler) Weekly(c *gin.Context) {
	var in struct {
		WeekEnd  basis.Date `json:"week_end"`
		CutoffAt time.Time  `json:"cutoff_at"`
		AsOf     time.Time  `json:"as_of"`
	}
	if err := json.NewDecoder(c.Request.Body).Decode(&in); err != nil || in.WeekEnd.Time().IsZero() ||
		in.CutoffAt.IsZero() || in.AsOf.IsZero() {
		pyapi.Fail(c, pyapi.BadArgument("week_end、cutoff_at、as_of 都要给出"))
		return
	}
	env, err := h.Clock.NewEnv(in.WeekEnd)
	if err != nil {
		answer(c, nil, err)
		return
	}
	env.CutoffAt = in.CutoffAt.UTC()
	var markdown string
	err = h.read(c, func(tx *gorm.DB) (err error) {
		markdown, err = service.WeeklyReport(tx, env, in.WeekEnd, in.AsOf)
		return err
	})
	answer(c, map[string]any{"markdown": markdown}, err)
}
