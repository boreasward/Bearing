// Package checkup ports analysis/checkup.py (trend state, key price levels, the day's signals and the fixed sentences
// explaining them) and analysis/background.py (valuation and earnings growth).
package checkup

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/domain/signals"
	"github.com/boreasward/Bearing/backend/internal/domain/swings"
)

var (
	TrendText = map[string]string{"up": "上升", "down": "下降", "flat": "横盘", "insufficient": "数据不足"}
	LevelText = map[string]string{
		"swing_high": "波段高点", "swing_low": "波段低点", "ma20": "20 日线", "ma50": "50 日线", "ma200": "200 日线",
		"high_252": "52 周高点", "low_252": "52 周低点", "gap_top": "缺口上沿", "gap_bottom": "缺口下沿",
		"big_bar_high": "放量 K 线高点", "big_bar_low": "放量 K 线低点",
	}
)

// MinBars is the 50-session average plus the 10-session look-back for its slope.
const MinBars = 60

// Fixed sentences.
const (
	reasonInsufficient = "数据不足：日线 %d 根，已确认的波段高点 %d 个、波段低点 %d 个"
	reasonAverage      = "%s，%s"
	reasonSwings       = "最近两个波段高点%s，最近两个波段低点%s"
)

var (
	closeVsMA50  = map[int]string{1: "收盘在 50 日线上方", -1: "收盘在 50 日线下方", 0: "收盘与 50 日线持平"}
	ma50Slope    = map[int]string{1: "50 日线向上", -1: "50 日线向下", 0: "50 日线走平"}
	swingMove    = map[int]string{1: "抬高", -1: "降低", 0: "持平"}
	signalReason = map[string]string{
		"pullback_end": "回调结束：{high_date} 波段高点 {high} 之后缩量回调，{pullback_date} 最低 {pullback_low}，" +
			"靠近 {support} {support_price}；今日放量阳线收在昨日最高之上，量比 {volume_ratio}",
		"range_breakout": "整理突破：前 15 个交易日区间 {range_low} 至 {range_high}（{range_atr} 倍 ATR），" +
			"今日收盘 {close} 突破上沿，量比 {volume_ratio}",
		"oversold_base": "超跌企稳：最低价 {low}（{low_date}）比 252 日高点 {high_252} 低 {drawdown}，" +
			"之后低点抬高到 {higher_low}（{higher_low_date}），今日收盘 {close} 站上 20 日线 {ma20}",
		"weakening": "形态走弱：新确认的波段高点 {new_high}（{new_high_date}）低于前一个 {previous_high}" +
			"（{previous_high_date}），这段上涨日均量 {run_up_avg_volume} 小于前一段 {previous_run_up_avg_volume}",
	}
	trendBreakReason = map[string]string{
		"swing_low": "收盘 {close} 跌破最近波段低点 {swing_low}",
		"ma50":      "放量收盘 {close} 跌破 50 日线 {ma50}，量比 {volume_ratio}",
	}
	priceKeys = []string{"high", "pullback_low", "support_price", "range_low", "range_high", "close", "low", "high_252",
		"higher_low", "ma20", "new_high", "previous_high"}
)

// Level is a key price level.
type Level struct {
	Price indicators.Dec   `json:"price"`
	Kind  string           `json:"kind"`
	Date  *indicators.Date `json:"date"`
}

func (l Level) ordinal() int64 {
	if l.Date == nil {
		return 0
	}
	// Only the order and the presence matter: a date sorts after "no date", then by day.
	return l.Date.T().Unix()
}

// Neighbours are the closest levels on each side of a price, nearest first.
type Neighbours struct {
	Above []Level `json:"above"`
	Below []Level `json:"below"`
}

// Result is the check-up of one stock on the last bar's session.
type Result struct {
	Status    string           `json:"status"`
	Session   *indicators.Date `json:"session"`
	Close     *indicators.Dec  `json:"close"`
	ATR       *indicators.Dec  `json:"atr"`
	Trend     string           `json:"trend"`
	PrevTrend string           `json:"prev_trend"`
	Reasons   []string         `json:"reasons"`
	Levels    []Level          `json:"levels"`
	Signals   []signals.Signal `json:"signals"`
}

// TrendState is the trend as of the last bar from the confirmed swing points passed in.
func TrendState(bars []indicators.Bar, points swings.Points, p signals.Params) string {
	n, before := len(bars), p.MASlopeSessions
	if n < signals.MASlow+before {
		return "insufficient"
	}
	s := signals.NewSeries(bars, p)
	return signals.TrendLabel(s.C[n-1], s.MA(signals.MASlow, n-1), s.MA(signals.MASlow, n-1-before),
		points.Highs, points.Lows)
}

