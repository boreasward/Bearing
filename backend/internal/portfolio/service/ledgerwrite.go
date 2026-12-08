package service

// toolsurface.ledger's page writes: cash flows, reconciliation and voids. Arguments are checked in the order the Python
// functions check them, since the first failing one names the error.

import (
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/account"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/calendar"
	"github.com/boreasward/Bearing/backend/internal/domain/plan"
	"github.com/boreasward/Bearing/backend/internal/domain/pyjson"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/portfolio/model"
	"github.com/boreasward/Bearing/backend/internal/portfolio/repository"
)

var cashKindText = map[string]string{"opening": "期初现金", "deposit": "入金", "withdrawal": "出金", "adjustment": "调整"}

// RecordCashFlow is record_cash_flow.
func RecordCashFlow(db *gorm.DB, env Env, body pyapi.Object) (any, error) {
	kind, _ := stringArg(body, "kind")
	kindText, known := cashKindText[kind]
	if !known {
		return nil, refused("invalid_kind: kind 需为 opening / deposit / withdrawal / adjustment")
	}
	amountArg := positiveArg
	if kind == "adjustment" {
		amountArg = nonZeroArg
	}
	amount, err := amountArg(body, "amount")
	if err != nil {
		return nil, err
	}
	requestID, err := textArg(body, "request_id")
	if err != nil {
		return nil, err
	}
	confirmed, err := confirmedArg(body)
	if err != nil {
		return nil, err
	}
	note, err := noteArg(body, "note")
	if err != nil {
		return nil, err
	}
	effective := env.CutoffAt
	if body.Decoded("effective_at") != nil {
		if effective, err = instantArg(body, "effective_at"); err != nil {
			return nil, err
		}
	}
	if !confirmed {
		return preview(fmt.Sprintf("将记录%s %s（生效 %s）。确认后写入。", kindText, basis.PyString(amount), basis.Isoformat(effective)))
	}
	return write(db, func(tx *gorm.DB) (any, error) {
		if kind == "opening" {
			flows, err := repository.CashFlows(tx)
			if err != nil {
				return nil, err
			}
			for _, flow := range flows {
				if flow.Kind == "opening" && flow.VoidedAt == nil {
					return nil, refused("opening_exists: 已有有效期初现金，要重记先作废旧的")
				}
			}
		}
		return repository.InsertCashFlow(tx, requestID, kind, amount, effective, note)
	})
}

// EquityRecorded is the reconciliation row with how it compares to the ledger.
type EquityRecorded struct {
	model.Equity
	Reconciliation struct {
		Reported   basis.Dec  `json:"reported"`
		Computed   *basis.Dec `json:"computed"`
		Difference *basis.Dec `json:"difference"`
	} `json:"reconciliation"`
}

// RecordEquity is record_equity.
func RecordEquity(db *gorm.DB, env Env, body pyapi.Object) (any, error) {
	amount, err := positiveArg(body, "equity")
	if err != nil {
		return nil, err
	}
	requestID, err := textArg(body, "request_id")
	if err != nil {
		return nil, err
	}
	confirmed, err := confirmedArg(body)
	if err != nil {
		return nil, err
	}
	note, err := noteArg(body, "note")
	if err != nil {
		return nil, err
	}
	asOf := env.Session
	if body.Decoded("as_of") != nil {
		if asOf, err = dateArg(body, "as_of"); err != nil {
			return nil, err
		}
	}
	if !confirmed {
		return preview(fmt.Sprintf("将记录账户对账：券商总资产 %s（截至 %s）。确认后写入。", basis.PyString(amount), asOf))
	}
	return write(db, func(tx *gorm.DB) (any, error) {
		row, err := repository.InsertEquity(tx, requestID, asOf, amount, note)
		if err != nil {
			return nil, err
		}
		book, err := ReadBook(tx, env)
		if err != nil {
			return nil, err
		}
		compared := account.Reconcile(amount, book.View.Equity)
		out := EquityRecorded{Equity: row}
		out.Reconciliation.Reported = basis.D(compared.Reported)
		out.Reconciliation.Computed, out.Reconciliation.Difference = opt(compared.Computed), opt(compared.Difference)
		return out, nil
	})
}

var voidKindText = map[string]string{"trade": "成交", "cash_flow": "出入金"}

// Voided is the answer of void_record.
type Voided struct {
	Void   model.Void `json:"void"`
	Plan   *PlanView  `json:"plan"`
	Replay bool       `json:"replay,omitempty"`
}

