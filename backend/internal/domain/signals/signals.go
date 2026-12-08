// Package signals ports analysis/signals.py, the five daily signals of the check-up.
//
// Everything is evaluated per session index t over the bars up to t only, so truncating the bars always gives what the
// full series said on that day. A signal "appears" on a session when its raw condition holds that day and did not hold
// on any of the previous NoRepeatSessions sessions. Stops are rounded to the cent (half up).
package signals

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/domain/swings"
)

var (
	BuyKinds  = []string{"pullback_end", "range_breakout", "oversold_base"}
	HoldKinds = []string{"trend_break", "weakening"}
	Text      = map[string]string{
		"pullback_end":   "回调结束",
		"range_breakout": "整理突破",
		"oversold_base":  "超跌企稳",
		"trend_break":    "趋势破坏",
		"weakening":      "形态走弱",
	}
)

const (
	MASlow  = 50
	atrBars = indicators.MinBarsATR // 14 true ranges need 15 bars
)

// Params are SignalParams: the fixed defaults, overridable from the configuration's v3.signals.
type Params struct {
	SwingK                   int             `json:"swing_k"`
	MASlopeSessions          int             `json:"ma_slope_sessions"`
	LevelLookback            int             `json:"level_lookback"`
	LevelMergeATR            decimal.Decimal `json:"level_merge_atr"`
	GapLookback              int             `json:"gap_lookback"`
	BigBarLookback           int             `json:"big_bar_lookback"`
	BigBarRangeATR           decimal.Decimal `json:"big_bar_range_atr"`
	BigBarVolumeRatio        decimal.Decimal `json:"big_bar_volume_ratio"`
	PullbackHighSessions     int             `json:"pullback_high_sessions"`
	PullbackLowSessions      int             `json:"pullback_low_sessions"`
	PullbackMinSessions      int             `json:"pullback_min_sessions"`
	PullbackTouchATR         decimal.Decimal `json:"pullback_touch_atr"`
	PullbackVolumeRatio      decimal.Decimal `json:"pullback_volume_ratio"`
	PullbackTodayVolumeRatio decimal.Decimal `json:"pullback_today_volume_ratio"`
	BreakoutSessions         int             `json:"breakout_sessions"`
	BreakoutMaxRangeATR      decimal.Decimal `json:"breakout_max_range_atr"`
	BreakoutVolumeRatio      decimal.Decimal `json:"breakout_volume_ratio"`
	BreakoutFarStopATR       decimal.Decimal `json:"breakout_far_stop_atr"`
	OversoldLookback         int             `json:"oversold_lookback"`
	OversoldDrawdown         decimal.Decimal `json:"oversold_drawdown"`
	TrendBreakVolumeRatio    decimal.Decimal `json:"trend_break_volume_ratio"`
	StopBufferATR            decimal.Decimal `json:"stop_buffer_atr"`
	NoRepeatSessions         int             `json:"no_repeat_sessions"`
}

// Default returns the fixed defaults.
func Default() Params {
	d := decimal.RequireFromString
	return Params{
		SwingK: 3, MASlopeSessions: 10, LevelLookback: 120, LevelMergeATR: d("0.5"), GapLookback: 120,
		BigBarLookback: 60, BigBarRangeATR: d("1.5"), BigBarVolumeRatio: d("2"), PullbackHighSessions: 20,
		PullbackLowSessions: 5, PullbackMinSessions: 3, PullbackTouchATR: d("1"), PullbackVolumeRatio: d("0.8"),
		PullbackTodayVolumeRatio: d("1.2"), BreakoutSessions: 15, BreakoutMaxRangeATR: d("4"),
		BreakoutVolumeRatio: d("1.5"), BreakoutFarStopATR: d("3"), OversoldLookback: 60, OversoldDrawdown: d("0.25"),
		TrendBreakVolumeRatio: d("1.5"), StopBufferATR: d("0.25"), NoRepeatSessions: 10,
	}
}