// KeyLevels are the price levels around the last close, highest first. atr (today's) is the distance unit of the
// swing-point merge; without one the points are not merged.
func KeyLevels(bars []indicators.Bar, points swings.Points, atr *decimal.Decimal, p signals.Params) []Level {
	s, n := signals.NewSeries(bars, p), len(bars)
	out := []Level{}
	add := func(price decimal.Decimal, kind string, at int) {
		level := Level{Price: indicators.Dec(price), Kind: kind}
		if at >= 0 {
			date := indicators.Date(s.Dates[at])
			level.Date = &date
		}
		out = append(out, level)
	}

	for _, side := range []struct {
		kind   string
		points []swings.Point
	}{{"swing_high", points.Highs}, {"swing_low", points.Lows}} {
		var kept []swings.Point
		for i := len(side.points) - 1; i >= 0; i-- { // newest first: of two close points the newer stays
			point := side.points[i]
			if point.Index < n-p.LevelLookback {
				continue
			}
			apart := atr == nil || atr.Sign() <= 0 || !slices.ContainsFunc(kept, func(q swings.Point) bool {
				return indicators.Sub(point.Price.D(), q.Price.D()).Abs().LessThan(indicators.Mul(p.LevelMergeATR, *atr))
			})
			if apart {
				kept = append(kept, point)
			}
		}
		for _, point := range kept {
			add(point.Price.D(), side.kind, point.Index)
		}
	}

	for _, size := range []int{20, 50, 200} {
		if average := s.MA(size, n-1); average != nil {
			add(*average, fmt.Sprintf("ma%d", size), -1)
		}
	}

	if n >= 252 {
		top, bottom := s.H[n-252], s.L[n-252]
		for i := n - 251; i < n; i++ {
			if s.H[i].GreaterThan(top) {
				top = s.H[i]
			}
			if s.L[i].LessThan(bottom) {
				bottom = s.L[i]
			}
		}
		topAt, bottomAt := 0, 0
		for i := n - 252; i < n; i++ {
			if s.H[i].Equal(top) {
				topAt = i
			}
			if s.L[i].Equal(bottom) {
				bottomAt = i
			}
		}
		add(top, "high_252", topAt)
		add(bottom, "low_252", bottomAt)
	}

	// stays reports whether every later bar kept clear of the gap's edge.
	stays := func(from int, clear func(j int) bool) bool {
		for j := from; j < n; j++ {
			if !clear(j) {
				return false
			}
		}
		return true
	}
	for i := max(1, n-p.GapLookback); i < n; i++ {
		switch {
		case s.L[i].GreaterThan(s.H[i-1]) && stays(i+1, func(j int) bool { return s.L[j].GreaterThanOrEqual(s.H[i-1]) }):
			add(s.L[i], "gap_top", i)
			add(s.H[i-1], "gap_bottom", i)
		case s.H[i].LessThan(s.L[i-1]) && stays(i+1, func(j int) bool { return s.H[j].LessThanOrEqual(s.L[i-1]) }):
			add(s.L[i-1], "gap_top", i)
			add(s.H[i], "gap_bottom", i)
		}
	}

	for i := max(0, n-p.BigBarLookback); i < n; i++ {
		dayATR, ratio := s.ATR(i), s.VolumeRatio(i)
		if dayATR != nil && dayATR.Sign() > 0 && ratio != nil &&
			indicators.Sub(s.H[i], s.L[i]).GreaterThanOrEqual(indicators.Mul(p.BigBarRangeATR, *dayATR)) &&
			ratio.GreaterThanOrEqual(p.BigBarVolumeRatio) {
			add(s.H[i], "big_bar_high", i)
			add(s.L[i], "big_bar_low", i)
		}
	}

	slices.SortStableFunc(out, func(a, b Level) int {
		if c := b.Price.D().Cmp(a.Price.D()); c != 0 {
			return c
		}
		return cmp.Or(strings.Compare(a.Kind, b.Kind), cmp.Compare(a.ordinal(), b.ordinal()))
	})
	return out
}

// Nearest are the n closest levels above and below close. A level at the close is on neither side.
func Nearest(levels []Level, close decimal.Decimal, n int) Neighbours {
	side := func(sign int) []Level {
		found := []Level{}
		for _, l := range levels {
			if l.Price.D().Cmp(close) == sign {
				found = append(found, l)
			}
		}
		slices.SortStableFunc(found, func(a, b Level) int {
			if c := a.Price.D().Cmp(b.Price.D()); c != 0 {
				return sign * c
			}
			return cmp.Or(strings.Compare(a.Kind, b.Kind), cmp.Compare(a.ordinal(), b.ordinal()))
		})
		return found[:min(n, len(found))]
	}
	return Neighbours{Above: side(1), Below: side(-1)}
}

