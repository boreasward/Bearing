package execport

// execution/plan_levels.py: rule levels, validity, earnings flags, sizing. Levels are rounded to cents, half up.

import (
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/calendar"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
)

const (
	ValidSessions        = 3
	earningsWarnSessions = 10
)

var (
	entryATR  = decimal.New(5, -1)
	stopATR   = decimal.New(2, 0)
	targetATR = decimal.New(4, 0)
)

// Cent rounds to the cent, half up.
func Cent(d decimal.Decimal) decimal.Decimal { return indicators.HalfUp(d, 2) }

// Levels are the rule levels of a plan.
type Levels struct {
	EntryLow  decimal.Decimal
	EntryHigh decimal.Decimal
	Stop      decimal.Decimal
	Target1   decimal.Decimal
}

// RuleLevels is rule_levels: entry band ±0.5 ATR around the reference close, stop 2 ATR below, target1 4 ATR above.
func RuleLevels(ref, atr decimal.Decimal) Levels {
	band := indicators.Mul(entryATR, atr)
	return Levels{
		EntryLow:  Cent(indicators.Sub(ref, band)),
		EntryHigh: Cent(indicators.Add(ref, band)),
		Stop:      Cent(indicators.Sub(ref, indicators.Mul(stopATR, atr))),
		Target1:   Cent(indicators.Add(ref, indicators.Mul(targetATR, atr))),
	}
}

// Validity is the first and last session the plan may fill in: T+1 through T+sessions.
func Validity(signalDate time.Time, sessions int) (from, until time.Time) {
	return calendar.AddTradingDays(signalDate, 1), calendar.AddTradingDays(signalDate, sessions)
}

// Earnings is the next earnings date known at the cutoff.
type Earnings struct {
	Status string
	Date   *time.Time
}

// EarningsFlags returns (invalid reasons, warnings); row is nil when nothing is stored.
func EarningsFlags(row *Earnings, signalDate, validFrom, validUntil time.Time) (invalid, warnings []string) {
	invalid, warnings = []string{}, []string{}
	if row == nil || row.Status != "known" || row.Date == nil {
		return invalid, []string{"earnings_unknown"}
	}
	on := *row.Date
	switch {
	case !on.Before(validFrom) && !on.After(validUntil):
		invalid = []string{"earnings_in_validity"}
	case on.Before(signalDate):
		warnings = []string{"earnings_unknown"}
	case !on.After(calendar.AddTradingDays(signalDate, earningsWarnSessions)):
		warnings = []string{"earnings_within_10d"}
	}
	return invalid, warnings
}

// SizingParams are WorkbenchConfig's position-sizing parameters.
type SizingParams struct {
	RiskPct   float64
	SingleCap float64
	TotalCap  float64
}

// Snapshot is the equity a plan is sized with (account.sizing_snapshot).
type Snapshot struct {
	ID     *int64
	AsOf   time.Time
	Equity decimal.Decimal
	Source string // ledger / reconciliation
}

// SizeInput are size()'s keyword arguments.
type SizeInput struct {
	Snapshot    *Snapshot
	RefPrice    decimal.Decimal
	Stop        decimal.Decimal
	EntryHigh   decimal.Decimal
	TickerValue decimal.Decimal
	TotalValue  decimal.Decimal
	Cash        *decimal.Decimal
	Params      SizingParams
}

// Sizing is the dict size() returns, in its key order.
type Sizing struct {
	Equity       *indicators.Dec  `json:"equity"`
	SnapshotID   *int64           `json:"snapshot_id"`
	SnapshotAsOf *indicators.Date `json:"snapshot_as_of"`
	RiskPct      float64          `json:"risk_pct"`
	SingleCap    float64          `json:"single_cap"`
	TotalCap     float64          `json:"total_cap"`
	PerShareRisk indicators.Dec   `json:"per_share_risk"`
	RiskAmount   *indicators.Dec  `json:"risk_amount"`
	Shares       *int             `json:"shares"`
	AppliedCap   *string          `json:"applied_cap"`
	Short        bool             `json:"short"`
	ShortAmount  *indicators.Dec  `json:"short_amount"`
	Status       string           `json:"status"` // no_equity / no_room / sized / capped
}

// Size is the smaller of the risk budget and the single-name cap. The total cap and cash do not lower the count: Short
// and ShortAmount say by how much money buying it would exceed them. RefPrice must differ from Stop.
func Size(in SizeInput) (Sizing, []string) {
	perShare := indicators.Sub(in.RefPrice, in.Stop)
	out := Sizing{RiskPct: in.Params.RiskPct, SingleCap: in.Params.SingleCap, TotalCap: in.Params.TotalCap,
		PerShareRisk: indicators.Dec(perShare), Status: "no_equity"}
	if in.Snapshot == nil {
		return out, []string{}
	}
	equity := in.Snapshot.Equity
	riskAmount := indicators.Mul(equity, indicators.FromFloat(in.Params.RiskPct))
	room := indicators.Sub(indicators.Mul(equity, indicators.FromFloat(in.Params.SingleCap)), in.TickerValue)
	shares := int(indicators.Div(riskAmount, perShare).Floor().IntPart())
	applied := "risk"
	if single := int(indicators.Div(room, in.EntryHigh).Floor().IntPart()); single < shares {
		shares, applied = single, "single"
	}
	var shortAmount *decimal.Decimal
	invalid := []string{}
	status := "capped"
	if applied == "risk" {
		status = "sized"
	}
	if shares > 0 {
		cost := indicators.Mul(indicators.Int(int64(shares)), in.EntryHigh)
		biggest := indicators.Sub(indicators.Add(in.TotalValue, cost),
			indicators.Mul(equity, indicators.FromFloat(in.Params.TotalCap)))
		if in.Cash != nil {
			if gap := indicators.Sub(cost, *in.Cash); gap.GreaterThan(biggest) {
				biggest = gap
			}
		}
		if biggest.Sign() > 0 {
			shortAmount = &biggest
		}
	} else {
		invalid, status = []string{"no_room"}, "no_room"
	}
	asOf := indicators.Date(in.Snapshot.AsOf)
	out.Equity, out.SnapshotID, out.SnapshotAsOf = indicators.DecPtr(&equity), in.Snapshot.ID, &asOf
	out.RiskAmount, out.Shares, out.AppliedCap = indicators.DecPtr(&riskAmount), &shares, &applied
	out.Short, out.ShortAmount, out.Status = shortAmount != nil, indicators.DecPtr(shortAmount), status
	return out, invalid
}