func (p *Params) fields() (map[string]*int, map[string]*decimal.Decimal) {
	return map[string]*int{
			"swing_k": &p.SwingK, "ma_slope_sessions": &p.MASlopeSessions, "level_lookback": &p.LevelLookback,
			"gap_lookback": &p.GapLookback, "big_bar_lookback": &p.BigBarLookback,
			"pullback_high_sessions": &p.PullbackHighSessions, "pullback_low_sessions": &p.PullbackLowSessions,
			"pullback_min_sessions": &p.PullbackMinSessions, "breakout_sessions": &p.BreakoutSessions,
			"oversold_lookback": &p.OversoldLookback, "no_repeat_sessions": &p.NoRepeatSessions,
		}, map[string]*decimal.Decimal{
			"level_merge_atr": &p.LevelMergeATR, "big_bar_range_atr": &p.BigBarRangeATR,
			"big_bar_volume_ratio": &p.BigBarVolumeRatio, "pullback_touch_atr": &p.PullbackTouchATR,
			"pullback_volume_ratio": &p.PullbackVolumeRatio, "pullback_today_volume_ratio": &p.PullbackTodayVolumeRatio,
			"breakout_max_range_atr": &p.BreakoutMaxRangeATR, "breakout_volume_ratio": &p.BreakoutVolumeRatio,
			"breakout_far_stop_atr": &p.BreakoutFarStopATR, "oversold_drawdown": &p.OversoldDrawdown,
			"trend_break_volume_ratio": &p.TrendBreakVolumeRatio, "stop_buffer_atr": &p.StopBufferATR,
		}
}

// asText is Python's str() of a configuration value read from JSON.
func asText(value any) string {
	switch v := value.(type) {
	case json.Number:
		if !strings.ContainsAny(string(v), ".eE") {
			return string(v)
		}
		if f, err := v.Float64(); err == nil {
			return indicators.FloatText(f)
		}
		return string(v)
	case float64:
		return indicators.FloatText(v)
	default:
		return fmt.Sprint(v)
	}
}

// With applies overrides (dataclasses.replace); an unknown key or an unusable value is an error.
func (p Params) With(overrides map[string]any) (Params, error) {
	integers, decimals := p.fields()
	for key, value := range overrides {
		if target, ok := integers[key]; ok {
			var n int
			var err error
			switch v := value.(type) {
			case int:
				n = v
			case json.Number:
				n, err = strconv.Atoi(string(v))
			case float64:
				if n = int(v); float64(n) != v {
					err = fmt.Errorf("not an integer")
				}
			default:
				err = fmt.Errorf("not an integer")
			}
			if err != nil {
				return Params{}, fmt.Errorf("v3.signals.%s: %v 不是整数", key, value)
			}
			*target = n
			continue
		}
		target, ok := decimals[key]
		if !ok {
			return Params{}, fmt.Errorf("v3.signals 里有未知的参数 %s", key)
		}
		parsed, err := decimal.NewFromString(asText(value))
		if err != nil {
			return Params{}, fmt.Errorf("v3.signals.%s: %v 不是数字", key, value)
		}
		*target = parsed
	}
	return p, nil
}

// MarshalJSON writes the Decimal fields the way str() does.
func (p Params) MarshalJSON() ([]byte, error) {
	integers, decimals := p.fields()
	out := map[string]any{}
	for key, v := range integers {
		out[key] = *v
	}
	for key, v := range decimals {
		out[key] = indicators.Dec(*v)
	}
	return json.Marshal(out)
}

// Fact is one entry of a signal's facts. Value is a decimal.Decimal, an indicators.Date, a string, a []string or nil.
type Fact struct {
	Key   string
	Value any
}

// Facts keeps the order of the Python dict.
type Facts []Fact

// Get returns the value of key, nil when it is absent or None.
func (f Facts) Get(key string) any {
	for _, fact := range f {
		if fact.Key == key {
			return fact.Value
		}
	}
	return nil
}

