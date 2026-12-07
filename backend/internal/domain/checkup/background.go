package checkup

// analysis/background.py: PE = close / (net income of the latest four quarters / latest diluted share count).
// The quarterly series is built from the filing versions available today, so it is not strictly point-in-time.

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
)

const (
	peWindowSessions = 252
	growthQuarters   = 4
	yearAgoMin       = 350
	yearAgoMax       = 380
)

// PE is {"status": "ok" | "loss" | "no_data", "pe": ...}.
type PE struct {
	Status string          `json:"status"`
	PE     *indicators.Dec `json:"pe"`
}

// Spread is the PE's range over the last 252 sessions and where the last one sits in it.
type Spread struct {
	Low      indicators.Dec `json:"low"`
	High     indicators.Dec `json:"high"`
	Position indicators.Dec `json:"position"`
}

// Growth is one quarter's year-over-year change.
type Growth struct {
	Period       string          `json:"period"`
	RevenueYoY   *indicators.Dec `json:"revenue_yoy"`
	NetIncomeYoY *indicators.Dec `json:"net_income_yoy"`
}

func amount(m indicators.Metric) *decimal.Decimal {
	if m.Value == nil {
		return nil
	}
	d := decimal.RequireFromString(m.Value.Text())
	return &d
}

func ordered(quarters []indicators.Quarter) []indicators.Quarter {
	out := slices.Clone(quarters)
	slices.SortStableFunc(out, func(a, b indicators.Quarter) int { return strings.Compare(a.End, b.End) })
	return out
}

// peAt is the PE with the quarters up to quarters[index].
func peAt(quarters []indicators.Quarter, index int, close decimal.Decimal) PE {
	total := amount(quarters[index].TTM["net_income"])
	var shares *decimal.Decimal
	for i := index; i >= 0 && shares == nil; i-- {
		shares = amount(quarters[i].Metrics["weighted_shares"])
	}
	if total == nil || shares == nil || shares.Sign() <= 0 {
		return PE{Status: "no_data"}
	}
	if total.Sign() <= 0 {
		return PE{Status: "loss"}
	}
	pe := indicators.Dec(indicators.Div(close, indicators.Div(*total, *shares)))
	return PE{Status: "ok", PE: &pe}
}

// TTMPE is ttm_pe.
func TTMPE(quarters []indicators.Quarter, close decimal.Decimal) PE {
	if len(quarters) == 0 {
		return PE{Status: "no_data"}
	}
	sorted := ordered(quarters)
	return peAt(sorted, len(sorted)-1, close)
}

// PERange is pe_range: nil without a PE on the last session or without a spread.
func PERange(quarters []indicators.Quarter, bars []indicators.Bar) *Spread {
	sorted := ordered(quarters)
	var last *decimal.Decimal
	var known []decimal.Decimal
	for _, bar := range indicators.Tail(bars, peWindowSessions) {
		day := bar.Date.Format(time.DateOnly)
		index := -1
		for i, q := range sorted {
			if q.End <= day {
				index = i
			}
		}
		last = nil
		if index >= 0 {
			if pe := peAt(sorted, index, bar.Close).PE; pe != nil {
				value := pe.D()
				last = &value
				known = append(known, value)
			}
		}
	}
	if last == nil {
		return nil
	}
	low, high := known[0], known[0]
	for _, pe := range known[1:] {
		if pe.LessThan(low) {
			low = pe
		}
		if pe.GreaterThan(high) {
			high = pe
		}
	}
	if low.Equal(high) {
		return nil
	}
	position := indicators.Div(indicators.Sub(*last, low), indicators.Sub(high, low))
	return &Spread{Low: indicators.Dec(low), High: indicators.Dec(high), Position: indicators.Dec(position)}
}

// YoYGrowth is yoy_growth: the newest four quarters, newest first. A growth is nil when the quarter a year earlier is
// missing, not a year earlier, or not positive.
func YoYGrowth(quarters []indicators.Quarter) []Growth {
	sorted := ordered(quarters)
	out := []Growth{}
	date := func(s string) time.Time {
		d, _ := time.Parse(time.DateOnly, s) // the series only holds valid dates
		return d
	}
	for i := len(sorted) - 1; i > max(len(sorted)-1-growthQuarters, -1); i-- {
		current := sorted[i]
		end := date(current.End)
		item := Growth{Period: fmt.Sprintf("%dQ%d", end.Year(), (int(end.Month())-1)/3+1),
			RevenueYoY: indicators.DecPtr(amount(current.Metrics["revenue_yoy"]))}
		if i >= 4 {
			earlier := sorted[i-4]
			income, base := amount(current.Metrics["net_income"]), amount(earlier.Metrics["net_income"])
			apart := int(end.Sub(date(earlier.End)).Hours() / 24)
			if apart >= yearAgoMin && apart <= yearAgoMax && income != nil && base != nil && base.Sign() > 0 {
				growth := indicators.Dec(indicators.Sub(indicators.Div(*income, *base), indicators.Int(1)))
				item.NetIncomeYoY = &growth
			}
		}
		out = append(out, item)
	}
	return out
}
