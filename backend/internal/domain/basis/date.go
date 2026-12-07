package basis

import (
	"encoding/json"
	"strconv"
	"time"
)

// Date is a calendar date as the responses carry it: it marshals as "2026-11-04" (date.isoformat()).
type Date struct{ t time.Time }

// DateOf is the calendar day of t, in t's own location.
func DateOf(t time.Time) Date {
	return Date{time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)}
}

// Time is midnight UTC of the date.
func (d Date) Time() time.Time { return d.t }

// String is "YYYY-MM-DD".
func (d Date) String() string { return d.t.Format("2006-01-02") }

// MarshalJSON writes the date as a string.
func (d Date) MarshalJSON() ([]byte, error) { return []byte(strconv.Quote(d.String())), nil }

// UnmarshalJSON reads "YYYY-MM-DD".
func (d *Date) UnmarshalJSON(data []byte) error {
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return err
	}
	t, err := time.Parse("2006-01-02", text)
	if err != nil {
		return err
	}
	d.t = t
	return nil
}
