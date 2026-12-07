package analysis

// Copy of analysis.checkup.key_levels and LEVEL_TEXT: the prices an adopted position's targets are taken from.
//
// 合并时待去重→internal/domain/checkup

import (
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/retrospect"
	"github.com/boreasward/Bearing/backend/internal/domain/targets"
)

// LevelText are the Chinese labels of the level kinds.
var LevelText = map[string]string{
	"swing_high": "波段高点", "swing_low": "波段低点", "ma20": "20 日线", "ma50": "50 日线", "ma200": "200 日线",
	"high_252": "52 周高点", "low_252": "52 周低点", "gap_top": "缺口上沿", "gap_bottom": "缺口下沿",
	"big_bar_high": "放量 K 线高点", "big_bar_low": "放量 K 线低点",
}

const yearBars = 252

type level struct {
	targets.Level
	date time.Time // zero for the averages
}

// KeyLevels are the price levels around the last close, highest price first. Today's ATR is the distance unit of the
// swing-point merge; a big bar is judged against the ATR of its own day.
func KeyLevels(bars []retrospect.Bar, p Params) ([]targets.Level, error) {
	n := len(bars)
	if n == 0 {
		return []targets.Level{}, nil
	}
	atr, err := ATR14(bars)
	if err != nil {
		return nil, err
	}
	s := series{bars: bars, p: p}
	var found []level
	add := func(price decimal.Decimal, kind string, date time.Time) {
		found = append(found, level{targets.Level{Price: price, Kind: kind}, date})
	}

	highs, lows := SwingPoints(bars, p.SwingK)
	for _, group := range []struct {
		kind   string
		points []Point
	}{{"swing_high", highs}, {"swing_low", lows}} {
		var kept []Point
		for _, point := range slices.Backward(group.points) { // newest first: of two close points the newer stays
			if point.Index < n-p.LevelLookback {
				continue
			}
			apart := true
			if atr != nil && atr.Sign() > 0 {
				least := basis.Mul(p.LevelMergeATR, *atr)
				for _, other := range kept {
					apart = apart && basis.Sub(point.Price, other.Price).Abs().Cmp(least) >= 0
				}
			}
			if apart {
				kept = append(kept, point)
				add(point.Price, group.kind, point.Date)
			}
		}
	}

	for _, size := range []int{20, 50, 200} {
		average, err := s.ma(size, n-1)
		if err != nil {
			return nil, err
		}
		if average != nil {
			add(*average, fmt.Sprintf("ma%d", size), time.Time{})
		}
	}

	if n >= yearBars {
		top, bottom := n-yearBars, n-yearBars // the latest session holding the extreme
		for i := n - yearBars + 1; i < n; i++ {
			if bars[i].High.Cmp(bars[top].High) >= 0 {
				top = i
			}
			if bars[i].Low.Cmp(bars[bottom].Low) <= 0 {
				bottom = i
			}
		}
		add(bars[top].High, "high_252", bars[top].Date)
		add(bars[bottom].Low, "low_252", bars[bottom].Date)
	}

	for i := max(1, n-p.GapLookback); i < n; i++ {
		later := bars[i+1:]
		switch before := bars[i-1]; {
		case bars[i].Low.Cmp(before.High) > 0 && // an up gap still open
			!slices.ContainsFunc(later, func(b retrospect.Bar) bool { return b.Low.Cmp(before.High) < 0 }):
			add(bars[i].Low, "gap_top", bars[i].Date)
			add(before.High, "gap_bottom", bars[i].Date)
		case bars[i].High.Cmp(before.Low) < 0 && // a down gap still open
			!slices.ContainsFunc(later, func(b retrospect.Bar) bool { return b.High.Cmp(before.Low) > 0 }):
			add(before.Low, "gap_top", bars[i].Date)
			add(bars[i].High, "gap_bottom", bars[i].Date)
		}
	}

	for i := max(0, n-p.BigBarLookback); i < n; i++ {
		var dayATR *decimal.Decimal
		if i >= atrBars-1 {
			if dayATR, err = ATR14(bars[i-atrBars+1 : i+1]); err != nil {
				return nil, err
			}
		}
		ratio, err := s.volumeRatio(i)
		if err != nil {
			return nil, err
		}
		if dayATR != nil && dayATR.Sign() > 0 && ratio != nil && ratio.Cmp(p.BigBarVolumeRatio) >= 0 &&
			basis.Sub(bars[i].High, bars[i].Low).Cmp(basis.Mul(p.BigBarRangeATR, *dayATR)) >= 0 {
			add(bars[i].High, "big_bar_high", bars[i].Date)
			add(bars[i].Low, "big_bar_low", bars[i].Date)
		}
	}

	sort.SliceStable(found, func(i, j int) bool {
		a, b := found[i], found[j]
		if c := a.Price.Cmp(b.Price); c != 0 {
			return c > 0
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.date.Before(b.date)
	})
	out := make([]targets.Level, len(found))
	for i, f := range found {
		out[i] = f.Level
	}
	return out, nil
}
