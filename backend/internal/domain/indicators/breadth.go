package indicators

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/shopspring/decimal"
)

const (
	ma50Samples      = 50
	ma200Samples     = 200
	newExtremeWindow = 252
	rsShort          = 20
	rsLong           = 60
	macroChangeObs   = 20
)

// BreadthView is breadth over the pool tickers that have a bar on the session itself.
type BreadthView struct {
	Tickers     int      `json:"tickers"`
	Eligible50  int      `json:"eligible_50"`
	Above50     int      `json:"above_50"`
	Eligible200 int      `json:"eligible_200"`
	Above200    int      `json:"above_200"`
	Eligible52w int      `json:"eligible_52w"`
	NewHighs    int      `json:"new_highs"`
	NewLows     int      `json:"new_lows"`
	Pct50       *float64 `json:"pct_50"`
	Pct200      *float64 `json:"pct_200"`
}

func adjusted(bars []Bar) []float64 {
	out := make([]float64, len(bars))
	for i, b := range bars {
		out[i] = Float(b.AdjClose)
	}
	return out
}

// sum adds left to right, as sum() did before Python 3.12.
func sum(values []float64) float64 {
	total := 0.0
	for _, v := range values {
		total += v
	}
	return total
}

// Breadth counts the pool; a ticker with short history only drops out of the metric it is not eligible for.
func Breadth(byTicker map[string][]Bar, session time.Time) BreadthView {
	var v BreadthView
	for _, bars := range byTicker {
		history := UpTo(bars, session)
		if len(history) == 0 || !history[len(history)-1].Date.Equal(session) {
			continue
		}
		v.Tickers++
		closes := adjusted(history)
		last := closes[len(closes)-1]
		if len(closes) >= ma50Samples {
			v.Eligible50++
			if last > sum(Tail(closes, ma50Samples))/ma50Samples {
				v.Above50++
			}
		}
		if len(closes) >= ma200Samples {
			v.Eligible200++
			if last > sum(Tail(closes, ma200Samples))/ma200Samples {
				v.Above200++
			}
		}
		if len(closes) >= newExtremeWindow {
			v.Eligible52w++
			previous := closes[len(closes)-newExtremeWindow : len(closes)-1]
			if last >= slices.Max(previous) {
				v.NewHighs++
			}
			if last <= slices.Min(previous) {
				v.NewLows++
			}
		}
	}
	if v.Eligible50 > 0 {
		v.Pct50 = number(float64(v.Above50) / float64(v.Eligible50))
	}
	if v.Eligible200 > 0 {
		v.Pct200 = number(float64(v.Above200) / float64(v.Eligible200))
	}
	return v
}

// SectorView is an ETF's relative strength against SPY.
type SectorView struct {
	RS20  float64 `json:"rs20"`
	RS60  float64 `json:"rs60"`
	State string  `json:"state"` // weak / strong / mixed
}

// SectorStrength is nil when either side lacks 61 bars.
func SectorStrength(etf, spy []Bar, session time.Time) *SectorView {
	own, market := adjusted(UpTo(etf, session)), adjusted(UpTo(spy, session))
	if len(own) < rsLong+1 || len(market) < rsLong+1 {
		return nil
	}
	strength := func(w int) float64 {
		return own[len(own)-1]/own[len(own)-1-w] - market[len(market)-1]/market[len(market)-1-w]
	}
	view := &SectorView{RS20: strength(rsShort), RS60: strength(rsLong), State: "mixed"}
	switch {
	case view.RS20 < 0 && view.RS60 < 0:
		view.State = "weak"
	case view.RS20 > 0 && view.RS60 > 0:
		view.State = "strong"
	}
	return view
}

// MacroObservation is one stored value of a macro series.
type MacroObservation struct {
	ObsDate time.Time
	Value   decimal.Decimal
}

// UnmarshalJSON reads {"obs_date": "2026-10-01", "value": "4.10"}.
func (o *MacroObservation) UnmarshalJSON(data []byte) error {
	var raw struct {
		ObsDate string          `json:"obs_date"`
		Value   decimal.Decimal `json:"value"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	date, err := time.Parse(time.DateOnly, raw.ObsDate)
	if err != nil {
		return err
	}
	o.ObsDate, o.Value = date, raw.Value
	return nil
}

// MacroView is macro_view: the latest value and its change over MACRO_CHANGE_OBS observations.
type MacroView struct {
	Value      Dec     `json:"value"`
	ObsDate    string  `json:"obs_date"`
	Change     *Dec    `json:"change"`
	ChangeFrom *string `json:"change_from"`
}

// MacroSummary is nil without observations.
func MacroSummary(rows []MacroObservation) *MacroView {
	if len(rows) == 0 {
		return nil
	}
	ordered := slices.Clone(rows)
	slices.SortStableFunc(ordered, func(a, b MacroObservation) int { return a.ObsDate.Compare(b.ObsDate) })
	last := ordered[len(ordered)-1]
	view := &MacroView{Value: Dec(last.Value), ObsDate: last.ObsDate.Format(time.DateOnly)}
	if len(ordered) > macroChangeObs {
		base := ordered[len(ordered)-1-macroChangeObs]
		change := Dec(Sub(last.Value, base.Value))
		from := base.ObsDate.Format(time.DateOnly)
		view.Change, view.ChangeFrom = &change, &from
	}
	return view
}
