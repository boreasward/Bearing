package retrospect

import (
	"bytes"
	"encoding/json"
	"sort"
	"strconv"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/calendar"
	"github.com/boreasward/Bearing/backend/internal/domain/signals"
)

// IsWeekEnd reports whether the next session falls in another ISO week.
func IsWeekEnd(session time.Time) bool {
	nextYear, nextWeek := calendar.AddTradingDays(session, 1).ISOWeek()
	year, week := calendar.Day(session).ISOWeek()
	return nextYear != year || nextWeek != week
}

// WeekBounds is the Monday of session's week and session itself.
func WeekBounds(session time.Time) (time.Time, time.Time) {
	day := calendar.Day(session)
	return day.AddDate(0, 0, -((int(day.Weekday()) + 6) % 7)), day
}

// Signal is a signal row of the week.
type Signal struct {
	Kind    string
	Outcome string
}

// KindCount is how often a signal type appeared in the week and how often it became a plan.
type KindCount struct {
	Kind    string `json:"kind"`
	Text    string `json:"text"`
	Count   int    `json:"count"`
	Planned int    `json:"planned"`
}

// Signals is the week's signals; types that did not appear are not listed.
type Signals struct {
	Total int         `json:"total"`
	Kinds []KindCount `json:"kinds"`
}

// TagCount is one tag text and how many records of the week carry it.
type TagCount struct {
	Text  string
	Count int
}

// TagCounts marshals as an object, keys in the order first seen.
type TagCounts []TagCount

