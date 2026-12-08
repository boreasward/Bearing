package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/account"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/plan"
	"github.com/boreasward/Bearing/backend/internal/domain/signals"
	"github.com/boreasward/Bearing/backend/internal/portfolio/model"
	"github.com/boreasward/Bearing/backend/internal/portfolio/repository"
)

// CardLevels are the price levels of a card, as stored.
type CardLevels struct {
	EntryLow  *basis.Dec `json:"entry_low"`
	EntryHigh *basis.Dec `json:"entry_high"`
	Stop      *basis.Dec `json:"stop"`
	Target1   *basis.Dec `json:"target1"`
	Target2   *basis.Dec `json:"target2"`
	Target3   *basis.Dec `json:"target3"`
}

// CardPosition is the holding of an open plan, rounded for display.
type CardPosition struct {
	Quantity      basis.Dec  `json:"quantity"`
	AvgCost       basis.Dec  `json:"avg_cost"`
	LastClose     *basis.Dec `json:"last_close"`
	UnrealizedPnl *basis.Dec `json:"unrealized_pnl"`
	UnrealizedPct *basis.Dec `json:"unrealized_pct"`
}

// Card is one plan card (routes/plans.plan_card).
type Card struct {
	PlanID             int64           `json:"plan_id"`
	Ticker             string          `json:"ticker"`
	Status             string          `json:"status"`
	Kind               string          `json:"kind"`
	Levels             CardLevels      `json:"levels"`
	TargetSources      json.RawMessage `json:"target_sources"`
	Stage              int             `json:"stage"`
	TrancheShares      *int64          `json:"tranche_shares"`
	SignalKinds        []any           `json:"signal_kinds"`
	SignalKindTexts    []any           `json:"signal_kind_texts"`
	Short              bool            `json:"short"`
	ShortAmount        json.RawMessage `json:"short_amount"`
	SellInstruction    *string         `json:"sell_instruction"`
	SellQuantity       *basis.Dec      `json:"sell_quantity"`
	InitialStop        *basis.Dec      `json:"initial_stop"`
	Trailing           bool            `json:"trailing"`
	Shares             *int64          `json:"shares"`
	ValidFrom          basis.Date      `json:"valid_from"`
	ValidUntil         basis.Date      `json:"valid_until"`
	StartSession       *basis.Date     `json:"start_session"`
	NextAction         *plan.Action    `json:"next_action"`
	Position           *CardPosition   `json:"position"`
	HeldSessions       *int            `json:"held_sessions"`
	StopOrderStatus    string          `json:"stop_order_status"`
	ConfirmedStopOrder *basis.Dec      `json:"confirmed_stop_order"`
	Outcome            json.RawMessage `json:"outcome"`
	Thesis             string          `json:"thesis"`
	CreatedAt          basis.Instant   `json:"created_at"`
	EndedSession       *basis.Date     `json:"ended_session"`
	EndReason          *string         `json:"end_reason"`
	CloseAboveEntry    bool            `json:"close_above_entry"`
	MissingBar         bool            `json:"missing_bar"`
	StopQuantityStale  bool            `json:"stop_quantity_stale"`
	Warnings           []any           `json:"warnings"`
}

func decimalOf(d *basis.Dec) *decimal.Decimal {
	if d == nil {
		return nil
	}
	v := d.Decimal()
	return &v
}

func cent(d *basis.Dec) *decimal.Decimal {
	if d == nil {
		return nil
	}
	v := basis.Cent(d.Decimal())
	return &v
}

func quantityValue(d *basis.Dec) *basis.Dec {
	if d == nil {
		return nil
	}
	v := basis.QuantityValue(d.Decimal())
	return &v
}

// DomainPlan is the part of a plan row the pure functions read.
func DomainPlan(row model.Plan) plan.Plan {
	out := plan.Plan{
		Kind: row.Kind, EntryLow: decimalOf(row.EntryLow), EntryHigh: decimalOf(row.EntryHigh), Stop: decimalOf(row.Stop),
		InitialStop: decimalOf(row.InitialStop), Target1: decimalOf(row.Target1), Target2: decimalOf(row.Target2),
		Target3: decimalOf(row.Target3), ATR: decimalOf(row.Atr), ConfirmedStopOrder: decimalOf(row.ConfirmedStopOrder),
		Shares: row.Shares, Stage: row.Stage, TrancheShares: row.TrancheShares, SellInstruction: row.SellInstruction,
		SellQuantity: decimalOf(row.SellQuantity), StopQuantityStale: row.StopQuantityStale,
		ValidFrom: row.ValidFrom.Time(), ValidUntil: row.ValidUntil.Time(),
	}
	if row.StartSession != nil {
		out.StartSession = row.StartSession.Time()
	}
	if row.StopHitSession != nil {
		hit := row.StopHitSession.Time()
		out.StopHitSession = &hit
	}
	return out
}

