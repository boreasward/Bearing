// Package plan is the arithmetic of a trade plan: rule levels, validity, earnings flags and sizing
// (execution/plan_levels.py), and the plan line — pending review, staged-exit holding checks, next-session actions, close
// outcomes, split adjustment and deviations (execution/plan_line.py). Pure functions; dates are time.Time values whose
// calendar day is what counts, amounts are Decimal.
package plan

import (
	"errors"
	"math/big"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/account"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/calendar"
)

var (
	entryATR  = basis.MustParse("0.5")
	stopATR   = basis.FromInt(2)
	targetATR = basis.FromInt(4)
)

const (
	// ValidSessions is the default number of sessions a plan may fill in; callers pass v3.valid_sessions.
	ValidSessions        = 3
	earningsWarnSessions = 10
)

// Levels are the rule levels of a plan.
type Levels struct {
	EntryLow  decimal.Decimal
	EntryHigh decimal.Decimal
	Stop      decimal.Decimal
	Target1   decimal.Decimal
}

// RuleLevels is the entry band ±0.5 ATR around the reference close, the stop 2 ATR below, target1 4 ATR above.
func RuleLevels(refPrice, atr decimal.Decimal) Levels {
	return Levels{
		EntryLow:  basis.Cent(basis.Sub(refPrice, basis.Mul(entryATR, atr))),
		EntryHigh: basis.Cent(basis.Add(refPrice, basis.Mul(entryATR, atr))),
		Stop:      basis.Cent(basis.Sub(refPrice, basis.Mul(stopATR, atr))),
		Target1:   basis.Cent(basis.Add(refPrice, basis.Mul(targetATR, atr))),
	}
}

// Validity is the window a plan may fill in: from T+1 through T+sessions, trading days only.
func Validity(signalDate time.Time, sessions int) (time.Time, time.Time) {
	return calendar.AddTradingDays(signalDate, 1), calendar.AddTradingDays(signalDate, sessions)
}

// Earnings is the next earnings date known at the cutoff.
type Earnings struct {
	Status string
	Date   *time.Time
}

func within(d, from, until time.Time) bool {
	return !basis.DayBefore(d, from) && !basis.DayBefore(until, d)
}

// EarningsFlags returns (invalid reasons, warnings) for the next earnings date.
func EarningsFlags(row *Earnings, signalDate, validFrom, validUntil time.Time) ([]string, []string) {
	if row == nil || row.Status != "known" || row.Date == nil {
		return []string{}, []string{"earnings_unknown"}
	}
	day := *row.Date
	switch {
	case within(day, validFrom, validUntil):
		return []string{"earnings_in_validity"}, []string{}
	case basis.DayBefore(day, signalDate):
		return []string{}, []string{"earnings_unknown"}
	case !basis.DayBefore(calendar.AddTradingDays(signalDate, earningsWarnSessions), day):
		return []string{}, []string{"earnings_within_10d"}
	}
	return []string{}, []string{}
}

// SizeInput is what the sizing of a plan reads. The three ratios are the configuration's floats.
type SizeInput struct {
	Snapshot    *account.Sizing // nil: no equity is known
	RefPrice    decimal.Decimal
	Stop        decimal.Decimal
	EntryHigh   decimal.Decimal
	TickerValue decimal.Decimal
	TotalValue  decimal.Decimal
	Cash        *decimal.Decimal
	RiskPct     float64
	SingleCap   float64
	TotalCap    float64
}

// Sizing is the share count of a plan and how it was reached.
type Sizing struct {
	Equity       *decimal.Decimal
	SnapshotID   *int64
	SnapshotAsOf *time.Time
	RiskPct      float64
	SingleCap    float64
	TotalCap     float64
	PerShareRisk decimal.Decimal
	RiskAmount   *decimal.Decimal
	Shares       *int64
	AppliedCap   *string // "risk" or "single"
	Short        bool
	ShortAmount  *decimal.Decimal
	Status       string // "no_equity", "no_room", "sized" or "capped"
}

func ofFloat(f float64) decimal.Decimal { return basis.MustParse(basis.PyFloatRepr(f)) }

// floorDiv is the floor of a/b computed as Python does: the 28-digit quotient rounded towards minus infinity.
func floorDiv(a, b decimal.Decimal) (int64, error) {
	q, err := basis.Quo(a, b)
	if err != nil {
		return 0, err
	}
	return floor(q), nil
}

func floor(d decimal.Decimal) int64 {
	coefficient, exponent := d.Coefficient(), d.Exponent()
	scale := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(abs(exponent))), nil)
	if exponent >= 0 {
		return coefficient.Mul(coefficient, scale).Int64()
	}
	return coefficient.Div(coefficient, scale).Int64() // Div rounds towards minus infinity for a positive divisor
}

func abs(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

// Size is the share count as the smaller of the risk budget and the single-name cap (v3.5 spec §5.4). The total-exposure
// cap and cash do not lower the count: when buying that many shares would exceed either, the plan is still sized and
// Short / ShortAmount say by how much money. Without a snapshot only the per-share risk is known. The second result is
// the invalid reasons (["no_room"] or none).
func Size(in SizeInput) (Sizing, []string, error) {
	out := Sizing{
		RiskPct: in.RiskPct, SingleCap: in.SingleCap, TotalCap: in.TotalCap, PerShareRisk: basis.Sub(in.RefPrice, in.Stop),
	}
	if in.Snapshot == nil {
		out.Status = "no_equity"
		return out, []string{}, nil
	}
	equity := in.Snapshot.Equity
	riskAmount := basis.Mul(equity, ofFloat(in.RiskPct))
	byRisk, err := floorDiv(riskAmount, out.PerShareRisk)
	if err != nil {
		return Sizing{}, nil, errors.New("the stop is at the reference price: there is no per-share risk")
	}
	bySingle, err := floorDiv(basis.Sub(basis.Mul(equity, ofFloat(in.SingleCap)), in.TickerValue), in.EntryHigh)
	if err != nil {
		return Sizing{}, nil, err
	}
	applied, shares := "risk", byRisk
	if bySingle < byRisk {
		applied, shares = "single", bySingle
	}
	if shares > 0 {
		cost := basis.Mul(basis.FromInt(shares), in.EntryHigh)
		biggest := basis.Sub(basis.Add(in.TotalValue, cost), basis.Mul(equity, ofFloat(in.TotalCap)))
		if in.Cash != nil {
			if gap := basis.Sub(cost, *in.Cash); gap.Cmp(biggest) > 0 {
				biggest = gap
			}
		}
		if biggest.Sign() > 0 {
			out.Short, out.ShortAmount = true, &biggest
		}
	}
	invalid := []string{}
	switch {
	case shares <= 0:
		invalid, out.Status = []string{"no_room"}, "no_room"
	case applied == "risk":
		out.Status = "sized"
	default:
		out.Status = "capped"
	}
	asOf := in.Snapshot.AsOf
	out.Equity, out.SnapshotID, out.SnapshotAsOf = &equity, in.Snapshot.ID, &asOf
	out.RiskAmount, out.Shares, out.AppliedCap = &riskAmount, &shares, &applied
	return out, invalid, nil
}
