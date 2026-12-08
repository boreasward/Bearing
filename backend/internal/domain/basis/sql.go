package basis

import (
	"database/sql/driver"
	"fmt"
	"strconv"
	"sync/atomic"
	"time"
)

// The value types read and written as they are: a NUMERIC column keeps its scale ("98.000000"), a DATE is a calendar day
// and a TIMESTAMPTZ is written out the way the Python service writes it. All three are for non-NULL columns; nullable
// columns use pointers.

// Scan reads a NUMERIC value (the driver gives its text).
func (d *Dec) Scan(value any) error {
	var text string
	switch v := value.(type) {
	case string:
		text = v
	case []byte:
		text = string(v)
	case int64:
		text = strconv.FormatInt(v, 10)
	default:
		return fmt.Errorf("cannot read %T as a decimal", value)
	}
	parsed, err := Parse(text)
	if err != nil {
		return err
	}
	*d = Dec{v: parsed}
	return nil
}

// Value writes the number as its text.
func (d Dec) Value() (driver.Value, error) { return d.String(), nil }

// Scan reads a DATE value.
func (d *Date) Scan(value any) error {
	t, ok := value.(time.Time)
	if !ok {
		return fmt.Errorf("cannot read %T as a date", value)
	}
	*d = DateOf(t)
	return nil
}

// Value writes the date as "YYYY-MM-DD".
func (d Date) Value() (driver.Value, error) { return d.String(), nil }

// zone is where instants are written; nil is UTC.
var zone atomic.Pointer[time.Location]

// UseZone sets the zone instants are written in: the TimeZone of the database session, because psycopg hands the Python
// service every timestamp in that zone. db.Open calls it.
func UseZone(location *time.Location) { zone.Store(location) }

// Zone is the zone instants are written in.
func Zone() *time.Location {
	if location := zone.Load(); location != nil {
		return location
	}
	return time.UTC
}

// Instant is a point in time as the responses carry it: datetime.isoformat() with the offset of Zone.
type Instant struct{ t time.Time }

// InstantOf is t.
func InstantOf(t time.Time) Instant { return Instant{t.UTC()} }

// Time is the instant in UTC.
func (i Instant) Time() time.Time { return i.t }

// String is the isoformat text.
func (i Instant) String() string { return Isoformat(i.t.In(Zone())) }

// MarshalJSON writes the text as a string.
func (i Instant) MarshalJSON() ([]byte, error) { return []byte(strconv.Quote(i.String())), nil }

// Scan reads a TIMESTAMPTZ value.
func (i *Instant) Scan(value any) error {
	t, ok := value.(time.Time)
	if !ok {
		return fmt.Errorf("cannot read %T as a timestamp", value)
	}
	*i = InstantOf(t)
	return nil
}

// Value writes the time itself.
func (i Instant) Value() (driver.Value, error) { return i.t, nil }

// Isoformat is datetime.isoformat() of a timezone-aware value: YYYY-MM-DDTHH:MM:SS, then .ffffff only when the
// microseconds are not zero, then the UTC offset as +HH:MM. The location of t decides the offset.
func Isoformat(t time.Time) string {
	out := t.Format("2006-01-02T15:04:05")
	if micro := t.Nanosecond() / 1000; micro != 0 {
		out += fmt.Sprintf(".%06d", micro)
	}
	_, offset := t.Zone()
	sign := '+'
	if offset < 0 {
		sign, offset = '-', -offset
	}
	out += fmt.Sprintf("%c%02d:%02d", sign, offset/3600, offset%3600/60)
	if seconds := offset % 60; seconds != 0 {
		out += fmt.Sprintf(":%02d", seconds)
	}
	return out
}
