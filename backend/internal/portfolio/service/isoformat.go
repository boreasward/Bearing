package service

// date.fromisoformat and datetime.fromisoformat of Python 3.11, which the write endpoints' date arguments go through.
// An offset with a fraction of a second is the one accepted form not reproduced (Go zones are whole seconds).

import (
	"strings"
	"time"
	"unicode/utf8"
)

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// at is the byte at i, or 0 past the end (the C string's terminator).
func at(s string, i int) byte {
	if i < len(s) {
		return s[i]
	}
	return 0
}

// digits reads exactly n ASCII digits at pos.
func digits(s string, pos, n int) (int, bool) {
	value := 0
	for i := pos; i < pos+n; i++ {
		if !isDigit(at(s, i)) {
			return 0, false
		}
		value = value*10 + int(s[i]-'0')
	}
	return value, true
}

func validDate(year, month, day int) (time.Time, bool) {
	if year < 1 || month < 1 || month > 12 || day < 1 {
		return time.Time{}, false
	}
	d := time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
	return d, d.Day() == day
}

// isoWeek is the date of an ISO year, week and weekday (1 is Monday).
func isoWeek(year, week, day int) (time.Time, bool) {
	if year < 1 || week < 1 || week > 53 || day < 1 || day > 7 {
		return time.Time{}, false
	}
	fourth := time.Date(year, 1, 4, 0, 0, 0, 0, time.UTC) // always in week 1
	monday := fourth.AddDate(0, 0, -((int(fourth.Weekday()) + 6) % 7))
	if week == 53 {
		if isoYear, number := monday.AddDate(0, 0, 52*7).ISOWeek(); isoYear != year || number != 53 {
			return time.Time{}, false
		}
	}
	out := monday.AddDate(0, 0, (week-1)*7+day-1)
	return out, out.Year() >= 1 && out.Year() <= 9999
}

// parseDatePart is parse_isoformat_date over the first length bytes of s. As in C, what follows the day is not looked at.
func parseDatePart(s string, length int) (time.Time, bool) {
	year, ok := digits(s, 0, 4)
	if !ok {
		return time.Time{}, false
	}
	pos := 4
	separated := at(s, pos) == '-'
	if separated {
		pos++
	}
	if at(s, pos) == 'W' {
		pos++
		week, ok := digits(s, pos, 2)
		if !ok {
			return time.Time{}, false
		}
		pos += 2
		day := 1
		if pos < length {
			if separated {
				if at(s, pos) != '-' {
					return time.Time{}, false
				}
				pos++
			}
			if day, ok = digits(s, pos, 1); !ok {
				return time.Time{}, false
			}
		}
		return isoWeek(year, week, day)
	}
	month, ok := digits(s, pos, 2)
	if !ok {
		return time.Time{}, false
	}
	pos += 2
	if separated {
		if at(s, pos) != '-' {
			return time.Time{}, false
		}
		pos++
	}
	day, ok := digits(s, pos, 2)
	if !ok {
		return time.Time{}, false
	}
	return validDate(year, month, day)
}

// ParseDate is date.fromisoformat.
func ParseDate(s string) (time.Time, bool) {
	if len(s) != 7 && len(s) != 8 && len(s) != 10 {
		return time.Time{}, false
	}
	return parseDatePart(s, len(s))
}

// separatorAt is _find_isoformat_datetime_separator: where the date part ends.
func separatorAt(s string) int {
	n := len(s)
	if n == 7 {
		return 7
	}
	switch {
	case s[4] == '-' && s[5] == 'W':
		if n > 8 && s[8] == '-' {
			if n == 9 {
				return -1
			}
			if n > 10 && isDigit(s[10]) {
				return 8
			}
			return 10
		}
		if n < 8 {
			return -1
		}
		return 8
	case s[4] == '-':
		return 10
	case s[4] == 'W':
		i := 7
		for i < n && isDigit(s[i]) {
			i++
		}
		switch {
		case i < 9:
			return i
		case i%2 == 0:
			return 7
		}
		return 8
	}
	return 8
}

// parseClock is parse_hh_mm_ss_ff over s[pos:end]. trailing reports unread text, which is allowed only before a zone.
func parseClock(s string, pos, end int) (parts [4]int, trailing, ok bool) {
	separated := true
	for part := 0; part < 3; part++ {
		if parts[part], ok = digits(s, pos, 2); !ok {
			return parts, false, false
		}
		pos += 2
		next := at(s, pos)
		pos++
		if part == 0 {
			separated = next == ':'
		}
		switch {
		case pos >= end:
			return parts, next != 0, true
		case separated && next == ':':
			continue
		case next == '.' || next == ',':
		case !separated:
			pos--
			continue
		default:
			return parts, false, false
		}
		break
	}
	count := min(end-pos, 6)
	if count <= 0 {
		return parts, false, false
	}
	if parts[3], ok = digits(s, pos, count); !ok {
		return parts, false, false
	}
	pos += count
	for i := count; i < 6; i++ {
		parts[3] *= 10
	}
	for isDigit(at(s, pos)) {
		pos++
	}
	return parts, at(s, pos) != 0, true
}

// ParseDatetime is datetime.fromisoformat. aware reports whether the text names a zone; without one the time is in UTC.
func ParseDatetime(s string) (t time.Time, aware, ok bool) {
	no := func() (time.Time, bool, bool) { return time.Time{}, false, false }
	if len(s) < 7 {
		return no()
	}
	end := separatorAt(s)
	if end < 0 {
		return no()
	}
	day, ok := parseDatePart(s, end)
	if !ok {
		return no()
	}
	var clock [4]int
	zone := time.UTC
	if end < len(s) {
		_, width := utf8.DecodeRuneInString(s[end:]) // any one character separates date and time
		rest := s[end+width:]
		zoneAt := strings.IndexAny(rest, "Z+-")
		timeEnd := zoneAt
		if zoneAt < 0 {
			timeEnd = len(rest)
		}
		parts, trailing, ok := parseClock(rest, 0, timeEnd)
		if !ok || (zoneAt < 0 && trailing) {
			return no()
		}
		clock = parts
		if zoneAt >= 0 {
			aware = true
			if rest[zoneAt] == 'Z' {
				if zoneAt+1 != len(rest) {
					return no()
				}
			} else {
				offsetParts, trailing, ok := parseClock(rest, zoneAt+1, len(rest))
				offset := offsetParts[0]*3600 + offsetParts[1]*60 + offsetParts[2]
				if !ok || trailing || offsetParts[3] != 0 || offset >= 24*3600 {
					return no()
				}
				if rest[zoneAt] == '-' {
					offset = -offset
				}
				if offset != 0 {
					zone = time.FixedZone("", offset)
				}
			}
		}
	}
	if clock[0] > 23 || clock[1] > 59 || clock[2] > 59 {
		return no()
	}
	return time.Date(day.Year(), day.Month(), day.Day(), clock[0], clock[1], clock[2], clock[3]*1000, zone), aware, true
}
