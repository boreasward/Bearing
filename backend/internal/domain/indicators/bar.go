// Package indicators ports derivation/indicators (price, breadth, screen metrics, fiscal series) and holds what the
// other domain packages share: the daily bar and the Python-compatible Decimal arithmetic.
package indicators

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/shopspring/decimal"
)

// Bar is one daily bar as data.repo.read_bars returns it. The Python reader hands the prices on as floats, so a
// repository fills them with FromFloat.
type Bar struct {
	ID          int64
	Date        time.Time // 00:00 UTC of the New York trading day
	Open        decimal.Decimal
	High        decimal.Decimal
	Low         decimal.Decimal
	Close       decimal.Decimal
	AdjClose    decimal.Decimal
	Volume      int64
	SplitFactor decimal.Decimal
}

// UnmarshalJSON reads a bar of the golden files: {"price_date": "2026-01-02", "close": 100.0, ...}.
func (b *Bar) UnmarshalJSON(data []byte) error {
	var raw struct {
		ID          int64           `json:"id"`
		Date        string          `json:"price_date"`
		Open        decimal.Decimal `json:"open"`
		High        decimal.Decimal `json:"high"`
		Low         decimal.Decimal `json:"low"`
		Close       decimal.Decimal `json:"close"`
		AdjClose    decimal.Decimal `json:"adj_close"`
		Volume      int64           `json:"volume"`
		SplitFactor decimal.Decimal `json:"split_factor"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	date, err := time.Parse(time.DateOnly, raw.Date)
	if err != nil {
		return err
	}
	*b = Bar{ID: raw.ID, Date: date, Open: raw.Open, High: raw.High, Low: raw.Low, Close: raw.Close,
		AdjClose: raw.AdjClose, Volume: raw.Volume, SplitFactor: raw.SplitFactor}
	return nil
}

// UpTo returns the bars dated on or before session, oldest first, leaving the input untouched.
func UpTo(bars []Bar, session time.Time) []Bar {
	var out []Bar
	for _, b := range bars {
		if !b.Date.After(session) {
			out = append(out, b)
		}
	}
	slices.SortStableFunc(out, func(a, b Bar) int { return a.Date.Compare(b.Date) })
	return out
}

// Tail is Python's s[-n:] for n > 0.
func Tail[T any](s []T, n int) []T {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

// Date is a day inside a JSON result, written "2026-01-02".
type Date time.Time

// T returns the day as a time.Time.
func (d Date) T() time.Time { return time.Time(d) }

func (d Date) String() string { return d.T().Format(time.DateOnly) }

func (d Date) MarshalJSON() ([]byte, error) { return json.Marshal(d.String()) }

// UnmarshalJSON reads "2006-01-02".
func (d *Date) UnmarshalJSON(data []byte) error {
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return err
	}
	day, err := time.Parse(time.DateOnly, text)
	if err != nil {
		return err
	}
	*d = Date(day)
	return nil
}