// MarshalJSON writes the object.
func (c TagCounts) MarshalJSON() ([]byte, error) {
	var out bytes.Buffer
	out.WriteByte('{')
	for i, item := range c {
		if i > 0 {
			out.WriteByte(',')
		}
		key, err := json.Marshal(item.Text)
		if err != nil {
			return nil, err
		}
		out.Write(key)
		out.WriteByte(':')
		out.WriteString(strconv.Itoa(item.Count))
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}

// Closed is a plan closed in the week.
type Closed struct {
	PlanID     int64      `json:"plan_id"`
	Ticker     string     `json:"ticker"`
	RMultiple  *basis.Dec `json:"r_multiple"`
	ExitReason *string    `json:"exit_reason"`
	Tags       []string   `json:"tags"`
}

// NotBought is a planned plan of the week that was never bought.
type NotBought struct {
	PlanID       int64       `json:"plan_id"`
	Ticker       string      `json:"ticker"`
	EndReason    *string     `json:"end_reason"`
	Hypothetical *Simulation `json:"hypothetical"`
}

// Summary is the retrospect of one week (spec §5.4).
type Summary struct {
	WeekStart   basis.Date  `json:"week_start"`
	WeekEnd     basis.Date  `json:"week_end"`
	Ended       int         `json:"ended"`
	Followed    int         `json:"followed"`
	Deviated    int         `json:"deviated"` // carries a deviation tag; not the complement of Followed
	TagCounts   TagCounts   `json:"tag_counts"`
	Closed      []Closed    `json:"closed"`
	TotalR      basis.Dec   `json:"total_r"`
	NotBought   []NotBought `json:"not_bought"`
	EquityStart *basis.Dec  `json:"equity_start"`
	EquityEnd   *basis.Dec  `json:"equity_end"`
	RealizedPnl basis.Dec   `json:"realized_pnl"`
	Signals     Signals     `json:"signals"`
}

// WeekInput is what a week's summary is made from.
type WeekInput struct {
	Records     []Record
	WeekStart   time.Time
	WeekEnd     time.Time
	EquityStart *decimal.Decimal
	EquityEnd   *decimal.Decimal
	RealizedPnl decimal.Decimal
	Signals     []Signal
}

// WeeklySummary counts only records whose ended session falls in the week; tag_counts counts deviation tags only.
func WeeklySummary(in WeekInput) Summary {
	start, end := calendar.Day(in.WeekStart), calendar.Day(in.WeekEnd)
	out := Summary{
		WeekStart: basis.DateOf(start), WeekEnd: basis.DateOf(end), TagCounts: TagCounts{}, Closed: []Closed{},
		NotBought: []NotBought{}, EquityStart: opt(in.EquityStart), EquityEnd: opt(in.EquityEnd),
		RealizedPnl: basis.D(in.RealizedPnl), Signals: Signals{Total: len(in.Signals), Kinds: []KindCount{}},
	}
	seen := map[string]int{}
	total := basis.Zero()
	for _, record := range in.Records {
		if record.EndedSession == nil || record.EndedSession.Time().Before(start) || record.EndedSession.Time().After(end) {
			continue
		}
		out.Ended++
		if record.Followed {
			out.Followed++
		}
		texts := []string{}
		deviated := false
		for _, t := range record.Tags {
			deviated = deviated || deviationCodes[t.Code]
			if t.Code == notFilled {
				continue
			}
			texts = append(texts, t.Text)
			if i, ok := seen[t.Text]; ok {
				out.TagCounts[i].Count++
			} else {
				seen[t.Text] = len(out.TagCounts)
				out.TagCounts = append(out.TagCounts, TagCount{t.Text, 1})
			}
		}
		if deviated {
			out.Deviated++
		}
		if record.Status == "closed" {
			result, _ := Plan{Outcome: record.Outcome}.outcome()
			out.Closed = append(out.Closed, Closed{record.PlanID, record.Ticker, record.RMultiple, result.ExitReason, texts})
			if record.RMultiple != nil {
				total = basis.Add(total, record.RMultiple.Decimal())
			}
		} else if record.Kind == "planned" {
			out.NotBought = append(out.NotBought, NotBought{record.PlanID, record.Ticker, record.EndReason, record.Hypothetical})
		}
	}
	out.TotalR = basis.D(total)
	for _, kind := range signals.Kinds() {
		count := KindCount{Kind: kind, Text: signals.NameOf(kind)}
		for _, row := range in.Signals {
			if row.Kind != kind {
				continue
			}
			count.Count++
			if row.Outcome == "planned" {
				count.Planned++
			}
		}
		if count.Count > 0 {
			out.Signals.Kinds = append(out.Signals.Kinds, count)
		}
	}
	return out
}

// Stat is one group of the rule statistics; a group under the minimum sample gives only its size.
type Stat struct {
	Group        string     `json:"group"`
	Sample       int        `json:"sample"`
	WinRate      *basis.Dec `json:"win_rate"`
	AvgR         *basis.Dec `json:"avg_r"`
	TotalR       *basis.Dec `json:"total_r"`
	Insufficient bool       `json:"insufficient"`
}

// RuleStats groups by key ("signal_kinds" or "industry"). The realized table reads the R of closed planned plans, the
// hypothetical one the R of simulations that exited; the two are never added together (spec §5.5).
func RuleStats(records []Record, key string, realized bool, minSample int) []Stat {
	var order []string
	samples := map[string][]decimal.Decimal{}
	for _, record := range records {
		var value *basis.Dec
		if realized {
			if record.Status != "closed" || record.Kind != "planned" {
				continue
			}
			value = record.RMultiple
		} else {
			simulation := record.Hypothetical
			if simulation == nil || simulation.Status == nil || *simulation.Status != "exited" {
				continue
			}
			value = simulation.RMultiple
		}
		if value == nil {
			continue
		}
		var members []string
		switch {
		case key == "signal_kinds":
			members = record.Groups.SignalKinds
		case record.Groups.Industry != nil && *record.Groups.Industry != "":
			members = []string{*record.Groups.Industry}
		}
		for _, group := range members {
			if _, ok := samples[group]; !ok {
				order = append(order, group)
			}
			samples[group] = append(samples[group], value.Decimal())
		}
	}
	stats := []Stat{}
	for _, group := range order {
		values := samples[group]
		stat := Stat{Group: group, Sample: len(values), Insufficient: len(values) < minSample}
		if !stat.Insufficient {
			wins := int64(0)
			total := basis.Zero()
			for _, value := range values {
				if value.Sign() > 0 {
					wins++
				}
				total = basis.Add(total, value)
			}
			n := basis.FromInt(int64(len(values)))
			winRate, avg, sum := basis.D(basis.MustQuo(basis.FromInt(wins), n)), basis.D(basis.MustQuo(total, n)), basis.D(total)
			stat.WinRate, stat.AvgR, stat.TotalR = &winRate, &avg, &sum
		}
		stats = append(stats, stat)
	}
	sort.SliceStable(stats, func(i, j int) bool {
		if stats[i].Sample != stats[j].Sample {
			return stats[i].Sample > stats[j].Sample
		}
		return stats[i].Group < stats[j].Group
	})
	return stats
}
