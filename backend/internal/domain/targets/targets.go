// Package targets computes the price levels of a signal-based plan and the share tranche of its staged exits
// (execution/targets.py, v3.5 spec §5.4–§5.5): pure functions on Decimals, prices rounded to the cent half up.
package targets

import (
	"errors"
	"fmt"
	"sort"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
)

var (
	half               = basis.MustParse("0.5")
	stopFarATR         = basis.FromInt(3)
	adoptedStopATR     = basis.FromInt(2) // stop distance of an adopted position; also the fallback "risk" when cost is not above the stop
	minFillMultiple    = 2                // the smallest multiple of the risk a filled-in target may be
	targetCount        = 3
	errRiskNotPositive = errors.New("risk must be positive")
)

// Level is a key price level of the analysis: its price and kind. The kind is mapped to its Chinese label by the
// level-text table the caller passes.
type Level struct {
	Price decimal.Decimal
	Kind  string
}

// TrancheShares is one tranche of the staged exits: a third of the shares held on the first target day, rounded down.
// One share is never split (0); two shares sell one share at the first target only (1).
func TrancheShares(quantity int64) int64 {
	switch {
	case quantity <= 1:
		return 0
	case quantity == 2:
		return 1
	}
	return quantity / 3
}

type picked struct {
	prices         []decimal.Decimal
	sources        []string
	nearResistance *decimal.Decimal
}

// pickTargets measures three targets from base (the entry midpoint, or the cost) with risk as 1R. Levels at least 1R above
// base are taken nearest first, each at least 0.5 ATR above the previous one; closer levels are only reported as near
// resistance. A missing target is the smallest whole multiple of the risk that is at least 2R and at least 0.5 ATR above
// the previous target.
func pickTargets(base, risk, atr decimal.Decimal, levels []Level, levelText map[string]string) picked {
	gap := basis.Mul(half, atr)
	oneR := basis.Add(base, risk)
	type priced struct {
		price decimal.Decimal
		kind  string
	}
	above := make([]priced, len(levels))
	for i, level := range levels {
		above[i] = priced{basis.Cent(level.Price), level.Kind}
	}
	sort.SliceStable(above, func(i, j int) bool { return above[i].price.Cmp(above[j].price) < 0 })
	var out picked
	for _, p := range above {
		if p.price.Cmp(base) > 0 && p.price.Cmp(oneR) < 0 {
			price := p.price
			out.nearResistance = &price
			break
		}
	}
	for _, p := range above {
		if len(out.prices) == targetCount {
			break
		}
		if p.price.Cmp(oneR) < 0 {
			continue
		}
		if len(out.prices) > 0 && p.price.Cmp(basis.Add(out.prices[len(out.prices)-1], gap)) < 0 {
			continue
		}
		out.prices = append(out.prices, p.price)
		text, ok := levelText[p.kind]
		if !ok {
			text = p.kind
		}
		out.sources = append(out.sources, text)
	}
	for len(out.prices) < targetCount {
		multiple := minFillMultiple
		var price decimal.Decimal
		for {
			price = basis.Cent(basis.Add(base, basis.Mul(basis.FromInt(int64(multiple)), risk)))
			if len(out.prices) == 0 || price.Cmp(basis.Add(out.prices[len(out.prices)-1], gap)) >= 0 {
				break
			}
			multiple++
		}
		out.prices = append(out.prices, price)
		out.sources = append(out.sources, fmt.Sprintf("风险的 %d 倍", multiple))
	}
	return out
}

// Signal is the entry band, stop and three targets of a signal plan.
type Signal struct {
	EntryLow       decimal.Decimal
	EntryHigh      decimal.Decimal
	Stop           decimal.Decimal
	Target1        decimal.Decimal
	Target2        decimal.Decimal
	Target3        decimal.Decimal
	TargetSources  []string
	Risk           decimal.Decimal
	NearResistance *decimal.Decimal
	Warnings       []string
}

// SignalLevels is spec §5.4: the band is the signal-day close ± 0.5 ATR. A stop closer than 0.5 ATR to the band's lower
// edge is widened to exactly 0.5 ATR below it; a stop more than 3 ATR below the close still gets a plan with the warning
// "stop_far". risk is the close minus the (widened) stop.
func SignalLevels(closePrice, atr, signalStop decimal.Decimal, levels []Level, levelText map[string]string) (Signal, error) {
	entryLow := basis.Cent(basis.Sub(closePrice, basis.Mul(half, atr)))
	entryHigh := basis.Cent(basis.Add(closePrice, basis.Mul(half, atr)))
	stop := basis.Cent(signalStop)
	if basis.Sub(entryLow, stop).Cmp(basis.Mul(half, atr)) < 0 {
		stop = basis.Cent(basis.Sub(entryLow, basis.Mul(half, atr)))
	}
	risk := basis.Sub(basis.Cent(closePrice), stop)
	if risk.Sign() <= 0 {
		return Signal{}, errRiskNotPositive
	}
	warnings := []string{}
	if risk.Cmp(basis.Mul(stopFarATR, atr)) > 0 {
		warnings = append(warnings, "stop_far")
	}
	p := pickTargets(basis.Cent(closePrice), risk, atr, levels, levelText)
	return Signal{
		EntryLow: entryLow, EntryHigh: entryHigh, Stop: stop,
		Target1: p.prices[0], Target2: p.prices[1], Target3: p.prices[2], TargetSources: p.sources,
		Risk: risk, NearResistance: p.nearResistance, Warnings: warnings,
	}, nil
}

// Adopted is the three targets of an adopted position.
type Adopted struct {
	Target1       decimal.Decimal
	Target2       decimal.Decimal
	Target3       decimal.Decimal
	TargetSources []string
}

// AdoptedTargets is spec §5.4 with the controller's ruling of 2026-11-19: the same rules as a signal plan, measured from
// base = max(cost, close) with risk = base - stop (the automatic stop is 2 ATR under the close), so every target sits above
// the current price. A base at or below the stop has no positive risk; the fallback is risk = 2 ATR.
func AdoptedTargets(cost, closePrice, stop, atr decimal.Decimal, levels []Level, levelText map[string]string) Adopted {
	base := basis.Cent(cost)
	if c := basis.Cent(closePrice); c.Cmp(base) > 0 {
		base = c
	}
	risk := basis.Sub(base, basis.Cent(stop))
	if risk.Sign() <= 0 {
		risk = basis.Cent(basis.Mul(adoptedStopATR, atr))
	}
	p := pickTargets(base, risk, atr, levels, levelText)
	return Adopted{Target1: p.prices[0], Target2: p.prices[1], Target3: p.prices[2], TargetSources: p.sources}
}
