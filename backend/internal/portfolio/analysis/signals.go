// Package analysis is this service's copy of the few readings of the daily bars it needs: the trend break with its
// reason, the swing lows and the ATR for the retrospect, the key levels for an adopted position's targets.
//
// 合并时待去重→internal/domain/signals、swings、indicators、checkup
package analysis

// This file copies analysis.signals (_trend_break and the no-repeat rule of signals_at) and checkup.signal_reason for it.

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/retrospect"
)

const maSlow = 50

// Params are the signal parameters the trend break, the swings and the key levels read.
type Params struct {
	SwingK      int
	NoRepeat    int
	VolumeRatio decimal.Decimal

	LevelLookback     int
	LevelMergeATR     decimal.Decimal
	GapLookback       int
	BigBarLookback    int
	BigBarRangeATR    decimal.Decimal
	BigBarVolumeRatio decimal.Decimal
}

// ParamsFrom is SignalParams() with the overrides of v3.signals; keys this package does not read are ignored.
func ParamsFrom(overrides map[string]any) (Params, error) {
	p := Params{
		SwingK: 3, NoRepeat: 10, VolumeRatio: basis.MustParse("1.5"),
		LevelLookback: 120, LevelMergeATR: basis.MustParse("0.5"), GapLookback: 120,
		BigBarLookback: 60, BigBarRangeATR: basis.MustParse("1.5"), BigBarVolumeRatio: basis.FromInt(2),
	}
	text := func(value any) string {
		if number, ok := value.(json.Number); ok {
			return number.String()
		}
		return strings.TrimSpace(fmt.Sprint(value))
	}
	whole := map[string]*int{
		"swing_k": &p.SwingK, "no_repeat_sessions": &p.NoRepeat, "level_lookback": &p.LevelLookback,
		"gap_lookback": &p.GapLookback, "big_bar_lookback": &p.BigBarLookback,
	}
	for key, into := range whole {
		value, ok := overrides[key]
		if !ok {
			continue
		}
		number, err := basis.Parse(text(value))
		if err != nil || !number.IsInteger() || number.Sign() < 0 {
			return Params{}, fmt.Errorf("v3.signals.%s must be a whole number", key)
		}
		*into = int(number.IntPart())
	}
	ratios := map[string]*decimal.Decimal{
		"trend_break_volume_ratio": &p.VolumeRatio, "level_merge_atr": &p.LevelMergeATR,
		"big_bar_range_atr": &p.BigBarRangeATR, "big_bar_volume_ratio": &p.BigBarVolumeRatio,
	}
	for key, into := range ratios {
		value, ok := overrides[key]
		if !ok {
			continue
		}
		number, err := basis.Parse(text(value))
		if err != nil {
			return Params{}, fmt.Errorf("v3.signals.%s must be a number", key)
		}
		*into = number
	}
	return p, nil
}

// mean of the values: their sum over their count, in the 28-digit context.
func mean(values []decimal.Decimal) (decimal.Decimal, error) {
	return basis.Quo(basis.Sum(values...), basis.FromInt(int64(len(values))))
}

type series struct {
	bars []retrospect.Bar
	lows []Point
	p    Params
}

// ma is the mean close of the n sessions up to t, nil while there are fewer.
func (s series) ma(n, t int) (*decimal.Decimal, error) {
	if t < n-1 {
		return nil, nil
	}
	closes := make([]decimal.Decimal, 0, n)
	for _, bar := range s.bars[t-n+1 : t+1] {
		closes = append(closes, bar.Close)
	}
	value, err := mean(closes)
	return &value, err
}

// volumeRatio is the volume of the session over the 20-session mean including it.
func (s series) volumeRatio(t int) (*decimal.Decimal, error) {
	if t < 19 {
		return nil, nil
	}
	volumes := make([]decimal.Decimal, 0, 20)
	for _, bar := range s.bars[t-19 : t+1] {
		volumes = append(volumes, basis.FromInt(bar.Volume))
	}
	average, err := mean(volumes)
	if err != nil || average.IsZero() {
		return nil, err
	}
	ratio, err := basis.Quo(volumes[19], average)
	return &ratio, err
}

type hit struct {
	ways        []string
	close       decimal.Decimal
	swingLow    *decimal.Decimal
	ma50        *decimal.Decimal
	volumeRatio *decimal.Decimal
}

// at is the raw condition of the trend break on session t, nil when it does not hold.
func (s series) at(t int) (*hit, error) {
	if t < 1 {
		return nil, nil
	}
	h := &hit{close: s.bars[t].Close}
	previous := s.bars[t-1].Close
	for _, low := range s.lows {
		if low.Index <= t-s.p.SwingK {
			price := low.Price
			h.swingLow = &price
		}
	}
	if h.swingLow != nil && h.close.Cmp(*h.swingLow) < 0 && previous.Cmp(*h.swingLow) >= 0 {
		h.ways = append(h.ways, "swing_low")
	}
	ma50, err := s.ma(maSlow, t)
	if err != nil {
		return nil, err
	}
	before, err := s.ma(maSlow, t-1)
	if err != nil {
		return nil, err
	}
	ratio, err := s.volumeRatio(t)
	if err != nil {
		return nil, err
	}
	h.ma50, h.volumeRatio = ma50, ratio
	if ma50 != nil && before != nil && ratio != nil && h.close.Cmp(*ma50) < 0 && previous.Cmp(*before) >= 0 &&
		ratio.Cmp(s.p.VolumeRatio) >= 0 {
		h.ways = append(h.ways, "ma50")
	}
	if len(h.ways) == 0 {
		return nil, nil
	}
	return h, nil
}

func priceOrDash(d *decimal.Decimal) string {
	if d == nil {
		return "—"
	}
	return basis.PriceText(*d)
}

func (h hit) reason() string {
	ratio := "—"
	if h.volumeRatio != nil {
		ratio = basis.Quantize(*h.volumeRatio, -2, basis.HalfUp).String()
	}
	var parts []string
	for _, way := range h.ways {
		if way == "swing_low" {
			parts = append(parts, "收盘 "+priceOrDash(&h.close)+" 跌破最近波段低点 "+priceOrDash(h.swingLow))
		} else {
			parts = append(parts, "放量收盘 "+priceOrDash(&h.close)+" 跌破 50 日线 "+priceOrDash(h.ma50)+"，量比 "+ratio)
		}
	}
	return "趋势破坏：" + strings.Join(parts, "；")
}

// TrendBreak is the reason of the trend break that appears on the last bar, or nil: the raw condition holds today and
// held on none of the previous no-repeat sessions. repeatSince (a holding's start) limits that look-back to sessions on
// or after it.
func TrendBreak(bars []retrospect.Bar, p Params, repeatSince *time.Time) (*string, error) {
	if len(bars) == 0 {
		return nil, nil
	}
	_, lows := SwingPoints(bars, p.SwingK)
	s := series{bars: bars, lows: lows, p: p}
	t := len(bars) - 1
	today, err := s.at(t)
	if err != nil || today == nil {
		return nil, err
	}
	for back := 1; back <= p.NoRepeat; back++ {
		if repeatSince != nil && t-back >= 0 && bars[t-back].Date.Before(*repeatSince) {
			continue
		}
		earlier, err := s.at(t - back)
		if err != nil {
			return nil, err
		}
		if earlier != nil {
			return nil, nil
		}
	}
	text := today.reason()
	return &text, nil
}
