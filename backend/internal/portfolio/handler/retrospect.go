package handler

import (
	"errors"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/calendar"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/portfolio/service"
)

// Retrospect is GET /api/retrospect. An empty database is a valid empty view: without a daily run the session is the last
// completed trading day.
func (h *Handler) Retrospect(c *gin.Context) {
	params := pyapi.NewParams(c)
	limit := params.QueryInt("limit", 20)
	text, given := params.QueryString("week", false)
	if err := params.Err(); err != nil {
		pyapi.Fail(c, err)
		return
	}
	if limit < 1 || limit > 100 {
		pyapi.Fail(c, pyapi.BadArgument("limit 必须是 1–100 之间的整数"))
		return
	}
	var week *time.Time
	if given { // only YYYY-MM-DD, with a year from 1 as Python's date has
		day, err := time.Parse("2006-01-02", text)
		if err != nil || day.Year() < 1 || day.Format("2006-01-02") != text {
			pyapi.Fail(c, pyapi.BadArgument("week 需为 YYYY-MM-DD"))
			return
		}
		week = &day
	}
	env, err := h.env(c)
	var refused *pyapi.Error
	if errors.As(err, &refused) && refused.Code == "no_run" {
		env, err = h.Clock.NewEnv(basis.DateOf(calendar.LastCompletedTradingDay(h.Clock.Now())))
	}
	if err != nil {
		answer(c, nil, err)
		return
	}
	var out service.Retrospect
	err = h.read(c, func(tx *gorm.DB) (err error) {
		out, err = service.ReadRetrospect(tx, env, int(limit), week)
		return err
	})
	answer(c, out, err)
}