func trendReasons(bars []indicators.Bar, points swings.Points, trend string, p signals.Params) []string {
	if trend == "insufficient" {
		return []string{fmt.Sprintf(reasonInsufficient, len(bars), len(points.Highs), len(points.Lows))}
	}
	s, n := signals.NewSeries(bars, p), len(bars)
	ma50, before := s.MA(signals.MASlow, n-1), s.MA(signals.MASlow, n-1-p.MASlopeSessions)
	move := func(list []swings.Point) string {
		return swingMove[list[len(list)-1].Price.D().Cmp(list[len(list)-2].Price.D())]
	}
	return []string{
		fmt.Sprintf(reasonAverage, closeVsMA50[s.C[n-1].Cmp(*ma50)], ma50Slope[ma50.Cmp(*before)]),
		fmt.Sprintf(reasonSwings, move(points.Highs), move(points.Lows)),
	}
}

func fill(template string, values map[string]string) string {
	pairs := make([]string, 0, 2*len(values))
	for key, value := range values {
		pairs = append(pairs, "{"+key+"}", value)
	}
	return strings.NewReplacer(pairs...).Replace(template)
}

func priceText(value any) string {
	if d, ok := value.(decimal.Decimal); ok {
		return indicators.PriceText(&d)
	}
	return indicators.PriceText(nil)
}

// SignalReason is signal_reason: the fixed sentence of a signal with its numbers.
func SignalReason(signal signals.Signal) string {
	kind, facts := signal.Kind, signal.Facts
	if kind == "trend_break" {
		ratio := "—"
		if d, ok := facts.Get("volume_ratio").(decimal.Decimal); ok {
			ratio = indicators.QuantizedText(d, 2, indicators.HalfUp)
		}
		values := map[string]string{"close": priceText(facts.Get("close")), "swing_low": priceText(facts.Get("swing_low")),
			"ma50": priceText(facts.Get("ma50")), "volume_ratio": ratio}
		var ways []string
		found, _ := facts.Get("ways").([]string)
		for _, way := range found {
			ways = append(ways, fill(trendBreakReason[way], values))
		}
		return signals.Text[kind] + "：" + strings.Join(ways, "；")
	}
	shown := map[string]string{}
	for _, fact := range facts {
		d, isDecimal := fact.Value.(decimal.Decimal)
		switch {
		case slices.Contains(priceKeys, fact.Key):
			shown[fact.Key] = priceText(fact.Value)
		case isDecimal && fact.Key == "drawdown":
			shown[fact.Key] = indicators.QuantizedText(indicators.Mul(d, indicators.Int(100)), 1, indicators.HalfUp) + "%"
		case isDecimal && (fact.Key == "run_up_avg_volume" || fact.Key == "previous_run_up_avg_volume"):
			shown[fact.Key] = indicators.QuantizedText(d, 0, indicators.HalfUp)
		case isDecimal:
			shown[fact.Key] = indicators.QuantizedText(d, 2, indicators.HalfUp)
		case fact.Key == "support":
			shown[fact.Key] = LevelText[fmt.Sprint(fact.Value)]
		default:
			shown[fact.Key] = fmt.Sprint(fact.Value) // dates print as 2026-01-02
		}
	}
	return fill(signalReason[kind], shown)
}

// Run is checkup(): status "insufficient" when the history cannot give a trend; then no signals are computed, but the
// levels that can be computed are still given.
func Run(bars []indicators.Bar, p signals.Params) Result {
	points := swings.Find(bars, p.SwingK)
	trend := TrendState(bars, points, p)
	var previous []indicators.Bar
	if len(bars) > 0 {
		previous = bars[:len(bars)-1]
	}
	prevTrend := TrendState(previous, swings.Find(previous, p.SwingK), p)
	atr := indicators.ATR14(bars)
	out := Result{Status: "insufficient", ATR: indicators.DecPtr(atr), Trend: trend, PrevTrend: prevTrend,
		Levels: []Level{}, Signals: []signals.Signal{}}
	if trend != "insufficient" {
		out.Status = "ok"
		out.Signals = signals.On(bars, p, nil)
	}
	out.Reasons = trendReasons(bars, points, trend, p)
	for _, signal := range out.Signals {
		out.Reasons = append(out.Reasons, SignalReason(signal))
	}
	if len(bars) > 0 {
		last := bars[len(bars)-1]
		session, close := indicators.Date(last.Date), indicators.Dec(last.Close)
		out.Session, out.Close = &session, &close
		out.Levels = KeyLevels(bars, points, atr, p)
	}
	return out
}