// shown is the plan with the stop prices rounded to the cent, as the user sees them.
func shown(row model.Plan) plan.Plan {
	out := DomainPlan(row)
	out.Stop, out.ConfirmedStopOrder = cent(row.Stop), cent(row.ConfirmedStopOrder)
	return out
}

// stopOrderStatus is facts.holdings.stop_order_status.
func stopOrderStatus(row model.Plan) string {
	switch {
	case row.ConfirmedStopOrder == nil:
		return "none"
	case row.Stop != nil && row.ConfirmedStopOrder.Decimal().Cmp(row.Stop.Decimal()) < 0:
		return "needs_raise"
	}
	return "confirmed"
}

// position builds the ticker's open position; a ticker whose trades do not add up has none.
func position(tx *gorm.DB, env Env, ticker string, trades []model.Trade) (*account.Position, error) {
	splits, err := repository.SplitEvents(tx, ticker, env.CutoffAt)
	if err != nil {
		return nil, err
	}
	book, err := account.Build(DomainTrades(trades), splits)
	var invalid *account.PositionError
	if errors.As(err, &invalid) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return book.Position, nil
}

func stringList(raw json.RawMessage) ([]string, error) {
	out := []string{}
	if len(raw) == 0 || string(raw) == "null" {
		return out, nil
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("not a list of strings: %s", raw)
	}
	return out, nil
}

// storedList is a stored JSON list with its elements as they are, each number keeping its literal.
func storedList(raw json.RawMessage) ([]any, error) {
	out := []any{}
	if len(raw) == 0 || string(raw) == "null" {
		return out, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&out); err != nil {
		return nil, fmt.Errorf("not a list: %s", raw)
	}
	return out, nil
}

// PlanCard assembles the card of one plan.
func PlanCard(tx *gorm.DB, env Env, row model.Plan) (Card, error) {
	bars, err := repository.ReadBars(tx, row.Ticker, env.Session, env.CutoffAt, repository.BarLimit)
	if err != nil {
		return Card{}, err
	}
	var lastClose *decimal.Decimal
	if len(bars) > 0 {
		value, err := basis.CloseValue(bars[len(bars)-1].Close)
		if err != nil {
			return Card{}, err
		}
		lastClose = &value
	}
	trades, err := repository.Trades(tx, row.Ticker)
	if err != nil {
		return Card{}, err
	}
	held, err := position(tx, env, row.Ticker, trades)
	if err != nil {
		return Card{}, err
	}
	missingToday := len(bars) == 0 || bars[len(bars)-1].PriceDate != env.Session

	card := Card{
		PlanID: row.ID, Ticker: row.Ticker, Status: row.Status, Kind: row.Kind,
		Levels:        CardLevels{row.EntryLow, row.EntryHigh, row.Stop, row.Target1, row.Target2, row.Target3},
		TargetSources: row.TargetSources, Stage: row.Stage, TrancheShares: row.TrancheShares,
		SignalKindTexts: []any{}, SellInstruction: row.SellInstruction, SellQuantity: quantityValue(row.SellQuantity),
		InitialStop: row.InitialStop, Trailing: row.Trailing, Shares: row.Shares, ValidFrom: row.ValidFrom,
		ValidUntil: row.ValidUntil, StartSession: row.StartSession, StopOrderStatus: stopOrderStatus(row),
		ConfirmedStopOrder: row.ConfirmedStopOrder, Outcome: row.Outcome, Thesis: row.Thesis, CreatedAt: row.CreatedAt,
		EndedSession: row.EndedSession, EndReason: row.EndReason, StopQuantityStale: row.StopQuantityStale, Warnings: []any{},
		CloseAboveEntry: row.Status == "pending" && row.EntryHigh != nil && lastClose != nil && lastClose.Cmp(row.EntryHigh.Decimal()) > 0,
		MissingBar:      row.Status == "pending" && missingToday,
	}
	if len(card.Outcome) == 0 || string(card.Outcome) == "null" {
		card.Outcome = json.RawMessage(`{}`)
	}
	if card.SignalKinds, err = storedList(row.SignalKinds); err != nil {
		return Card{}, err
	}
	for _, kind := range card.SignalKinds { // SIGNAL_TEXT.get(kind, kind): what has no name is itself
		if name, ok := kind.(string); ok {
			kind = signals.NameOf(name)
		}
		card.SignalKindTexts = append(card.SignalKindTexts, kind)
	}
	var sizing map[string]json.RawMessage
	if len(row.Sizing) > 0 && json.Unmarshal(row.Sizing, &sizing) == nil {
		card.Short = truthy(sizing["short"])
		card.ShortAmount = sizing["short_amount"]
	}
	if len(row.Warnings) > 0 && string(row.Warnings) != "null" {
		if err := json.Unmarshal(row.Warnings, &card.Warnings); err != nil {
			return Card{}, fmt.Errorf("warnings of plan %d: %w", row.ID, err)
		}
	}
	if row.Status == "open" && held != nil {
		cp := CardPosition{Quantity: basis.QuantityValue(held.Quantity), AvgCost: basis.PriceValue(held.AvgCost)}
		if lastClose != nil {
			price := basis.PriceValue(*lastClose)
			pnl := basis.MoneyValue(basis.Mul(held.Quantity, basis.Sub(*lastClose, held.AvgCost)))
			pct := basis.D(basis.Sub(basis.MustQuo(*lastClose, held.AvgCost), basis.FromInt(1)))
			cp.LastClose, cp.UnrealizedPnl, cp.UnrealizedPct = &price, &pnl, &pct
		}
		card.Position = &cp
		quantity := held.Quantity
		action := plan.NextAction(shown(row), &quantity, missingToday)
		if action.Kind == "target_sell" && action.SellQuantity != nil {
			action.SellQuantity = quantityValue(action.SellQuantity)
		}
		card.NextAction = &action
	}
	if row.Status == "open" && row.StartSession != nil {
		sessions := plan.HeldSessions(row.StartSession.Time(), env.Session.Time())
		card.HeldSessions = &sessions
	}
	return card, nil
}

