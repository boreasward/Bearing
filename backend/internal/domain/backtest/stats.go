package backtest

// analysis/backtest_stats.py: group statistics of the backtest trades with level-by-level fallback. A group's numbers
// use only the trades with an outcome: exited and not_filled rows are its signals, exited rows its fills. The numbers
// are strings, so a summary survives JSON unchanged.

import (
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
)

var (
	regimes     = []string{"risk_on", "neutral", "risk_off"} // "insufficient" cannot key a cell
	exitReasons = []string{"initial_stop", "trailing_stop", "trend_broken", "cap"}
)

// Stats are the numbers of one group.
type Stats struct {
	Signals         int                `json:"signals"`
	Filled          int                `json:"filled"`
	FillRate        string             `json:"fill_rate"`
	Tickers         int                `json:"tickers"`
	Months          int                `json:"months"`
	WinRate         string             `json:"win_rate"`
	AvgR            string             `json:"avg_r"`
	MedianR         string             `json:"median_r"`
	Q1R             string             `json:"q1_r"`
	Q3R             string             `json:"q3_r"`
	Payoff          *string            `json:"payoff"`
	MaxLosingStreak int                `json:"max_losing_streak"`
	HoldMedian      *int               `json:"hold_median"`
	HoldQ1          *int               `json:"hold_q1"`
	HoldQ3          *int               `json:"hold_q3"`
	Exits           map[string]string  `json:"exits"`
	Targets         map[string]string  `json:"targets"`
	Ret             map[string]*string `json:"ret"`

	stored json.RawMessage // the cell as a finished run stored it: it is passed through unchanged
}

// UnmarshalJSON reads a stored cell, keeping its own text.
func (s *Stats) UnmarshalJSON(data []byte) error {
	type plain Stats
	var out plain
	if err := json.Unmarshal(data, &out); err != nil {
		return err
	}
	*s = Stats(out)
	s.stored = append(json.RawMessage(nil), data...)
	return nil
}

// MarshalJSON writes a stored cell as it was read, a computed one field by field.
func (s Stats) MarshalJSON() ([]byte, error) {
	if s.stored != nil {
		return s.stored, nil
	}
	type plain Stats
	return json.Marshal(plain(s))
}

// empty is a stored cell that is null: Python's dict.get then finds nothing.
func (s Stats) empty() bool { return string(s.stored) == "null" }

// text quantizes half up; a zero never carries a minus sign.
func text(value decimal.Decimal, places int32) string {
	return indicators.Text(indicators.HalfUp(value, places))
}

func ratio(count, total int) decimal.Decimal {
	return indicators.Div(indicators.Int(int64(count)), indicators.Int(int64(total)))
}

func mean(values []decimal.Decimal) decimal.Decimal {
	return indicators.Div(indicators.Sum(values), indicators.Int(int64(len(values))))
}

// quartiles is statistics.quantiles(values, n=4, method="inclusive"); one value is its own three.
func quartiles(values []decimal.Decimal) [3]decimal.Decimal {
	if len(values) < 2 {
		return [3]decimal.Decimal{values[0], values[0], values[0]}
	}
	data := slices.SortedStableFunc(slices.Values(values), decimal.Decimal.Cmp)
	var out [3]decimal.Decimal
	m := len(data) - 1
	for i := 1; i < 4; i++ {
		j, delta := i*m/4, i*m%4
		interpolated := indicators.Add(indicators.Mul(data[j], indicators.Int(int64(4-delta))),
			indicators.Mul(data[j+1], indicators.Int(int64(delta))))
		out[i-1] = indicators.Div(interpolated, indicators.Int(4))
	}
	return out
}

func outcomes(trades []TradeRow) []TradeRow {
	var out []TradeRow
	for _, t := range trades {
		if t.Status == "exited" || t.Status == "not_filled" {
			out = append(out, t)
		}
	}
	return out
}

