package handler

import (
	"encoding/json"
	"errors"
	"regexp"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	portfolioclient "github.com/boreasward/Bearing/backend/internal/clients/portfolio"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/calendar"
	"github.com/boreasward/Bearing/backend/internal/domain/identity"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/research/view"
)

// backtestEnv is routes/backtest._env: without any daily run the backtest views are still valid, so the session falls
// back to the last completed trading day.
func (h *Handler) backtestEnv(c *gin.Context) (view.Env, error) {
	env, err := h.env(c)
	var refused *pyapi.Error
	if !errors.As(err, &refused) || refused.Code != "no_run" {
		return env, err
	}
	cfg, err := h.Clock.Config()
	if err != nil {
		return view.Env{}, err
	}
	now := h.Clock.Now().UTC()
	return view.Env{Session: basis.DateOf(calendar.LastCompletedTradingDay(now)), CutoffAt: now, Cfg: cfg}, nil
}

var tickerShape = regexp.MustCompile(`^[A-Z][A-Z0-9.\-]{0,9}$`)

// normalizeTicker is toolsurface.validation.normalize_ticker.
func normalizeTicker(value string) (string, error) {
	text := identity.NormalizeTicker(value)
	if !tickerShape.MatchString(text) {
		return "", pyapi.New("invalid_ticker")
	}
	return text, nil
}

// Backtest is GET /api/backtest.
func (h *Handler) Backtest(c *gin.Context) {
	env, err := h.backtestEnv(c)
	if err != nil {
		answer(c, nil, err)
		return
	}
	var out view.Backtest
	err = h.read(c, func(tx *gorm.DB) (err error) {
		out, err = view.ReadBacktest(tx, env.Cfg, basis.DateOf(env.CutoffAt.UTC()))
		return err
	})
	answer(c, out, err)
}

// BacktestReference is GET /api/backtest/reference: by plan_id or by kind (with an optional ticker).
func (h *Handler) BacktestReference(c *gin.Context) {
	params := pyapi.NewParams(c)
	planID, byPlan := params.QueryIntOptional("plan_id")
	kind, byKind := params.QueryString("kind", false)
	symbol, withTicker := params.QueryString("ticker", false)
	if err := params.Err(); err != nil {
		pyapi.Fail(c, err)
		return
	}
	if byPlan == byKind {
		pyapi.Fail(c, pyapi.New("invalid_argument: plan_id 与 kind 必须给且只给一个（kind 可再带 ticker）"))
		return
	}
	env, err := h.backtestEnv(c)
	if err != nil {
		answer(c, nil, err)
		return
	}
	var row portfolioclient.Plan
	var signalKinds []string
	if byPlan {
		row, err = h.Portfolio.Plan(c.Request.Context(), planID)
		if err != nil {
			answer(c, nil, upstream(c, err))
			return
		}
		if len(row.SignalKinds) > 0 {
			var listed []any
			if err := json.Unmarshal(row.SignalKinds, &listed); err != nil {
				answer(c, nil, err)
				return
			}
			for _, item := range listed { // anything but a name of a kind is left out
				if name, ok := item.(string); ok {
					signalKinds = append(signalKinds, name)
				}
			}
		}
	} else if withTicker {
		if symbol, err = normalizeTicker(symbol); err != nil {
			answer(c, nil, err)
			return
		}
	}
	var out view.Reference
	err = h.read(c, func(tx *gorm.DB) (err error) {
		if byPlan {
			out, err = view.PlanReference(tx, env, row.Ticker, row.Session, signalKinds)
			return err
		}
		if !withTicker {
			symbol = ""
		}
		out, err = view.KindReference(tx, env, kind, symbol)
		return err
	})
	answer(c, out, err)
}

// BacktestHistory is GET /api/backtest/history?ticker=.
func (h *Handler) BacktestHistory(c *gin.Context) {
	params := pyapi.NewParams(c)
	raw, _ := params.QueryString("ticker", true)
	if err := params.Err(); err != nil {
		pyapi.Fail(c, err)
		return
	}
	symbol, err := normalizeTicker(raw)
	if err != nil {
		answer(c, nil, err)
		return
	}
	env, err := h.backtestEnv(c)
	if err != nil {
		answer(c, nil, err)
		return
	}
	var out view.History
	err = h.read(c, func(tx *gorm.DB) (err error) {
		out, err = view.TickerHistory(tx, symbol, env.Cfg, basis.DateOf(env.CutoffAt.UTC()))
		return err
	})
	answer(c, out, err)
}
