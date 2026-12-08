// Package brief renders the daily brief as facts/brief.py does: string assembly only, everything comes in through
// View. This file holds the view's types; facts assembles them from the database.
package brief

import (
	"encoding/json"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/domain/regime"
)

// View is everything render_brief reads (facts/view.py's brief_view). A field's type says what Python holds there: a
// float64 for a float, a decimal for a Decimal. That decides both the printed digits and the stored jsonb.
type View struct {
	Session      indicators.Date `json:"session"`
	AsOf         time.Time       `json:"as_of"` // Beijing time
	FirstRun     bool            `json:"first_run"`
	TodayActions []Action        `json:"today_actions"`
	Summary      *string         `json:"summary"`
	Changes      *Changes        `json:"changes"`
	Market       Market          `json:"market"`
	Holdings     []Holding       `json:"holdings"`
	Signals      []Signal        `json:"signals"`
	PendingPlans []PendingPlan   `json:"pending_plans"`
	Watchlist    []WatchRow      `json:"watchlist"`
	Stats        []Stat          `json:"stats"`
	Account      *Account        `json:"account"`
	Coverage     Coverage        `json:"coverage"`
	Unresolved   Unresolved      `json:"unresolved"`
	Footer       Footer          `json:"footer"`
}

// Action is one holding's operation for the next session.
type Action struct {
	PlanID        int64            `json:"plan_id"`
	Ticker        string           `json:"ticker"`
	Kind          string           `json:"kind"`
	Text          string           `json:"text"`
	Stop          *decimal.Decimal `json:"stop"`
	Quantity      decimal.Decimal  `json:"quantity"`
	Reason        *string          `json:"reason"`
	SellQuantity  *decimal.Decimal `json:"sell_quantity"`
	StaleQuantity bool             `json:"stale_quantity"`
}

// Changes are the sentences of 「和昨天比变了什么」.
type Changes struct {
	NewPlans       []string `json:"new_plans"`
	EndedPlans     []string `json:"ended_plans"`
	HoldingChanges []string `json:"holding_changes"`
	Trends         []string `json:"trends"`
}

// Macro is one series' latest value and change; the decimals are written normalised, as Python stores them.
type Macro struct {
	Value      decimal.Decimal  `json:"value"`
	ObsDate    string           `json:"obs_date"`
	Change     *decimal.Decimal `json:"change"`
	ChangeFrom *string          `json:"change_from"`
}

// ETFRow is one row of the ETF table.
type ETFRow struct {
	ETF   string   `json:"etf"`
	Ret20 *float64 `json:"ret20"`
	RS20  *float64 `json:"rs20"`
	RS60  *float64 `json:"rs60"`
	State *string  `json:"state"`
}

// Market is facts/market.py's market view, stored as v3_runs.market.
type Market struct {
	Session     indicators.Date                   `json:"session"`
	CalcVersion string                            `json:"calc_version"`
	Label       string                            `json:"label"`
	Breadth     indicators.BreadthView            `json:"breadth"`
	Sectors     map[string]*indicators.SectorView `json:"sectors"`
	Macro       map[string]*Macro                 `json:"macro"`
	Inputs      regime.Record                     `json:"inputs"`
	RegimeTier  string                            `json:"regime_tier"`
	SPYRet20    *float64                          `json:"spy_ret20"`
	ETFTable    []ETFRow                          `json:"etf_table"`
}

// NextAction is the operation shown on a holding row.
type NextAction struct {
	Kind          string           `json:"kind"`
	Text          string           `json:"text"`
	Stop          *decimal.Decimal `json:"stop"`
	Reason        *string          `json:"reason"`
	SellQuantity  *decimal.Decimal `json:"sell_quantity"`
	StaleQuantity bool             `json:"stale_quantity"`
}

// Target is the next target of a staged exit.
type Target struct {
	Number int             `json:"number"`
	Price  decimal.Decimal `json:"price"`
	Pct    *float64        `json:"pct"`
}

// Review is the agent's holding-review conclusion.
type Review struct {
	Verdict string `json:"verdict"`
	Reasons string `json:"reasons"`
}

