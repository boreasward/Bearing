package service

import (
	"sort"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/plan"
	"github.com/boreasward/Bearing/backend/internal/portfolio/model"
	"github.com/boreasward/Bearing/backend/internal/portfolio/repository"
)

// actionOrder is the order of spec §7.4; 继续持有 comes after everything.
var actionOrder = map[string]int{"stop_hit_unresolved": 0, "sell_next_open": 1, "target_sell": 2, "unchecked": 3, "stop_order": 4}

const noStopText = "缺日线，未能给出止损" // an adopted plan whose stop has not been computed yet (spec §6.6)

// TodayAction is the next-session action of one open position.
type TodayAction struct {
	PlanID        int64      `json:"plan_id"`
	Ticker        string     `json:"ticker"`
	Kind          string     `json:"kind"`
	Text          string     `json:"text"`
	Stop          *basis.Dec `json:"stop"`
	Quantity      basis.Dec  `json:"quantity"`
	Reason        *string    `json:"reason"`
	SellQuantity  *basis.Dec `json:"sell_quantity"`
	StaleQuantity bool       `json:"stale_quantity"`
}

// PlanActions is facts.view.plan_actions: every open position's action, 继续持有 included, in rule order.
func PlanActions(tx *gorm.DB, env Env) ([]TodayAction, error) {
	trades, err := repository.Trades(tx, "")
	if err != nil {
		return nil, err
	}
	byTicker := map[string][]model.Trade{}
	for _, t := range trades {
		byTicker[t.Ticker] = append(byTicker[t.Ticker], t)
	}
	plans, err := repository.PlansByStatus(tx, []string{"open"}, 0)
	if err != nil {
		return nil, err
	}
	actions := []TodayAction{}
	for _, row := range plans {
		own, traded := byTicker[row.Ticker]
		if !traded {
			continue
		}
		held, err := position(tx, env, row.Ticker, own)
		if err != nil {
			return nil, err
		}
		if held == nil {
			continue
		}
		bars, err := repository.ReadBars(tx, row.Ticker, env.Session, env.CutoffAt, repository.BarLimit)
		if err != nil {
			return nil, err
		}
		unchecked := len(bars) == 0 || bars[len(bars)-1].PriceDate != env.Session
		action := plan.Action{Kind: "unchecked", Text: noStopText}
		if row.Stop != nil {
			quantity := held.Quantity
			action = plan.NextAction(shown(row), &quantity, unchecked)
		}
		out := TodayAction{
			PlanID: row.ID, Ticker: row.Ticker, Kind: action.Kind, Text: action.Text, Stop: action.Stop,
			Quantity: basis.QuantityValue(held.Quantity), Reason: action.Reason, StaleQuantity: row.StopQuantityStale,
		}
		if action.Kind == "target_sell" {
			out.SellQuantity = quantityValue(row.SellQuantity)
		}
		actions = append(actions, out)
	}
	rank := func(kind string) int {
		if r, ok := actionOrder[kind]; ok {
			return r
		}
		return len(actionOrder)
	}
	sort.SliceStable(actions, func(i, j int) bool { return rank(actions[i].Kind) < rank(actions[j].Kind) })
	return actions, nil
}

// ContextPlan is an active plan of the internal plan context.
type ContextPlan struct {
	ID     int64  `json:"id"`
	Ticker string `json:"ticker"`
	Status string `json:"status"`
	Thesis string `json:"thesis"`
}

// ContextAction is facts.view.actions_by_ticker's entry.
type ContextAction struct {
	Kind          string     `json:"kind"`
	Text          string     `json:"text"`
	Stop          *basis.Dec `json:"stop"`
	Reason        *string    `json:"reason"`
	SellQuantity  *basis.Dec `json:"sell_quantity"`
	StaleQuantity bool       `json:"stale_quantity"`
}

// PlanContext is what other services need about the active plans.
type PlanContext struct {
	Plans   []ContextPlan            `json:"plans"`
	Actions map[string]ContextAction `json:"actions"`
}

// ReadActivePlans reads the pending and open plans, newest first.
func ReadActivePlans(tx *gorm.DB) ([]ContextPlan, error) {
	rows, err := repository.PlansByStatus(tx, plan.Active, 0)
	if err != nil {
		return nil, err
	}
	out := []ContextPlan{}
	for _, row := range rows {
		out = append(out, ContextPlan{row.ID, row.Ticker, row.Status, row.Thesis})
	}
	return out, nil
}

// ReadPlanContext reads the active plans (newest first) and the actions by ticker.
func ReadPlanContext(tx *gorm.DB, env Env) (PlanContext, error) {
	plans, err := ReadActivePlans(tx)
	if err != nil {
		return PlanContext{}, err
	}
	out := PlanContext{Plans: plans, Actions: map[string]ContextAction{}}
	actions, err := PlanActions(tx, env)
	if err != nil {
		return PlanContext{}, err
	}
	for _, a := range actions {
		out.Actions[a.Ticker] = ContextAction{a.Kind, a.Text, a.Stop, a.Reason, a.SellQuantity, a.StaleQuantity}
	}
	return out, nil
}
