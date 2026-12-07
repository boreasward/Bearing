package pyapi

import (
	"fmt"
	"time"
)

// Isoformat is datetime.isoformat() of a timezone-aware value: YYYY-MM-DDTHH:MM:SS, then .ffffff only when the
// microseconds are not zero, then the UTC offset as +HH:MM. The location of t decides the offset; the services
// convert to UTC first.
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
	return out + fmt.Sprintf("%c%02d:%02d", sign, offset/3600, offset%3600/60)
}

// Date is date.isoformat(): YYYY-MM-DD.
func Date(t time.Time) string { return t.Format("2006-01-02") }
