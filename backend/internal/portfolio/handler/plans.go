package handler

import (
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/portfolio/service"
)

// Plans is GET /api/plans. Its own refusals are whole sentences (routes/plans._bad).
func (h *Handler) Plans(c *gin.Context) {
	params := pyapi.NewParams(c)
	group, given := params.QueryString("group", false)
	if !given {
		group = "holdings"
	}
	limit := params.QueryInt("limit", 20)
	if err := params.Err(); err != nil {
		pyapi.Fail(c, err)
		return
	}
	if _, known := service.Groups[group]; !known {
		pyapi.Fail(c, pyapi.BadArgument("group 需为 "+strings.Join(service.GroupNames, "、")+" 之一"))
		return
	}
	if limit < 1 || limit > 100 {
		pyapi.Fail(c, pyapi.BadArgument("limit 必须是 1–100 之间的整数"))
		return
	}
	env, err := h.env(c)
	if err != nil {
		answer(c, nil, err)
		return
	}
	var list service.PlanList
	err = h.read(c, func(tx *gorm.DB) (err error) {
		list, err = service.ListPlans(tx, env, group, int(limit))
		return err
	})
	answer(c, list, err)
}

func planID(c *gin.Context) (int64, bool) {
	params := pyapi.NewParams(c)
	id := params.PathInt("plan_id")
	if err := params.Err(); err != nil {
		pyapi.Fail(c, err)
		return 0, false
	}
	return id, true
}

// Plan is GET /api/plans/{plan_id}.
func (h *Handler) Plan(c *gin.Context) {
	id, ok := planID(c)
	if !ok {
		return
	}
	env, err := h.env(c)
	if err != nil {
		answer(c, nil, err)
		return
	}
	var detail service.PlanDetail
	err = h.read(c, func(tx *gorm.DB) (err error) {
		detail, err = service.ReadPlanDetail(tx, env, id)
		return err
	})
	answer(c, detail, err)
}