// Holding is one holdings row. A row with Error carries only its ticker; Stage and the fields after it are set on a
// holding with an active plan.
type Holding struct {
	Ticker          string           `json:"ticker"`
	Error           string           `json:"error"`
	Quantity        *decimal.Decimal `json:"quantity"`
	AvgCost         *decimal.Decimal `json:"avg_cost"`
	LastClose       *float64         `json:"last_close"`
	PnLPct          *float64         `json:"pnl_pct"`
	Stop            *decimal.Decimal `json:"stop"`
	ToStopPct       *float64         `json:"to_stop_pct"`
	PlanID          *int64           `json:"plan_id"`
	Kind            *string          `json:"kind"`
	Trailing        bool             `json:"trailing"`
	UnrealizedPnL   *float64         `json:"unrealized_pnl"`
	NextAction      *NextAction      `json:"next_action"`
	StopOrderStatus string           `json:"stop_order_status"`
	Review          *Review          `json:"review"`
	Stage           *int             `json:"stage"`
	NextTarget      *Target          `json:"next_target"`
	TrendText       *string          `json:"trend_text"`
	Warning         *string          `json:"warning"`
	EarningsNote    string           `json:"earnings_note"`
}

// Record is the row as v3_runs.holdings stores it: the keys Python's dict has, and no others.
func (h Holding) Record() map[string]any {
	if h.Error != "" {
		return map[string]any{"ticker": h.Ticker, "error": h.Error}
	}
	row := map[string]any{
		"ticker": h.Ticker, "quantity": h.Quantity, "avg_cost": h.AvgCost, "last_close": h.LastClose,
		"pnl_pct": h.PnLPct, "stop": h.Stop, "to_stop_pct": h.ToStopPct, "plan_id": h.PlanID, "kind": h.Kind,
		"trailing": h.Trailing, "unrealized_pnl": h.UnrealizedPnL, "held_sessions": nil, "next_action": h.NextAction,
		"stop_order_status": h.StopOrderStatus, "review": h.Review,
	}
	if h.Stage != nil {
		row["stage"], row["next_target"], row["trend_text"], row["warning"] = h.Stage, h.NextTarget, h.TrendText, h.Warning
	}
	if h.EarningsNote != "" {
		row["earnings_note"] = h.EarningsNote
	}
	return row
}

// Signal is one stock's buy signals of the day.
type Signal struct {
	Ticker      string           `json:"ticker"`
	Kinds       []string         `json:"kinds"`
	KindTexts   []string         `json:"kind_texts"`
	Close       decimal.Decimal  `json:"close"`
	Stop        *decimal.Decimal `json:"stop"`
	Outcome     *string          `json:"outcome"`
	OutcomeText *string          `json:"outcome_text"`
	Reason      *string          `json:"reason"`
	PlanID      *int64           `json:"plan_id"`
}

// Reference is the backtest reference of a pending plan (facts/backtest_view.py's contract shape).
type Reference struct {
	Status     string            `json:"status"` // ok / no_run / stale_params / insufficient
	Note       *string           `json:"note"`
	Run        *ReferenceRun     `json:"run"`
	Kind       *string           `json:"kind"`
	KindText   *string           `json:"kind_text"`
	Level      *string           `json:"level"`
	LevelText  *string           `json:"level_text"`
	Optimistic bool              `json:"optimistic"`
	Stats      *ReferenceStats   `json:"stats"`
	Control    *ReferenceControl `json:"control"`
	Others     []ReferenceOther  `json:"others"`
}

// ReferenceRun is the backtest run a reference comes from.
type ReferenceRun struct {
	ID      int64   `json:"id"`
	Through *string `json:"through"`
	Stale   bool    `json:"stale"`
}

// ReferenceStats are the signal group's numbers, as the run's summary stores them.
type ReferenceStats struct {
	Signals *int    `json:"signals"`
	Filled  *int    `json:"filled"`
	WinRate *string `json:"win_rate"`
	AvgR    *string `json:"avg_r"`
}

// ReferenceControl is the control group of the reference.
type ReferenceControl struct {
	LevelText *string `json:"level_text"`
	Filled    *int    `json:"filled"`
	AvgR      *string `json:"avg_r"`
	Ret20     *string `json:"ret20"`
	EdgeR     *string `json:"edge_r"`
	EdgeRet20 *string `json:"edge_ret20"`
}

