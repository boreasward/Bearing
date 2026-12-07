package handler

import (
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/research/view"
)

// Runs is GET /api/runs.
func (h *Handler) Runs(c *gin.Context) {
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
	cfg, err := h.Clock.Config()
	if err != nil {
		answer(c, nil, err)
		return
	}
	next, err := view.NextRunAt(h.Clock.Now(), cfg.V3.DailyWeekdays, cfg.V3.DailyHour, cfg.V3.DailyMinute)
	if err != nil {
		answer(c, nil, pyapi.New(err.Error()))
		return
	}
	out := view.Runs{Schedule: view.Schedule{
		Weekdays: cfg.V3.DailyWeekdays, Hour: cfg.V3.DailyHour, Minute: cfg.V3.DailyMinute, TZ: "Asia/Shanghai",
		NextAt: basis.Isoformat(next),
	}}
	err = h.read(c, func(tx *gorm.DB) (err error) {
		out.Runs, err = view.RunsWithBriefs(tx, int(limit))
		return err
	})
	answer(c, out, err)
}
