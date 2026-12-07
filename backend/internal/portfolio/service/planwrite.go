package service

// toolsurface.plans' page writes: confirming the stop order, raising the stop and cancelling a pending plan.

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/account"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/portfolio/model"
	"github.com/boreasward/Bearing/backend/internal/portfolio/repository"
)

// PlanChanged is the answer of a plan action.
type PlanChanged struct {
	Plan   *PlanView        `json:"plan"`
	Event  *model.PlanEvent `json:"event"`
	Replay bool             `json:"replay,omitempty"`
}

// requirePlan is _plan_or_error.
func requirePlan(tx *gorm.DB, body pyapi.Object) (model.Plan, error) {
	id, err := planIDOf(body)
	if err != nil {
		return model.Plan{}, err
	}
	row, err := repository.Plan(tx, id)
	if err != nil {
		return model.Plan{}, err
	}
	if row == nil {
		return model.Plan{}, refused("unknown_plan")
	}
	return *row, nil
}

// replayedEvent answers a request id that already wrote this event to the plan, or nil.
func replayedEvent(tx *gorm.DB, planID int64, requestID, event string) (*PlanChanged, error) {
	events, err := repository.Events(tx, planID)
	if err != nil {
		return nil, err
	}
	for i := range events {
		var refs []any
		if events[i].Event != event || json.Unmarshal(events[i].Refs, &refs) != nil || !slices.Contains(refs, any(requestID)) {
			continue
		}
		row, err := repository.Plan(tx, planID)
		if err != nil {
			return nil, err
		}
		return &PlanChanged{Plan: planViewOf(row), Event: &events[i], Replay: true}, nil
	}
	return nil, nil
}

// heldQuantity is the position after FIFO, nil when there is none or it cannot be computed.
func heldQuantity(tx *gorm.DB, env Env, ticker string) (*decimal.Decimal, error) {
	trades, err := repository.Trades(tx, ticker)
	if err != nil {
		return nil, err
	}
	splits, err := repository.SplitEvents(tx, ticker, env.CutoffAt)
	if err != nil {
		return nil, err
	}
	built, err := account.Build(DomainTrades(trades), splits)
	var position *account.PositionError
	switch {
	case errors.As(err, &position):
		return nil, nil
	case err != nil:
		return nil, err
	case built.Position == nil:
		return nil, nil
	}
	return &built.Position.Quantity, nil
}

// decimalText is f"{value}" of an optional column.
func decimalText(d *basis.Dec) string {
	if d == nil {
		return "None"
	}
	return d.String()
}

// changePlan applies the update and appends its record.
func changePlan(tx *gorm.DB, env Env, id int64, requestID, event, reason string, before, after object, fields ...repository.Field) (any, error) {
	updated, err := repository.UpdatePlan(tx, id, fields...)
	if err != nil {
		return nil, err
	}
	row, err := addEvent(tx, env, id, event, reason, before, after, requestID)
	if err != nil {
		return nil, err
	}
	return PlanChanged{Plan: planViewOf(&updated), Event: row}, nil
}

// ConfirmStopOrder is confirm_stop_order: the price of the order must be the plan's stop.
func ConfirmStopOrder(db *gorm.DB, env Env, body pyapi.Object) (any, error) {
	requestID, err := textArg(body, "request_id")
	if err != nil {
		return nil, err
	}
	confirmed, err := confirmedArg(body)
	if err != nil {
		return nil, err
	}
	if !confirmed {
		row, err := requirePlan(db, body)
		if err != nil {
			return nil, err
		}
		held, err := heldQuantity(db, env, row.Ticker)
		if err != nil {
			return nil, err
		}
		shares := ""
		if held != nil {
			shares = "，持仓 " + basis.QuantityValue(*held).String() + " 股"
		}
		return preview(fmt.Sprintf("将确认 %s 的止损单挂单价 %s%s。确认后写入。", row.Ticker, decimalText(row.Stop), shares))
	}
	return write(db, func(tx *gorm.DB) (any, error) {
		row, err := requirePlan(tx, body)
		if err != nil {
			return nil, err
		}
		if row.Status != "open" {
			return nil, refused("not_open")
		}
		if replay, err := replayedEvent(tx, row.ID, requestID, "stop_order_confirmed"); replay != nil || err != nil {
			return replay, err
		}
		amount, err := positiveArg(body, "price")
		if err != nil {
			return nil, err
		}
		if row.Stop == nil || !amount.Equal(row.Stop.Decimal()) {
			return nil, refused("stop_mismatch: 挂单价需等于当前止损 " + decimalText(row.Stop))
		}
		held, err := heldQuantity(tx, env, row.Ticker)
		if err != nil {
			return nil, err
		}
		shares := ""
		if held != nil {
			shares = "，数量 " + basis.QuantityValue(*held).String() + " 股"
		}
		return changePlan(tx, env, row.ID, requestID, "stop_order_confirmed",
			fmt.Sprintf("已确认挂单，价位 %s%s", basis.PyString(amount), shares),
			object{}, object{"confirmed_stop_order": planText(amount), "stop_quantity_stale": false},
			repository.Field{Column: "confirmed_stop_order", Value: basis.PyString(amount)},
			repository.Field{Column: "stop_quantity_stale", Value: false})
	})
}

