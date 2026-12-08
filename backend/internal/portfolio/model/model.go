// Package model holds the rows the portfolio service reads and writes. The JSON tags are the keys of the Python dicts;
// the value types print as Python does.
package model

import (
	"encoding/json"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
)

// Plan is a row of v3_plans, in the column order of plan_repo._PLAN_COLUMNS.
type Plan struct {
	ID                 int64           `json:"id"`
	Session            basis.Date      `json:"session"`
	Ticker             string          `json:"ticker"`
	Status             string          `json:"status"`
	Kind               string          `json:"kind"`
	Origin             string          `json:"origin"`
	EntryType          string          `json:"entry_type"`
	EntryLow           *basis.Dec      `json:"entry_low"`
	EntryHigh          *basis.Dec      `json:"entry_high"`
	Stop               *basis.Dec      `json:"stop"`
	Target1            *basis.Dec      `json:"target1"`
	InitialStop        *basis.Dec      `json:"initial_stop"`
	Atr                *basis.Dec      `json:"atr"`
	Trailing           bool            `json:"trailing"`
	ConfirmedStopOrder *basis.Dec      `json:"confirmed_stop_order"`
	LevelsSource       string          `json:"levels_source"`
	MaxHoldSessions    int             `json:"max_hold_sessions"`
	ValidFrom          basis.Date      `json:"valid_from"`
	ValidUntil         basis.Date      `json:"valid_until"`
	Shares             *int64          `json:"shares"`
	Sizing             json.RawMessage `json:"sizing"`
	Warnings           json.RawMessage `json:"warnings"`
	Thesis             string          `json:"thesis"`
	Invalidation       string          `json:"invalidation"`
	Counter            string          `json:"counter"`
	Refs               json.RawMessage `json:"refs"`
	AgentSession       string          `json:"agent_session"`
	StartSession       *basis.Date     `json:"start_session"`
	ReviewedThrough    *basis.Date     `json:"reviewed_through"`
	StopHitSession     *basis.Date     `json:"stop_hit_session"`
	TargetHitSession   *basis.Date     `json:"target_hit_session"`
	SellInstruction    *string         `json:"sell_instruction"`
	EndedSession       *basis.Date     `json:"ended_session"`
	EndReason          *string         `json:"end_reason"`
	Outcome            json.RawMessage `json:"outcome"`
	ResearchID         *int64          `json:"research_id"`
	SellQuantity       *basis.Dec      `json:"sell_quantity"`
	RotationID         *int64          `json:"rotation_id"`
	FundedByRotationID *int64          `json:"funded_by_rotation_id"`
	StopQuantityStale  bool            `json:"stop_quantity_stale"`
	Target2            *basis.Dec      `json:"target2"`
	Target3            *basis.Dec      `json:"target3"`
	TargetSources      json.RawMessage `json:"target_sources"`
	Stage              int             `json:"stage"`
	TrancheShares      *int64          `json:"tranche_shares"`
	SignalKinds        json.RawMessage `json:"signal_kinds"`
	CreatedAt          basis.Instant   `json:"created_at"`
	UpdatedAt          basis.Instant   `json:"updated_at"`
}

// PlanEvent is a row of v3_plan_events.
type PlanEvent struct {
	ID        int64           `json:"id"`
	PlanID    int64           `json:"plan_id"`
	Session   basis.Date      `json:"session"`
	Event     string          `json:"event"`
	Reason    string          `json:"reason"`
	Before    json.RawMessage `json:"before"`
	After     json.RawMessage `json:"after"`
	Source    string          `json:"source"`
	Refs      json.RawMessage `json:"refs"`
	CreatedAt basis.Instant   `json:"created_at"`
}

// Trade is a row of v3_trades with the time of its void, if any.
type Trade struct {
	ID         int64          `json:"id"`
	RequestID  string         `json:"request_id"`
	Ticker     string         `json:"ticker"`
	Side       string         `json:"side"`
	Quantity   basis.Dec      `json:"quantity"`
	Price      basis.Dec      `json:"price"`
	Fee        basis.Dec      `json:"fee"`
	ExecutedAt basis.Instant  `json:"executed_at"`
	PlanID     *int64         `json:"plan_id"`
	Note       string         `json:"note"`
	VoidedAt   *basis.Instant `json:"voided_at"`
	CreatedAt  basis.Instant  `json:"created_at"`
}

// RecentTrade is a ledger-page trade: with the id and reason of its void.
type RecentTrade struct {
	Trade
	VoidedBy   *int64
	VoidReason *string
}

// CashFlowRow is a cash flow as its insert returns it: without the void.
type CashFlowRow struct {
	ID          int64         `json:"id"`
	RequestID   string        `json:"request_id"`
	Kind        string        `json:"kind"`
	Amount      basis.Dec     `json:"amount"`
	EffectiveAt basis.Instant `json:"effective_at"`
	Note        string        `json:"note"`
	CreatedAt   basis.Instant `json:"created_at"`
}

// CashFlow is a row of v3_cash_flows with the time of its void, if any.
type CashFlow struct {
	ID          int64          `json:"id"`
	RequestID   string         `json:"request_id"`
	Kind        string         `json:"kind"`
	Amount      basis.Dec      `json:"amount"`
	EffectiveAt basis.Instant  `json:"effective_at"`
	Note        string         `json:"note"`
	VoidedAt    *basis.Instant `json:"voided_at"`
	CreatedAt   basis.Instant  `json:"created_at"`
}

// RecentCashFlow is a ledger-page cash flow.
type RecentCashFlow struct {
	CashFlow
	VoidedBy   *int64
	VoidReason *string
}

// Equity is a row of v3_equity.
type Equity struct {
	ID        int64         `json:"id"`
	RequestID string        `json:"request_id"`
	AsOf      basis.Date    `json:"as_of"`
	Equity    basis.Dec     `json:"equity"`
	Note      string        `json:"note"`
	CreatedAt basis.Instant `json:"created_at"`
}

// Void is a row of v3_voids.
type Void struct {
	ID        int64         `json:"id"`
	RequestID string        `json:"request_id"`
	Kind      string        `json:"kind"`
	TargetID  int64         `json:"target_id"`
	Reason    string        `json:"reason"`
	CreatedAt basis.Instant `json:"created_at"`
}

// Bar is the latest revision of one daily bar of price_bars, as far as the portfolio service reads it.
type Bar struct {
	ID        int64
	PriceDate basis.Date
	Close     decimal.Decimal
	Open      decimal.Decimal
	High      decimal.Decimal
	Low       decimal.Decimal
	Volume    int64
}

// HoldingReview is a row of v3_holding_reviews.
type HoldingReview struct {
	ID           int64           `json:"id"`
	PlanID       int64           `json:"plan_id"`
	Session      basis.Date      `json:"session"`
	Verdict      string          `json:"verdict"`
	Reasons      string          `json:"reasons"`
	Counter      string          `json:"counter"`
	Refs         json.RawMessage `json:"refs"`
	AgentSession string          `json:"agent_session"`
	CreatedAt    basis.Instant   `json:"created_at"`
	UpdatedAt    basis.Instant   `json:"updated_at"`
}
