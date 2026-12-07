package handler

import (
	"errors"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	portfolioclient "github.com/boreasward/Bearing/backend/internal/clients/portfolio"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/research/view"
)

// watchContext is the environment of a watchlist request with the active plans of the portfolio service.
func (h *Handler) watchContext(c *gin.Context) (view.Env, portfolioclient.PlanContext, error) {
	env, err := h.env(c)
	if err != nil {
		return view.Env{}, portfolioclient.PlanContext{}, err
	}
	plans, err := h.Portfolio.PlanContext(c.Request.Context(), env.Session, env.CutoffAt)
	if err != nil {
		return view.Env{}, portfolioclient.PlanContext{}, upstream(c, err)
	}
	return env, plans, nil
}

// Watchlist is GET /api/watchlist.
func (h *Handler) Watchlist(c *gin.Context) {
	env, plans, err := h.watchContext(c)
	if err != nil {
		answer(c, nil, err)
		return
	}
	var out view.Overview
	err = h.read(c, func(tx *gorm.DB) (err error) {
		out, err = view.ReadOverview(tx, env, plans)
		return err
	})
	if errors.Is(err, view.ErrNeedsCheckup) {
		h.forward(c)
		return
	}
	answer(c, out, err)
}

// WatchlistDetail is GET /api/watchlist/{ticker}.
func (h *Handler) WatchlistDetail(c *gin.Context) {
	env, plans, err := h.watchContext(c)
	if err != nil {
		answer(c, nil, err)
		return
	}
	ticker := strings.ToUpper(strings.TrimSpace(c.Param("ticker")))
	var out view.Detail
	err = h.read(c, func(tx *gorm.DB) (err error) {
		out, err = view.ReadDetail(tx, env, plans, ticker)
		return err
	})
	switch {
	case errors.Is(err, view.ErrNeedsCheckup):
		h.forward(c)
		return
	case errors.Is(err, view.ErrUnknownTicker):
		err = pyapi.New("unknown_ticker")
	}
	if err == nil && out.Item.PlanID != nil {
		if out.Plan, err = h.Portfolio.PlanCard(c.Request.Context(), *out.Item.PlanID, env.Session, env.CutoffAt); err != nil {
			err = upstream(c, err)
		}
	}
	answer(c, out, err)
}