// ReferenceOther is the reference of a plan's further signal kind.
type ReferenceOther struct {
	Kind      string  `json:"kind"`
	KindText  string  `json:"kind_text"`
	Level     *string `json:"level"`
	LevelText *string `json:"level_text"`
	Signals   int     `json:"signals"`
	AvgR      *string `json:"avg_r"`
}

// PendingPlan is one plan waiting for entry.
type PendingPlan struct {
	Ticker      string           `json:"ticker"`
	Day         int              `json:"day"`
	EntryLow    *decimal.Decimal `json:"entry_low"`
	EntryHigh   *decimal.Decimal `json:"entry_high"`
	Stop        *decimal.Decimal `json:"stop"`
	Target1     *decimal.Decimal `json:"target1"`
	Target2     *decimal.Decimal `json:"target2"`
	Target3     *decimal.Decimal `json:"target3"`
	Shares      *int             `json:"shares"`
	ValidUntil  indicators.Date  `json:"valid_until"`
	MissingBar  bool             `json:"missing_bar"`
	SignalKinds []string         `json:"signal_kinds"`
	ShortAmount *decimal.Decimal `json:"short_amount"`
	Reference   *Reference       `json:"reference"`
}

// Side is the nearest key level above or below the close.
type Side struct {
	Price string           `json:"price"`
	Text  string           `json:"text"`
	Pct   *decimal.Decimal `json:"pct"`
}

// WatchRow is one stock of the watchlist overview.
type WatchRow struct {
	Ticker    string   `json:"ticker"`
	Role      string   `json:"role"`
	Industry  *string  `json:"industry"`
	Status    string   `json:"status"`
	Trend     string   `json:"trend"`
	TrendText string   `json:"trend_text"`
	Signals   []string `json:"signals"`
	Above     *Side    `json:"above"`
	Below     *Side    `json:"below"`
}

// Horizon scores a signal kind a number of days later.
type Horizon struct {
	Days string           `json:"days"`
	N    int              `json:"n"`
	Wins int              `json:"wins"`
	Mean *decimal.Decimal `json:"mean"`
}

// Stat is one signal kind's score; Horizons keep the configured order.
type Stat struct {
	Kind       string    `json:"kind"`
	Text       string    `json:"text"`
	Count      int       `json:"count"`
	Sufficient bool      `json:"sufficient"`
	Horizons   []Horizon `json:"horizons"`
}

// Exposure is the share of equity in open positions against the cap (facts/exposure.py).
type Exposure struct {
	Pct        *indicators.Dec `json:"pct"`
	Cap        indicators.Dec  `json:"cap"`
	Room       *indicators.Dec `json:"room"`
	Incomplete bool            `json:"incomplete"`
}

// Account is the account section.
type Account struct {
	Cash          *decimal.Decimal `json:"cash"`
	Equity        *decimal.Decimal `json:"equity"`
	UnrealizedPnL *decimal.Decimal `json:"unrealized_pnl"`
	RealizedPnL   *decimal.Decimal `json:"realized_pnl"`
	CashNegative  bool             `json:"cash_negative"`
	Notes         []string         `json:"notes"`
	Exposure      *Exposure        `json:"exposure"`
}

// Missing is a target a family did not get.
type Missing struct {
	Target string  `json:"target"`
	Reason *string `json:"reason"`
}

// Family is what one fetch family got.
type Family struct {
	Total   int       `json:"total"`
	OK      int       `json:"ok"`
	Missing []Missing `json:"missing"`
	Skipped *string   `json:"skipped"`
}

// Coverage is facts/coverage.py's record, stored as v3_runs.coverage.
type Coverage struct {
	Families    map[string]*Family `json:"families"`
	MissingBars []string           `json:"missing_bars"`
}

// Unresolved is what the day could not settle.
type Unresolved struct {
	MissingBars []string `json:"missing_bars"`
	Agenda      []string `json:"agenda"`
	Signals     []string `json:"signals"`
}

// Footer names the model that confirmed the day, when there was one.
type Footer struct {
	Runtime        *string                `json:"runtime"`
	Provider       *string                `json:"provider"`
	Model          *string                `json:"model"`
	Usage          map[string]json.Number `json:"usage"`
	ElapsedSeconds *int                   `json:"elapsed_seconds"`
	Note           *string                `json:"note"`
}