// truthy is bool(value) of a decoded JSON value.
func truthy(raw json.RawMessage) bool {
	var value any
	if len(raw) == 0 || json.Unmarshal(raw, &value) != nil {
		return false
	}
	switch v := value.(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != ""
	case float64:
		return v != 0
	case []any:
		return len(v) > 0
	case map[string]any:
		return len(v) > 0
	}
	return true
}

// The groups of GET /api/plans, in the order the error message names them.
var (
	GroupNames = []string{"holdings", "pending", "ended"}
	Groups     = map[string][]string{"holdings": {"open"}, "pending": {"pending"}, "ended": plan.Ended}
)

// PlanList is the body of GET /api/plans.
type PlanList struct {
	Plans []Card `json:"plans"`
}

// ListPlans is the cards of one group, newest first.
func ListPlans(tx *gorm.DB, env Env, group string, limit int) (PlanList, error) {
	rows, err := repository.PlansByStatus(tx, Groups[group], limit)
	if err != nil {
		return PlanList{}, err
	}
	out := PlanList{Plans: []Card{}}
	for _, row := range rows {
		card, err := PlanCard(tx, env, row)
		if err != nil {
			return PlanList{}, err
		}
		out.Plans = append(out.Plans, card)
	}
	return out, nil
}

// EventRow is a change record of the plan page.
type EventRow struct {
	Session   basis.Date      `json:"session"`
	Event     string          `json:"event"`
	Reason    string          `json:"reason"`
	Before    json.RawMessage `json:"before"`
	After     json.RawMessage `json:"after"`
	Source    string          `json:"source"`
	CreatedAt basis.Instant   `json:"created_at"`
}

// PlanDetail is GET /api/plans/{id}: the card with the change records.
type PlanDetail struct {
	Card
	Events []EventRow `json:"events"`
}

// PlanByID reads a plan; a missing one is unknown_plan.
func PlanByID(tx *gorm.DB, id int64) (model.Plan, error) {
	row, err := repository.Plan(tx, id)
	if err != nil {
		return model.Plan{}, err
	}
	if row == nil {
		return model.Plan{}, refused("unknown_plan")
	}
	return *row, nil
}

// ReadPlanDetail assembles the plan page.
func ReadPlanDetail(tx *gorm.DB, env Env, id int64) (PlanDetail, error) {
	row, err := PlanByID(tx, id)
	if err != nil {
		return PlanDetail{}, err
	}
	card, err := PlanCard(tx, env, row)
	if err != nil {
		return PlanDetail{}, err
	}
	events, err := repository.Events(tx, id)
	if err != nil {
		return PlanDetail{}, err
	}
	out := PlanDetail{Card: card, Events: []EventRow{}}
	for _, e := range events {
		out.Events = append(out.Events, EventRow{e.Session, e.Event, e.Reason, e.Before, e.After, e.Source, e.CreatedAt})
	}
	return out, nil
}
