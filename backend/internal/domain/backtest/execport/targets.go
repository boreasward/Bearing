package execport

// execution/targets.py: price levels of a signal-based plan and the share tranche of the staged exits.

import (
	"errors"
	"fmt"
	"slices"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
)

var (
	half           = decimal.New(5, -1)
	stopFarATR     = decimal.New(3, 0)
	adoptedStopATR = decimal.New(2, 0) // the automatic stop of an adopted position, and its fallback risk
)

const (
	minFillMultiple = 2
	targetCount     = 3
)

// ErrNoRisk is signal_levels' ValueError.
var ErrNoRisk = errors.New("risk must be positive")

// Level is a key price level handed to the target picker.
type Level struct {
	Price decimal.Decimal
	Kind  string
}

// TrancheShares is a third of the shares held on the first target day: one share is never split, two sell one share at
// the first target only.
func TrancheShares(quantity int) int {
	switch {
	case quantity <= 1:
		return 0
	case quantity == 2:
		return 1
	}
	return quantity / 3
}

// pickTargets takes levels at least 1R above base, each at least 0.5 ATR above the previous one; a missing target is
// the smallest whole multiple (from 2R) of the risk that keeps that distance. risk must be positive.
func pickTargets(base, risk, atr decimal.Decimal, levels []Level, levelText map[string]string) (
	prices []decimal.Decimal, sources []string, nearResistance *decimal.Decimal) {
	gap := indicators.Mul(half, atr)
	oneR := indicators.Add(base, risk)
	above := make([]Level, len(levels))
	for i, level := range levels {
		above[i] = Level{Cent(level.Price), level.Kind}
	}
	slices.SortStableFunc(above, func(a, b Level) int { return a.Price.Cmp(b.Price) })
	for _, level := range above {
		if level.Price.GreaterThan(base) && level.Price.LessThan(oneR) {
			price := level.Price
			nearResistance = &price
			break
		}
	}
	for _, level := range above {
		if len(prices) == targetCount {
			break
		}
		if level.Price.LessThan(oneR) ||
			(len(prices) > 0 && level.Price.LessThan(indicators.Add(prices[len(prices)-1], gap))) {
			continue
		}
		text, ok := levelText[level.Kind]
		if !ok {
			text = level.Kind
		}
		prices, sources = append(prices, level.Price), append(sources, text)
	}
	for len(prices) < targetCount {
		multiple := minFillMultiple
		var price decimal.Decimal
		for {
			price = Cent(indicators.Add(base, indicators.Mul(indicators.Int(int64(multiple)), risk)))
			if len(prices) == 0 || price.GreaterThanOrEqual(indicators.Add(prices[len(prices)-1], gap)) {
				break
			}
			multiple++
		}
		prices, sources = append(prices, price), append(sources, fmt.Sprintf("风险的 %d 倍", multiple))
	}
	return prices, sources, nearResistance
}

// SignalPlan is signal_levels' result.
type SignalPlan struct {
	EntryLow       indicators.Dec  `json:"entry_low"`
	EntryHigh      indicators.Dec  `json:"entry_high"`
	Stop           indicators.Dec  `json:"stop"`
	Target1        indicators.Dec  `json:"target1"`
	Target2        indicators.Dec  `json:"target2"`
	Target3        indicators.Dec  `json:"target3"`
	TargetSources  []string        `json:"target_sources"`
	Risk           indicators.Dec  `json:"risk"`
	NearResistance *indicators.Dec `json:"near_resistance"`
	Warnings       []string        `json:"warnings"`
}

// SignalLevels is the entry band, stop and three targets of a signal plan. A stop closer than 0.5 ATR to the band's
// lower edge is widened to exactly 0.5 ATR below it; one more than 3 ATR below the close gets the warning stop_far.
func SignalLevels(close, atr, signalStop decimal.Decimal, levels []Level, levelText map[string]string) (SignalPlan, error) {
	gap := indicators.Mul(half, atr)
	entryLow, entryHigh := Cent(indicators.Sub(close, gap)), Cent(indicators.Add(close, gap))
	stop := Cent(signalStop)
	if indicators.Sub(entryLow, stop).LessThan(gap) {
		stop = Cent(indicators.Sub(entryLow, gap))
	}
	risk := indicators.Sub(Cent(close), stop)
	if risk.Sign() <= 0 {
		return SignalPlan{}, ErrNoRisk
	}
	warnings := []string{}
	if risk.GreaterThan(indicators.Mul(stopFarATR, atr)) {
		warnings = append(warnings, "stop_far")
	}
	prices, sources, near := pickTargets(Cent(close), risk, atr, levels, levelText)
	return SignalPlan{
		EntryLow: indicators.Dec(entryLow), EntryHigh: indicators.Dec(entryHigh), Stop: indicators.Dec(stop),
		Target1: indicators.Dec(prices[0]), Target2: indicators.Dec(prices[1]), Target3: indicators.Dec(prices[2]),
		TargetSources: sources, Risk: indicators.Dec(risk), NearResistance: indicators.DecPtr(near), Warnings: warnings,
	}, nil
}

// Adopted are the targets of an adopted position.
type Adopted struct {
	Target1       indicators.Dec `json:"target1"`
	Target2       indicators.Dec `json:"target2"`
	Target3       indicators.Dec `json:"target3"`
	TargetSources []string       `json:"target_sources"`
}

// AdoptedTargets measures from base = max(cost, close) with risk = base - stop; a base at or below the stop falls back
// to a risk of 2 ATR.
func AdoptedTargets(cost, close, stop, atr decimal.Decimal, levels []Level, levelText map[string]string) Adopted {
	base := Cent(cost)
	if c := Cent(close); c.GreaterThan(base) {
		base = c
	}
	risk := indicators.Sub(base, Cent(stop))
	if risk.Sign() <= 0 {
		risk = Cent(indicators.Mul(adoptedStopATR, atr))
	}
	prices, sources, _ := pickTargets(base, risk, atr, levels, levelText)
	return Adopted{Target1: indicators.Dec(prices[0]), Target2: indicators.Dec(prices[1]),
		Target3: indicators.Dec(prices[2]), TargetSources: sources}
}