// RaiseStop is raise_stop: the stop only goes up, and stays below the latest close.
func RaiseStop(db *gorm.DB, env Env, body pyapi.Object) (any, error) {
	requestID, err := textArg(body, "request_id")
	if err != nil {
		return nil, err
	}
	confirmed, err := confirmedArg(body)
	if err != nil {
		return nil, err
	}
	if !confirmed {
		row, err := requirePlan(db, body)
		if err != nil {
			return nil, err
		}
		return preview(fmt.Sprintf("将把 %s 的止损从 %s 上调。确认后写入。", row.Ticker, decimalText(row.Stop)))
	}
	amount, err := positiveArg(body, "stop")
	if err != nil {
		return nil, err
	}
	return write(db, func(tx *gorm.DB) (any, error) {
		row, err := requirePlan(tx, body)
		if err != nil {
			return nil, err
		}
		if row.Status != "open" {
			return nil, refused("not_open")
		}
		if replay, err := replayedEvent(tx, row.ID, requestID, "stop_raised"); replay != nil || err != nil {
			return replay, err
		}
		bars, err := repository.ReadBars(tx, row.Ticker, env.Session, env.CutoffAt, repository.BarLimit)
		if err != nil {
			return nil, err
		}
		if len(bars) == 0 {
			return nil, refused("no_bars")
		}
		lastClose, err := basis.CloseValue(bars[len(bars)-1].Close)
		if err != nil {
			return nil, err
		}
		if row.Stop == nil {
			return nil, fmt.Errorf("plan %d is open without a stop", row.ID)
		}
		old := row.Stop.Decimal()
		if amount.Cmp(old) <= 0 {
			return nil, refused("stop_not_higher: 止损只上调，不下调")
		}
		if amount.Cmp(lastClose) >= 0 {
			return nil, refused("stop_above_close: 止损需低于最新收盘 " + basis.PyString(lastClose))
		}
		return changePlan(tx, env, row.ID, requestID, "stop_raised",
			"用户上调止损 "+basis.PriceText(old)+" → "+basis.PriceText(amount),
			object{"stop": planText(old)}, object{"stop": planText(amount)},
			repository.Field{Column: "stop", Value: basis.PyString(amount)})
	})
}

// CancelPlan is cancel_plan: only a plan that is still waiting to be entered.
func CancelPlan(db *gorm.DB, env Env, body pyapi.Object) (any, error) {
	requestID, err := textArg(body, "request_id")
	if err != nil {
		return nil, err
	}
	reason, err := noteArg(body, "reason")
	if err != nil {
		return nil, err
	}
	confirmed, err := confirmedArg(body)
	if err != nil {
		return nil, err
	}
	if !confirmed {
		why := ""
		if reason != "" {
			why = "（原因：" + reason + "）"
		}
		id, _ := pyapi.Int(body.Raw("plan_id"))
		return preview(fmt.Sprintf("将取消计划 %s%s。确认后写入。", id, why))
	}
	return write(db, func(tx *gorm.DB) (any, error) {
		row, err := requirePlan(tx, body)
		if err != nil {
			return nil, err
		}
		if replay, err := replayedEvent(tx, row.ID, requestID, "cancelled"); replay != nil || err != nil {
			return replay, err
		}
		if row.Status != "pending" {
			return nil, refused("not_pending")
		}
		if reason == "" {
			reason = "用户取消"
		}
		return changePlan(tx, env, row.ID, requestID, "cancelled", reason,
			object{"status": "pending"}, object{"status": "cancelled"},
			repository.Field{Column: "status", Value: "cancelled"},
			repository.Field{Column: "ended_session", Value: env.Session},
			repository.Field{Column: "end_reason", Value: reason})
	})
}
