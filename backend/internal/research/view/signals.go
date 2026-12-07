package view

import (
	"slices"
	"sort"
	"strconv"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
)

// Horizon is the score of one signal kind that many days after it.
type Horizon struct {
	N    int        `json:"n"`
	Wins int        `json:"wins"`
	Mean *basis.Dec `json:"mean"`
}

// KindStats is one row of the signal statistics.
type KindStats struct {
	Kind       string             `json:"kind"`
	Text       string             `json:"text"`
	Count      int                `json:"count"`
	Sufficient bool               `json:"sufficient"`
	Horizons   map[string]Horizon `json:"horizons"`
}

// Stats is the body of GET /api/signals/stats.
type Stats struct {
	Kinds []KindStats `json:"kinds"`
}

// horizonColumns are the scored returns of v3_signals.
var horizonColumns = []struct {
	days   int
	column string
}{{5, "ret5"}, {10, "ret10"}, {20, "ret20"}}

// SignalStats is facts.watchlist.signal_stats: the buy kinds always, a hold kind once it has occurred.
func SignalStats(tx *gorm.DB, horizons []int, minSample int) (Stats, error) {
	type found struct {
		count    int
		horizons map[int]Horizon
	}
	kinds := map[string]*found{}
	for _, h := range horizonColumns {
		var rows []struct {
			Kind  string
			Count int
			N     int
			Wins  int
			Mean  *basis.Dec
		}
		err := tx.Raw("SELECT kind, count(*) AS count, count(" + h.column + ") AS n, count(*) FILTER (WHERE " + h.column +
			" > 0) AS wins, avg(" + h.column + ") AS mean FROM v3_signals GROUP BY kind").Scan(&rows).Error
		if err != nil {
			return Stats{}, err
		}
		for _, row := range rows {
			item := kinds[row.Kind]
			if item == nil {
				item = &found{count: row.Count, horizons: map[int]Horizon{}}
				kinds[row.Kind] = item
			}
			item.horizons[h.days] = Horizon{N: row.N, Wins: row.Wins, Mean: row.Mean}
		}
	}
	shown := slices.Clone(buyKinds)
	for _, kind := range holdKinds {
		if kinds[kind] != nil {
			shown = append(shown, kind)
		}
	}
	out := Stats{Kinds: []KindStats{}}
	for _, kind := range shown {
		row := KindStats{Kind: kind, Text: signalText[kind], Horizons: map[string]Horizon{}}
		item := kinds[kind]
		if item != nil {
			row.Count = item.count
		}
		row.Sufficient = row.Count >= minSample
		for _, days := range horizons {
			var score Horizon
			if item != nil {
				score = item.horizons[days]
			}
			row.Horizons[strconv.Itoa(days)] = score
		}
		out.Kinds = append(out.Kinds, row)
	}
	return out, nil
}

// TodaySignal is one stock's buy signals of the day.
type TodaySignal struct {
	Ticker      string   `json:"ticker"`
	Kinds       []string `json:"kinds"`
	KindTexts   []string `json:"kind_texts"`
	Close       string   `json:"close"`
	Stop        *string  `json:"stop"`
	Outcome     *string  `json:"outcome"`
	OutcomeText *string  `json:"outcome_text"`
	Reason      *string  `json:"reason"`
	PlanID      *int64   `json:"plan_id"`
}

type signalRow struct {
	Ticker        string
	Kind          string
	Close         basis.Dec
	Stop          *basis.Dec
	Outcome       *string
	OutcomeReason *string
	PlanID        *int64
}

// SignalsToday is facts.watchlist.signals_today.
func SignalsToday(tx *gorm.DB, session basis.Date) ([]TodaySignal, error) {
	var rows []signalRow
	err := tx.Raw("SELECT ticker, kind, close, stop, outcome, outcome_reason, plan_id FROM v3_signals "+
		"WHERE session = ? ORDER BY ticker, kind", session).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	byTicker := map[string][]signalRow{}
	var tickers []string
	for _, row := range rows {
		if buyRank(row.Kind) < 0 {
			continue
		}
		if byTicker[row.Ticker] == nil {
			tickers = append(tickers, row.Ticker)
		}
		byTicker[row.Ticker] = append(byTicker[row.Ticker], row)
	}
	sort.Strings(tickers)
	out := []TodaySignal{}
	for _, ticker := range tickers {
		found := byTicker[ticker]
		sort.SliceStable(found, func(i, j int) bool { return buyRank(found[i].Kind) < buyRank(found[j].Kind) })
		first := found[0]
		row := TodaySignal{
			Ticker: ticker, Close: basis.PriceText(first.Close.Decimal()), Outcome: first.Outcome,
			Reason: first.OutcomeReason, PlanID: first.PlanID,
		}
		for _, s := range found {
			row.Kinds = append(row.Kinds, s.Kind)
			row.KindTexts = append(row.KindTexts, signalText[s.Kind])
		}
		if first.Stop != nil {
			stop := basis.PriceText(first.Stop.Decimal())
			row.Stop = &stop
		}
		if first.Outcome != nil && *first.Outcome != "" {
			if text, ok := outcomeText[*first.Outcome]; ok {
				row.OutcomeText = &text
			}
		}
		out = append(out, row)
	}
	return out, nil
}
