// Package model holds the rows the research service reads and writes. Money and prices are decimals, DATE columns are
// 00:00 UTC of that day, jsonb columns are the raw JSON.
package model

import (
	"encoding/json"
	"time"

	"github.com/shopspring/decimal"
)

// Run is a v3_runs row. On insert the jsonb fields take any value (marshalled canonically).
type Run struct {
	ID         int64
	RunID      string
	Session    time.Time
	Trigger    string
	Status     string // ok / error
	Error      *string
	Market     json.RawMessage
	Factors    json.RawMessage
	Coverage   json.RawMessage
	Holdings   json.RawMessage
	Dropped    json.RawMessage
	DraftMD    string
	StartedAt  time.Time
	FinishedAt time.Time
	CreatedAt  time.Time
}

// Checkup is a v3_checkups row.
type Checkup struct {
	ID        int64
	RunID     string
	Session   time.Time
	Ticker    string
	Role      string
	Status    string
	Trend     string
	Body      json.RawMessage
	CreatedAt time.Time
}

// Signal is a v3_signals row.
type Signal struct {
	ID            int64
	Ticker        string
	Session       time.Time
	Kind          string
	Close         decimal.Decimal
	Stop          *decimal.Decimal
	Outcome       *string
	OutcomeReason *string
	PlanID        *int64
	Ret5          *decimal.Decimal
	Ret10         *decimal.Decimal
	Ret20         *decimal.Decimal
	CreatedAt     time.Time
}

// SignalStat counts a signal kind's returns at one horizon.
type SignalStat struct {
	Kind    string
	Horizon int
	Count   int
	N       int
	Wins    int
	Mean    *decimal.Decimal
}

// Plan is a v3_plans row.
type Plan struct {
	ID                 int64
	Session            time.Time
	Ticker             string
	Status             string
	Kind               string
	Origin             string
	EntryType          string
	EntryLow           *decimal.Decimal
	EntryHigh          *decimal.Decimal
	Stop               *decimal.Decimal
	Target1            *decimal.Decimal
	InitialStop        *decimal.Decimal
	ATR                *decimal.Decimal
	Trailing           bool
	ConfirmedStopOrder *decimal.Decimal
	LevelsSource       string
	MaxHoldSessions    int
	ValidFrom          time.Time
	ValidUntil         time.Time
	Shares             *int
	Sizing             json.RawMessage
	Warnings           json.RawMessage
	Thesis             string
	Invalidation       string
	Counter            string
	Refs               json.RawMessage
	AgentSession       *string
	StartSession       *time.Time
	ReviewedThrough    *time.Time
	StopHitSession     *time.Time
	TargetHitSession   *time.Time
	SellInstruction    *string
	EndedSession       *time.Time
	EndReason          *string
	Outcome            json.RawMessage
	ResearchID         *int64
	SellQuantity       *decimal.Decimal
	RotationID         *int64
	FundedByRotationID *int64
	StopQuantityStale  bool
	Target2            *decimal.Decimal
	Target3            *decimal.Decimal
	TargetSources      json.RawMessage // nil is SQL NULL
	Stage              int
	TrancheShares      *int
	SignalKinds        json.RawMessage // nil is SQL NULL
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// PlanEvent is a v3_plan_events row.
type PlanEvent struct {
	ID        int64
	PlanID    int64
	Session   time.Time
	Event     string
	Reason    string
	Before    json.RawMessage
	After     json.RawMessage
	Source    string
	Refs      json.RawMessage
	CreatedAt time.Time
}

// NewPlanEvent is an event to append; Before and After may hold decimals and dates.
type NewPlanEvent struct {
	PlanID  int64
	Session time.Time
	Event   string
	Reason  string
	Before  map[string]any
	After   map[string]any
	Source  string
	Refs    []string // the citations of an agent change; none for the host
}

// Trade is a ledger trade; VoidedAt comes from v3_voids.
type Trade struct {
	ID         int64
	Ticker     string
	Side       string
	Quantity   decimal.Decimal
	Price      decimal.Decimal
	Fee        decimal.Decimal
	ExecutedAt time.Time
	PlanID     *int64
	Note       string
	VoidedAt   *time.Time
}

// CashFlow is a v3_cash_flows row with its void.
type CashFlow struct {
	ID          int64
	Kind        string
	Amount      decimal.Decimal
	EffectiveAt time.Time
	Note        string
	VoidedAt    *time.Time
}

// Equity is a reported account equity.
type Equity struct {
	ID     int64
	AsOf   time.Time
	Equity decimal.Decimal
}

// HoldingReview is the agent's verdict on a holding for one session.
type HoldingReview struct {
	ID      int64
	PlanID  int64
	Session time.Time
	Verdict string
	Reasons string
	Counter string
}

// Brief is the stored brief of a session (read only here).
type Brief struct {
	Session        time.Time
	RunID          *string
	Status         string
	Error          *string
	Agenda         json.RawMessage
	Summary        *string
	Runtime        *string
	Provider       *string
	Model          *string
	Usage          json.RawMessage
	ElapsedSeconds *int
}

// WatchlistItem is a watchlist_items row.
type WatchlistItem struct {
	Ticker    string
	Status    string // active / paused / archived
	Thesis    *string
	Tags      []string
	Industry  *string
	ChainNote *string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Filing is one indexed SEC filing.
type Filing struct {
	ID              int64
	Ticker          string
	Form            string
	FilingDate      time.Time
	AccessionNumber string
	PrimaryDocument string
	AcceptedAt      *time.Time
	Items           []string // nil when unknown
}

// Sector is the latest classification of a stock.
type Sector struct {
	Ticker         string
	SIC            *string
	SICDescription *string
	Group          *string
}

// Macro is one observation of a series.
type Macro struct {
	Date  time.Time
	Value decimal.Decimal
}

// Earnings is one answer about the next earnings date.
type Earnings struct {
	ID        string
	Status    string
	Date      *time.Time
	Source    string
	FetchedAt time.Time
}

// BacktestRun is a finished replay.
type BacktestRun struct {
	ID         int64
	Through    *time.Time
	Params     json.RawMessage
	Summary    json.RawMessage
	Report     json.RawMessage
	FinishedAt *time.Time
}