// GroupStats is group_stats(): nil below minSample fills that have a net R.
func GroupStats(trades []TradeRow, minSample int) *Stats {
	found := outcomes(trades)
	var fills, graded []TradeRow
	for _, t := range found {
		if t.Status != "exited" {
			continue
		}
		fills = append(fills, t)
		if t.RNet != nil {
			graded = append(graded, t)
		}
	}
	if len(graded) < minSample || len(graded) == 0 {
		return nil
	}
	slices.SortStableFunc(graded, func(a, b TradeRow) int {
		return cmp.Or(a.FillSession.T().Compare(b.FillSession.T()), strings.Compare(a.Ticker, b.Ticker),
			a.Session.T().Compare(b.Session.T()))
	})
	var rs, wins, losses []decimal.Decimal
	streak, longest := 0, 0
	for _, t := range graded {
		r := t.RNet.D()
		rs = append(rs, r)
		if r.Sign() > 0 {
			wins, streak = append(wins, r), 0
		} else {
			losses, streak = append(losses, r), streak+1
		}
		longest = max(longest, streak)
	}
	q := quartiles(rs)
	out := &Stats{
		Signals: len(found), Filled: len(fills), FillRate: text(ratio(len(fills), len(found)), 3),
		WinRate: text(ratio(len(wins), len(rs)), 3), AvgR: text(mean(rs), 2),
		Q1R: text(q[0], 2), MedianR: text(q[1], 2), Q3R: text(q[2], 2), MaxLosingStreak: longest,
		Exits: map[string]string{}, Targets: map[string]string{}, Ret: map[string]*string{},
	}
	if len(wins) > 0 && len(losses) > 0 {
		if average := mean(losses).Abs(); !average.IsZero() {
			payoff := text(indicators.Div(mean(wins), average), 2)
			out.Payoff = &payoff
		}
	}
	tickers, months := map[string]bool{}, map[string]bool{}
	var holds []decimal.Decimal
	for _, t := range fills {
		tickers[t.Ticker] = true
		months[t.FillSession.T().Format("2006-01")] = true
		if t.SessionsHeld != nil {
			holds = append(holds, indicators.Int(int64(*t.SessionsHeld)))
		}
	}
	out.Tickers, out.Months = len(tickers), len(months)
	if len(holds) > 0 {
		h := quartiles(holds)
		whole := func(d decimal.Decimal) *int { n := int(indicators.HalfUp(d, 0).IntPart()); return &n }
		out.HoldQ1, out.HoldMedian, out.HoldQ3 = whole(h[0]), whole(h[1]), whole(h[2])
	}
	share := func(match func(TradeRow) bool) string {
		n := 0
		for _, t := range fills {
			if match(t) {
				n++
			}
		}
		return text(ratio(n, len(fills)), 2)
	}
	for _, reason := range exitReasons {
		out.Exits[reason] = share(func(t TradeRow) bool { return t.ExitReason != nil && *t.ExitReason == reason })
	}
	for i, key := range []string{"t1", "t2", "t3"} {
		out.Targets[key] = share(func(t TradeRow) bool { return t.Stage >= i+1 })
	}
	for horizon, of := range map[string]func(TradeRow) *indicators.Dec{
		"5":  func(t TradeRow) *indicators.Dec { return t.Ret5 },
		"10": func(t TradeRow) *indicators.Dec { return t.Ret10 },
		"20": func(t TradeRow) *indicators.Dec { return t.Ret20 },
	} {
		var values []decimal.Decimal
		for _, t := range found {
			if v := of(t); v != nil {
				values = append(values, v.D())
			}
		}
		out.Ret[horizon] = nil
		if len(values) > 0 {
			average := text(mean(values), 3)
			out.Ret[horizon] = &average
		}
	}
	return out
}

// ---------------------------------------------------------------- the summary of a run

// Control is the control group set against a signal group.
type Control struct {
	Regime    *string `json:"regime"`
	Industry  *string `json:"industry"`
	Filled    int     `json:"filled"`
	AvgR      *string `json:"avg_r"`
	Ret20     *string `json:"ret20"`
	EdgeR     *string `json:"edge_r"`
	EdgeRet20 *string `json:"edge_ret20"`
}

// KindRow is a row of the by-kind table.
type KindRow struct {
	Kind    string   `json:"kind"`
	Signals int      `json:"signals"`
	Stats   *Stats   `json:"stats"`
	Control *Control `json:"control"`
}

// RegimeRow is a row of the by-kind-and-regime table.
type RegimeRow struct {
	Kind   string `json:"kind"`
	Regime string `json:"regime"`
	Stats  *Stats `json:"stats"`
}