func (f Facts) MarshalJSON() ([]byte, error) {
	var out bytes.Buffer
	out.WriteByte('{')
	for i, fact := range f {
		if i > 0 {
			out.WriteByte(',')
		}
		value := fact.Value
		if d, ok := value.(decimal.Decimal); ok {
			value = indicators.Dec(d)
		}
		key, err := json.Marshal(fact.Key)
		if err != nil {
			return nil, err
		}
		data, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		out.Write(key)
		out.WriteByte(':')
		out.Write(data)
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}

// Signal is one signal that appears on a session. Stop is nil for the holding signals.
type Signal struct {
	Kind  string          `json:"kind"`
	Stop  *indicators.Dec `json:"stop"`
	Facts Facts           `json:"facts"`
}

// Mean is sum(values) / len(values).
func Mean(values []decimal.Decimal) decimal.Decimal {
	return indicators.Div(indicators.Sum(values), indicators.Int(int64(len(values))))
}

// TrendLabel is trend_label: up / down / flat / insufficient. highs and lows are confirmed as of the day.
func TrendLabel(close decimal.Decimal, ma50, ma50Before *decimal.Decimal, highs, lows []swings.Point) string {
	if ma50 == nil || ma50Before == nil || len(highs) < 2 || len(lows) < 2 {
		return "insufficient"
	}
	compare := func(points []swings.Point) int {
		return points[len(points)-1].Price.D().Cmp(points[len(points)-2].Price.D())
	}
	high, low := compare(highs), compare(lows)
	if close.GreaterThan(*ma50) && ma50.GreaterThan(*ma50Before) && high > 0 && low > 0 {
		return "up"
	}
	if close.LessThan(*ma50) && ma50.LessThan(*ma50Before) && high < 0 && low < 0 {
		return "down"
	}
	return "flat"
}

// Series holds the Decimal columns of the bars and the per-session values, each from the bars up to that session.
type Series struct {
	Bars          []indicators.Bar
	P             Params
	Dates         []time.Time
	O, H, L, C, V []decimal.Decimal

	first  int // the first bar of the window swing points are read from
	points *swings.Points
	atr    map[int]*decimal.Decimal
	ma     map[[2]int]*decimal.Decimal
	trend  map[int]string
}

// NewSeries prepares the bars; it computes nothing yet.
func NewSeries(bars []indicators.Bar, p Params) *Series {
	s := &Series{Bars: bars, P: p, atr: map[int]*decimal.Decimal{}, ma: map[[2]int]*decimal.Decimal{},
		trend: map[int]string{}}
	for _, b := range bars {
		s.Dates = append(s.Dates, b.Date)
		s.O = append(s.O, b.Open)
		s.H = append(s.H, b.High)
		s.L = append(s.L, b.Low)
		s.C = append(s.C, b.Close)
		s.V = append(s.V, indicators.Int(b.Volume))
	}
	return s
}

// Swings are the confirmed swing points of the whole series.
func (s *Series) Swings() swings.Points {
	if s.points == nil {
		p := swings.Find(s.Bars, s.P.SwingK)
		s.points = &p
	}
	return *s.points
}

// Window limits the confirmed swing points to those a series of the bars from index first on would find, so that one
// long series reads like a check-up of the last bars only.
func (s *Series) Window(first int) {
	if first != s.first {
		s.first, s.trend = first, map[int]string{}
	}
}

// confirmed returns the points known on session t: those with SwingK bars before them inside the window and SwingK
// bars after them up to t. Points are ascending.
func (s *Series) confirmed(points []swings.Point, t int) []swings.Point {
	from := func(index int) int {
		n, _ := slices.BinarySearchFunc(points, index, func(p swings.Point, i int) int { return p.Index - i })
		return n
	}
	first, end := from(s.first+s.P.SwingK), from(t-s.P.SwingK+1)
	return points[min(first, end):end]
}

func (s *Series) HighsAt(t int) []swings.Point { return s.confirmed(s.Swings().Highs, t) }

func (s *Series) LowsAt(t int) []swings.Point { return s.confirmed(s.Swings().Lows, t) }

// ATR is the ATR14 of session t, nil without enough bars.
func (s *Series) ATR(t int) *decimal.Decimal {
	if t < atrBars-1 {
		return nil
	}
	v, ok := s.atr[t]
	if !ok {
		v = indicators.ATR14(s.Bars[t-atrBars+1 : t+1])
		s.atr[t] = v
	}
	return v
}

// MA is the mean close of the n sessions ending at t, nil without enough bars.
func (s *Series) MA(n, t int) *decimal.Decimal {
	if t < n-1 {
		return nil
	}
	v, ok := s.ma[[2]int{n, t}]
	if !ok {
		mean := Mean(s.C[t-n+1 : t+1])
		v = &mean
		s.ma[[2]int{n, t}] = v
	}
	return v
}

// VolumeRatio is the volume of the session over the 20-session mean volume including that session.
func (s *Series) VolumeRatio(t int) *decimal.Decimal {
	if t < 19 {
		return nil
	}
	average := Mean(s.V[t-19 : t+1])
	if average.IsZero() {
		return nil
	}
	ratio := indicators.Div(s.V[t], average)
	return &ratio
}

// Trend is the trend as of session t.
func (s *Series) Trend(t int) string {
	label, ok := s.trend[t]
	if !ok {
		var before *decimal.Decimal
		if at := t - s.P.MASlopeSessions; at >= 0 {
			before = s.MA(MASlow, at)
		}
		label = TrendLabel(s.C[t], s.MA(MASlow, t), before, s.HighsAt(t), s.LowsAt(t))
		s.trend[t] = label
	}
	return label
}

type hit struct {
	facts Facts
	stop  *decimal.Decimal
}

func stopAt(level, atr decimal.Decimal, p Params) *decimal.Decimal {
	v := indicators.HalfUp(indicators.Sub(level, indicators.Mul(p.StopBufferATR, atr)), 2)
	return &v
}

// highest and lowest are max() and min(): the first of equal values wins, with its exponent.
func highest(values []decimal.Decimal) decimal.Decimal {
	best := values[0]
	for _, v := range values[1:] {
		if v.GreaterThan(best) {
			best = v
		}
	}
	return best
}

func lowest(values []decimal.Decimal) decimal.Decimal {
	best := values[0]
	for _, v := range values[1:] {
		if v.LessThan(best) {
			best = v
		}
	}
	return best
}

// lowestIndex is the earliest session of the lowest low in [from, to).
func (s *Series) lowestIndex(from, to int) int {
	best := from
	for i := from + 1; i < to; i++ {
		if s.L[i].LessThan(s.L[best]) {
			best = i
		}
	}
	return best
}

func dec(p *decimal.Decimal) any {
	if p == nil {
		return nil
	}
	return *p
}

// The raw conditions on session t. Each returns a hit, or a short code naming the first condition that failed.

func (s *Series) pullbackEnd(t int) (*hit, string) {
	p := s.P
	atr, ratio := s.ATR(t), s.VolumeRatio(t)
	if t < 1 || atr == nil || atr.Sign() <= 0 {
		return nil, "history"
	}
	if s.Trend(t-1) != "up" {
		return nil, "trend_not_up"
	}
	highs := s.HighsAt(t)
	if len(highs) == 0 {
		return nil, "no_swing_high"
	}
	high := highs[len(highs)-1]
	hi := high.Index
	if t-hi > p.PullbackHighSessions-1 {
		return nil, "high_too_old"
	}
	if hi+1 > t-1 {
		return nil, "no_pullback"
	}
	pi := s.lowestIndex(hi+1, t)
	low := s.L[pi]
	if t-pi > p.PullbackLowSessions { // P is never today: it is within t-5 .. t-1
		return nil, "low_too_old"
	}
	if pi-hi < p.PullbackMinSessions {
		return nil, "pullback_too_short"
	}
	if s.L[t].LessThan(low) {
		return nil, "new_low_today"
	}
	var base *swings.Point
	for _, x := range s.LowsAt(t) {
		if x.Index < hi {
			base = &x
		}
	}
	if base == nil {
		return nil, "no_prior_swing_low"
	}
	touch := indicators.Mul(p.PullbackTouchATR, *atr)
	basePrice := base.Price.D()
	support, supportPrice := "", decimal.Decimal{}
	for _, candidate := range []struct {
		kind  string
		level *decimal.Decimal
	}{{"ma20", s.MA(20, pi)}, {"ma50", s.MA(MASlow, pi)}, {"swing_low", &basePrice}} {
		if candidate.level != nil && indicators.Sub(low, *candidate.level).Abs().LessThanOrEqual(touch) {
			support, supportPrice = candidate.kind, *candidate.level
			break
		}
	}
	if support == "" {
		return nil, "not_at_support"
	}
	for i := hi + 1; i <= pi; i++ {
		if s.C[i].LessThan(basePrice) {
			return nil, "closed_below_swing_low"
		}
	}
	pullbackVolume := Mean(s.V[hi+1 : pi+1])
	runUpVolume := Mean(s.V[base.Index+1 : hi+1])
	if !pullbackVolume.LessThan(indicators.Mul(p.PullbackVolumeRatio, runUpVolume)) {
		return nil, "volume_not_dry"
	}
	if !(s.C[t].GreaterThan(s.O[t]) && s.C[t].GreaterThan(s.H[t-1])) {
		return nil, "no_strong_close"
	}
	if ratio == nil || ratio.LessThan(p.PullbackTodayVolumeRatio) {
		return nil, "volume_ratio_low"
	}
	facts := Facts{{"high", high.Price.D()}, {"high_date", high.Date}, {"pullback_low", low},
		{"pullback_date", indicators.Date(s.Dates[pi])}, {"support", support}, {"support_price", supportPrice},
		{"prior_swing_low", basePrice}, {"atr", *atr}, {"volume_ratio", *ratio},
		{"pullback_avg_volume", pullbackVolume}, {"run_up_avg_volume", runUpVolume}}
	return &hit{facts, stopAt(low, *atr, p)}, ""
}

func (s *Series) rangeBreakout(t int) (*hit, string) {
	p := s.P
	atr, ratio := s.ATR(t-1), s.VolumeRatio(t) // the ATR of yesterday, before the breakout bar
	if t < p.BreakoutSessions || atr == nil || atr.Sign() <= 0 {
		return nil, "history"
	}
	top, bottom := highest(s.H[t-p.BreakoutSessions:t]), lowest(s.L[t-p.BreakoutSessions:t])
	width := indicators.Sub(top, bottom)
	if width.GreaterThan(indicators.Mul(p.BreakoutMaxRangeATR, *atr)) {
		return nil, "range_too_wide"
	}
	if !s.C[t].GreaterThan(top) {
		return nil, "no_breakout"
	}
	if ratio == nil || ratio.LessThan(p.BreakoutVolumeRatio) {
		return nil, "volume_ratio_low"
	}
	middle := indicators.Div(indicators.Add(top, bottom), indicators.Int(2))
	basis, stop := "low", stopAt(bottom, *atr, p)
	under := indicators.Sub(bottom, indicators.Mul(p.StopBufferATR, *atr))
	if indicators.Sub(s.C[t], under).GreaterThan(indicators.Mul(p.BreakoutFarStopATR, *atr)) {
		basis, stop = "middle", stopAt(middle, *atr, p)
	}
	facts := Facts{{"range_high", top}, {"range_low", bottom}, {"range_middle", middle},
		{"range_atr", indicators.Div(width, *atr)}, {"atr", *atr}, {"volume_ratio", *ratio}, {"close", s.C[t]},
		{"stop_basis", basis}}
	return &hit{facts, stop}, ""
}

func (s *Series) oversoldBase(t int) (*hit, string) {
	p := s.P
	atr := s.ATR(t)
	ma20, ma20Before := s.MA(20, t), s.MA(20, t-1)
	if t < 1 || atr == nil || atr.Sign() <= 0 || ma20 == nil || ma20Before == nil {
		return nil, "history"
	}
	l1Index := s.lowestIndex(max(0, t-p.OversoldLookback+1), t+1)
	lows := s.LowsAt(t)
	if !slices.ContainsFunc(lows, func(x swings.Point) bool { return x.Index == l1Index }) {
		return nil, "low_not_confirmed"
	}
	l1 := s.L[l1Index]
	high252 := highest(s.H[max(0, l1Index-251) : l1Index+1]) // as many sessions as exist, up to 252
	if high252.Sign() <= 0 {
		return nil, "history"
	}
	fall := indicators.Sub(high252, l1)
	if fall.LessThan(indicators.Mul(p.OversoldDrawdown, high252)) {
		return nil, "drawdown_too_small"
	}
	last := lows[len(lows)-1]
	if last.Index <= l1Index || !last.Price.D().GreaterThan(l1) {
		return nil, "no_higher_low"
	}
	if !(s.C[t].GreaterThan(*ma20) && s.C[t-1].LessThanOrEqual(*ma20Before)) {
		return nil, "no_cross_above_ma20"
	}
	facts := Facts{{"low", l1}, {"low_date", indicators.Date(s.Dates[l1Index])}, {"high_252", high252},
		{"drawdown", indicators.Div(fall, high252)}, {"higher_low", last.Price.D()}, {"higher_low_date", last.Date},
		{"ma20", *ma20}, {"close", s.C[t]}, {"atr", *atr}}
	return &hit{facts, stopAt(last.Price.D(), *atr, p)}, ""
}

func (s *Series) trendBreak(t int) (*hit, string) {
	if t < 1 {
		return nil, "history"
	}
	ways := []string{}
	var level *decimal.Decimal
	if lows := s.LowsAt(t); len(lows) > 0 {
		price := lows[len(lows)-1].Price.D()
		level = &price
	}
	if level != nil && s.C[t].LessThan(*level) && s.C[t-1].GreaterThanOrEqual(*level) {
		ways = append(ways, "swing_low")
	}
	ma50, ma50Before, ratio := s.MA(MASlow, t), s.MA(MASlow, t-1), s.VolumeRatio(t)
	if ma50 != nil && ma50Before != nil && ratio != nil && s.C[t].LessThan(*ma50) &&
		s.C[t-1].GreaterThanOrEqual(*ma50Before) && ratio.GreaterThanOrEqual(s.P.TrendBreakVolumeRatio) {
		ways = append(ways, "ma50")
	}
	if len(ways) == 0 {
		return nil, "no_break"
	}
	facts := Facts{{"ways", ways}, {"close", s.C[t]}, {"swing_low", dec(level)}, {"ma50", dec(ma50)},
		{"volume_ratio", dec(ratio)}}
	return &hit{facts: facts}, ""
}

func (s *Series) weakening(t int) (*hit, string) {
	highs := s.HighsAt(t)
	if len(highs) < 2 || highs[len(highs)-1].Index != t-s.P.SwingK {
		return nil, "no_new_swing_high"
	}
	newest, previous := highs[len(highs)-1], highs[len(highs)-2]
	if !newest.Price.D().LessThan(previous.Price.D()) {
		return nil, "not_lower_high"
	}
	lows := s.LowsAt(t)
	if !slices.ContainsFunc(lows, func(x swings.Point) bool { return previous.Index < x.Index && x.Index < newest.Index }) {
		return nil, "no_swing_low_between"
	}
	runUpVolume := func(high swings.Point) *decimal.Decimal {
		var base *swings.Point
		for _, x := range lows {
			if x.Index < high.Index {
				base = &x
			}
		}
		if base == nil {
			return nil
		}
		mean := Mean(s.V[base.Index+1 : high.Index+1])
		return &mean
	}
	recent, earlier := runUpVolume(newest), runUpVolume(previous)
	if recent == nil || earlier == nil || !recent.LessThan(*earlier) {
		return nil, "volume_not_lower"
	}
	facts := Facts{{"new_high", newest.Price.D()}, {"new_high_date", newest.Date},
		{"previous_high", previous.Price.D()}, {"previous_high_date", previous.Date}, {"run_up_avg_volume", *recent},
		{"previous_run_up_avg_volume", *earlier}}
	return &hit{facts: facts}, ""
}

// raw evaluates one kind on session t: a hit, or the code of the first failed condition.
func (s *Series) raw(kind string, t int) (*hit, string) {
	if t < 0 {
		return nil, "history"
	}
	switch kind {
	case "pullback_end":
		return s.pullbackEnd(t)
	case "range_breakout":
		return s.rangeBreakout(t)
	case "oversold_base":
		return s.oversoldBase(t)
	case "trend_break":
		return s.trendBreak(t)
	case "weakening":
		return s.weakening(t)
	}
	return nil, "unknown_kind"
}

// Failure is "" when the raw condition of kind holds on session t, else the code of the first failed one.
func (s *Series) Failure(kind string, t int) string {
	_, code := s.raw(kind, t)
	return code
}

// At returns the signals that appear on session t. kinds limits which are evaluated (nil: all five); repeatSince (a
// holding's start session) limits the no-repeat look-back of the trend break to sessions on or after that date.
func (s *Series) At(t int, kinds []string, repeatSince *time.Time) []Signal {
	out := []Signal{}
	for _, kind := range append(slices.Clone(BuyKinds), HoldKinds...) {
		if kinds != nil && !slices.Contains(kinds, kind) {
			continue
		}
		today, _ := s.raw(kind, t)
		if today == nil {
			continue
		}
		var since *time.Time
		if kind == "trend_break" {
			since = repeatSince
		}
		repeated := false
		for back := 1; back <= s.P.NoRepeatSessions && !repeated; back++ {
			if since == nil || t-back < 0 || !s.Dates[t-back].Before(*since) {
				earlier, _ := s.raw(kind, t-back)
				repeated = earlier != nil
			}
		}
		if !repeated {
			out = append(out, Signal{Kind: kind, Stop: indicators.DecPtr(today.stop), Facts: today.facts})
		}
	}
	return out
}

// On is signals_on: the signals of the last bar's session. It does not apply the check-up's trend gate.
func On(bars []indicators.Bar, p Params, repeatSince *time.Time) []Signal {
	if len(bars) == 0 {
		return []Signal{}
	}
	return NewSeries(bars, p).At(len(bars)-1, nil, repeatSince)
}
