package handler

import (
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/portfolio/service"
)

// The internal endpoints take the caller's trading session and cutoff, so one page request reads one moment across
// services.
func (h *Handler) callerEnv(c *gin.Context) (service.Env, error) {
	var session basis.Date
	day, err := time.Parse("2006-01-02", c.Query("session"))
	if err != nil {
		return service.Env{}, pyapi.BadArgument("session must be YYYY-MM-DD")
	}
	session = basis.DateOf(day)
	cutoff, err := time.Parse(time.RFC3339Nano, c.Query("cutoff_at"))
	if err != nil {
		return service.Env{}, pyapi.BadArgument("cutoff_at must be RFC 3339")
	}
	env, err := h.Clock.NewEnv(session)
	if err != nil {
		return service.Env{}, err
	}
	env.CutoffAt = cutoff.UTC()
	return env, nil
}

// PlanContext is GET /internal/plan-context.
func (h *Handler) PlanContext(c *gin.Context) {
	env, err := h.callerEnv(c)
	if err != nil {
		answer(c, nil, err)
		return
	}
	var out service.PlanContext
	err = h.read(c, func(tx *gorm.DB) (err error) {
		out, err = service.ReadPlanContext(tx, env)
		return err
	})
	answer(c, out, err)
}

// ActivePlans is GET /internal/active-plans: the pending and open plans, newest first. Unlike the plan context it reads
// no configuration, because the page that asks for it (GET /api/market) reads none.
func (h *Handler) ActivePlans(c *gin.Context) {
	var plans []service.ContextPlan
	err := h.read(c, func(tx *gorm.DB) (err error) {
		plans, err = service.ReadActivePlans(tx)
		return err
	})
	answer(c, gin.H{"plans": plans}, err)
}

// PlanCard is GET /internal/plans/{plan_id}/card.
func (h *Handler) PlanCard(c *gin.Context) {
	id, ok := planID(c)
	if !ok {
		return
	}
	env, err := h.callerEnv(c)
	if err != nil {
		answer(c, nil, err)
		return
	}
	var card service.Card
	err = h.read(c, func(tx *gorm.DB) error {
		row, err := service.PlanByID(tx, id)
		if err != nil {
			return err
		}
		card, err = service.PlanCard(tx, env, row)
		return err
	})
	answer(c, card, err)
}

// PlanRow is GET /internal/plans/{plan_id}: the stored row.
func (h *Handler) PlanRow(c *gin.Context) {
	id, ok := planID(c)
	if !ok {
		return
	}
	var row any
	err := h.read(c, func(tx *gorm.DB) (err error) {
		row, err = service.PlanByID(tx, id)
		return err
	})
	answer(c, row, err)
}