// IndustryRow is a row of the by-kind-and-industry table.
type IndustryRow struct {
	Kind     string `json:"kind"`
	Industry string `json:"industry"`
	Stats    *Stats `json:"stats"`
}

// YearRow is a row of the by-year table; AvgR is nil below the threshold.
type YearRow struct {
	Year    int     `json:"year"`
	Kind    string  `json:"kind"`
	Signals int     `json:"signals"`
	Filled  int     `json:"filled"`
	AvgR    *string `json:"avg_r"`
}

// Tables are the backtest page's four.
type Tables struct {
	ByKind         []KindRow     `json:"by_kind"`
	ByKindRegime   []RegimeRow   `json:"by_kind_regime"`
	ByKindIndustry []IndustryRow `json:"by_kind_industry"`
	ByYear         []YearRow     `json:"by_year"`
}

// Summary is summarize(): cells keyed "<kind>|<regime>|<industry>", controls "<regime>|<industry>", with the later
// parts left empty one level back.
type Summary struct {
	Cells    map[string]Stats `json:"cells"`
	Controls map[string]Stats `json:"controls"`
	Tables   Tables           `json:"tables"`
}

func value(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func cell(kind string, regime, industry *string) string {
	return kind + "|" + value(regime) + "|" + value(industry)
}

func controlKey(regime, industry *string) string { return value(regime) + "|" + value(industry) }

func usable(regime *string) bool { return regime != nil && slices.Contains(regimes, *regime) }

// memberships are the cells a trade of kind counts under: all three levels, minus the ones its regime or industry
// cannot key.
func memberships(kind string, row TradeRow) []string {
	keys := []string{cell(kind, nil, nil)}
	if row.Industry != nil {
		keys = append(keys, cell(kind, nil, row.Industry))
		if usable(row.Regime) {
			keys = append(keys, cell(kind, row.Regime, row.Industry))
		}
	}
	return keys
}

func statsBy(groups map[string][]TradeRow, minSample int) map[string]Stats {
	out := map[string]Stats{}
	for key, rows := range groups {
		if stats := GroupStats(rows, minSample); stats != nil {
			out[key] = *stats
		}
	}
	return out
}

func controlStats(controls []TradeRow, minSample int) map[string]Stats {
	groups := map[string][]TradeRow{}
	for _, row := range controls {
		groups["|"] = append(groups["|"], row)
		if row.Industry != nil {
			key := controlKey(nil, row.Industry)
			groups[key] = append(groups[key], row)
			if usable(row.Regime) {
				key = controlKey(row.Regime, row.Industry)
				groups[key] = append(groups[key], row)
			}
		}
	}
	return statsBy(groups, minSample)
}

// against is _control(): the control group of the same level, falling back on its own: (regime, industry), then
// (industry), then all. Nil when no control level has numbers.
func against(controls map[string]Stats, stats Stats, regime, industry *string) *Control {
	var chain [][2]*string
	if regime != nil && industry != nil {
		chain = append(chain, [2]*string{regime, industry})
	}
	if industry != nil {
		chain = append(chain, [2]*string{nil, industry})
	}
	chain = append(chain, [2]*string{})
	for _, used := range chain {
		found, ok := controls[controlKey(used[0], used[1])]
		if !ok || found.empty() {
			continue
		}
		var average *string
		if found.AvgR != "" {
			average = &found.AvgR
		}
		var own *string
		if stats.AvgR != "" {
			own = &stats.AvgR
		}
		return &Control{Regime: used[0], Industry: used[1], Filled: found.Filled, AvgR: average, Ret20: found.Ret["20"],
			EdgeR: difference(own, average, 2), EdgeRet20: difference(stats.Ret["20"], found.Ret["20"], 3)}
	}
	return nil
}

// difference is a − b at places digits, nil when either side has no number.
func difference(a, b *string, places int32) *string {
	if a == nil || b == nil {
		return nil
	}
	x, errX := decimal.NewFromString(*a)
	y, errY := decimal.NewFromString(*b)
	if errX != nil || errY != nil {
		return nil
	}
	out := text(indicators.Sub(x, y), places)
	return &out
}

// Summarize is summarize(). A trade with several signals counts under each.
func Summarize(trades, controls []TradeRow, minSample int) Summary {
	type yearKind struct {
		year int
		kind string
	}
	groups := map[string][]TradeRow{}
	years := map[yearKind][]TradeRow{}
	var kinds []string // in the order they first appear
	industrySet := map[string]bool{}
	for _, row := range trades {
		for _, kind := range row.Kinds {
			if !slices.Contains(kinds, kind) {
				kinds = append(kinds, kind)
			}
			for _, key := range memberships(kind, row) {
				groups[key] = append(groups[key], row)
			}
			key := yearKind{row.Session.T().Year(), kind}
			years[key] = append(years[key], row)
		}
		if row.Industry != nil {
			industrySet[*row.Industry] = true
		}
	}
	out := Summary{Cells: statsBy(groups, minSample), Controls: controlStats(controls, minSample), Tables: Tables{
		ByKind: []KindRow{}, ByKindRegime: []RegimeRow{}, ByKindIndustry: []IndustryRow{}, ByYear: []YearRow{}}}
	lookup := func(key string) *Stats {
		if stats, ok := out.Cells[key]; ok {
			return &stats
		}
		return nil
	}
	for _, kind := range kinds {
		key := cell(kind, nil, nil)
		row := KindRow{Kind: kind, Signals: len(outcomes(groups[key])), Stats: lookup(key)}
		if row.Stats != nil {
			row.Control = against(out.Controls, *row.Stats, nil, nil)
		}
		out.Tables.ByKind = append(out.Tables.ByKind, row)
	}
	for _, kind := range kinds {
		for _, regime := range regimes {
			var rows []TradeRow
			for _, row := range groups[cell(kind, nil, nil)] {
				if row.Regime != nil && *row.Regime == regime {
					rows = append(rows, row)
				}
			}
			out.Tables.ByKindRegime = append(out.Tables.ByKindRegime, RegimeRow{kind, regime, GroupStats(rows, minSample)})
		}
	}
	industries := slices.Sorted(maps.Keys(industrySet))
	for _, kind := range kinds {
		for _, industry := range industries {
			key := cell(kind, nil, &industry)
			if _, ok := groups[key]; ok {
				out.Tables.ByKindIndustry = append(out.Tables.ByKindIndustry, IndustryRow{kind, industry, lookup(key)})
			}
		}
	}
	keys := slices.SortedFunc(maps.Keys(years), func(a, b yearKind) int {
		return cmp.Or(cmp.Compare(a.year, b.year), strings.Compare(a.kind, b.kind))
	})
	for _, key := range keys {
		found := outcomes(years[key])
		if len(found) == 0 {
			continue
		}
		row := YearRow{Year: key.year, Kind: key.kind, Signals: len(found)}
		var graded []decimal.Decimal
		for _, t := range found {
			if t.Status != "exited" {
				continue
			}
			row.Filled++
			if t.RNet != nil {
				graded = append(graded, t.RNet.D())
			}
		}
		if len(graded) >= minSample && len(graded) > 0 {
			average := text(mean(graded), 2)
			row.AvgR = &average
		}
		out.Tables.ByYear = append(out.Tables.ByYear, row)
	}
	return out
}

// Reference is pick()'s answer: the finest level that has numbers.
type Reference struct {
	Level    string   `json:"level"` // kind_regime_industry / kind_industry / kind
	Regime   *string  `json:"regime"`
	Industry *string  `json:"industry"`
	Stats    Stats    `json:"stats"`
	Control  *Control `json:"control"`
}

// Pick is the reference for a plan today, from kind × regime × industry through kind × industry to kind. A regime that
// is nil or insufficient skips the first level, a nil industry the first two. Nil when no level has numbers.
func Pick(summary Summary, kind string, regime, industry *string) *Reference {
	type level struct {
		name             string
		regime, industry *string
	}
	var levels []level
	if industry != nil && usable(regime) {
		levels = append(levels, level{"kind_regime_industry", regime, industry})
	}
	if industry != nil {
		levels = append(levels, level{"kind_industry", nil, industry})
	}
	levels = append(levels, level{name: "kind"})
	for _, l := range levels {
		if stats, ok := summary.Cells[cell(kind, l.regime, l.industry)]; ok && !stats.empty() {
			return &Reference{Level: l.name, Regime: l.regime, Industry: l.industry, Stats: stats,
				Control: against(summary.Controls, stats, l.regime, l.industry)}
		}
	}
	return nil
}