// VoidRecord is void_record: the remaining records must still make a legal position before the void is appended.
func VoidRecord(db *gorm.DB, env Env, body pyapi.Object) (any, error) {
	kind, _ := stringArg(body, "kind")
	kindText, known := voidKindText[kind]
	if !known {
		return nil, refused("invalid_kind: kind 需为 trade 或 cash_flow")
	}
	target, isInt := pyapi.Int(body.Raw("target_id"))
	if !isInt {
		return nil, badArgument("target_id 必须是整数")
	}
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
		return preview("将作废" + kindText + "记录 " + target.String() + why + "。确认后写入。")
	}
	return write(db, func(tx *gorm.DB) (any, error) {
		// Python compares request ids in memory. No stored one holds a NUL or a lone surrogate, so such an id is not
		// asked of the database, which would refuse the question itself
		var replayed *model.Void
		if !strings.ContainsRune(requestID, 0) && pyjson.Encodable(requestID) == nil {
			var err error
			if replayed, err = repository.VoidByRequest(tx, requestID); err != nil {
				return nil, err
			}
		}
		if replayed != nil {
			out := Voided{Void: *replayed, Replay: true}
			if kind != "trade" {
				return out, nil
			}
			trade, err := repository.Trade(tx, replayed.TargetID)
			if err != nil || trade == nil {
				return out, err
			}
			active, err := repository.ActivePlan(tx, trade.Ticker)
			out.Plan = planViewOf(active)
			return out, err
		}
		if !target.IsInt64() {
			return nil, refused("unknown_target")
		}
		targetID := target.Int64()
		voided, err := repository.IsVoided(tx, kind, targetID)
		if err != nil {
			return nil, err
		}
		if voided {
			return nil, refused("already_voided: 这条记录已被另一个请求作废")
		}
		if kind == "trade" {
			return voidTrade(tx, env, targetID, requestID, reason)
		}
		flow, err := repository.CashFlow(tx, targetID)
		if err != nil {
			return nil, err
		}
		if flow == nil {
			return nil, refused("unknown_target")
		}
		row, err := repository.InsertVoid(tx, requestID, kind, targetID, reason)
		return Voided{Void: row}, err
	})
}

func voidTrade(tx *gorm.DB, env Env, targetID int64, requestID, reason string) (any, error) {
	target, err := repository.Trade(tx, targetID)
	if err != nil {
		return nil, err
	}
	if target == nil {
		return nil, refused("unknown_target")
	}
	trades, err := repository.Trades(tx, target.Ticker)
	if err != nil {
		return nil, err
	}
	remaining := make([]model.Trade, 0, len(trades))
	for _, t := range trades {
		if t.ID != targetID {
			remaining = append(remaining, t)
		}
	}
	splits, err := repository.SplitEvents(tx, target.Ticker, env.CutoffAt)
	if err != nil {
		return nil, err
	}
	built, err := account.Build(DomainTrades(remaining), splits)
	if err != nil {
		var position *account.PositionError
		if errors.As(err, &position) {
			return nil, refused("position_invalid: 作废后剩余成交无法核算持仓：" + position.Message)
		}
		return nil, err
	}
	void, err := repository.InsertVoid(tx, requestID, "trade", targetID, reason)
	if err != nil {
		return nil, err
	}
	active, err := repository.ActivePlan(tx, target.Ticker)
	if err != nil {
		return nil, err
	}
	if active == nil || active.Status != "open" || built.Position != nil {
		return Voided{Void: void, Plan: planViewOf(active)}, nil
	}
	hasBuys := false
	for _, t := range remaining {
		hasBuys = hasBuys || (t.Side == "buy" && t.VoidedAt == nil)
	}
	status, eventReason := "cancelled", "成交作废"
	fields := []repository.Field{{Column: "status", Value: status}, {Column: "ended_session", Value: env.Session}, {Column: "end_reason", Value: "成交作废"}}
	if hasBuys {
		status, eventReason = "closed", "成交作废（买入部分作废后持仓为零）"
		_, outcome, err := closeOutcome(*active, built.Closed, DomainTrades(remaining), env)
		if err != nil {
			return nil, err
		}
		fields[0].Value = status
		fields = append(fields, repository.Field{Column: "outcome", Value: outcome})
	}
	updated, err := repository.UpdatePlan(tx, active.ID, fields...)
	if err != nil {
		return nil, err
	}
	if _, err := addEvent(tx, env, updated.ID, status, eventReason, object{"status": "open"}, object{"status": status}, requestID); err != nil {
		return nil, err
	}
	return Voided{Void: void, Plan: planViewOf(&updated)}, nil
}

// closeOutcome is close_outcome of a plan that just ended: as answered and as stored.
func closeOutcome(row model.Plan, closed []account.Closed, trades []account.Trade, env Env) (plan.Outcome, string, error) {
	var sinceStop *int // trading days from the day after the stop was hit to the session
	if row.StopHitSession != nil {
		days := len(calendar.TradingDaysBetween(row.StopHitSession.Time().AddDate(0, 0, 1), env.Session.Time()))
		sinceStop = &days
	}
	out := plan.CloseOutcome(DomainPlan(row), closed, trades, sinceStop)
	text := func(d *basis.Dec) any {
		if d == nil {
			return nil
		}
		return planText(d.Decimal())
	}
	stored, err := planJSON(object{
		"realized_pnl": text(&out.RealizedPnl), "realized_pct": text(out.RealizedPct), "r_multiple": text(out.RMultiple),
		"r_text": out.RText, "exit_reason": out.ExitReason, "stop_delay_sessions": out.StopDelaySessions,
		"entry_in_zone": out.EntryInZone,
	})
	return out, stored, err
}
