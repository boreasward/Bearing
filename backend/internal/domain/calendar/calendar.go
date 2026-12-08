// Package calendar is the NYSE calendar of investment_assistant/data/calendar.py. A day is a time.Time at 00:00 UTC;
// nothing here reads the clock.
package calendar

import (
	"time"
	_ "time/tzdata" // the New York day must not depend on the machine's zone files
)

var newYork = func() *time.Location {
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		panic(err)
	}
	return zone
}()

// specialClosures are the modern full-day exceptional closures.
var specialClosures = map[time.Time]bool{
	Date(2001, 9, 11): true, Date(2001, 9, 12): true, Date(2001, 9, 13): true, Date(2001, 9, 14): true,
	Date(2004, 6, 11): true, Date(2007, 1, 2): true, Date(2012, 10, 29): true, Date(2012, 10, 30): true,
	Date(2018, 12, 5): true, Date(2025, 1, 9): true,
}

// Date is the day written as 00:00 UTC.
func Date(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// Day drops the time of t, keeping its calendar date.
func Day(t time.Time) time.Time { return Date(t.Date()) }

// NewYork is the exchange's zone.
func NewYork() *time.Location { return newYork }

// goodFriday is two days before Easter Sunday (Gregorian computus).
func goodFriday(year int) time.Time {
	a := year % 19
	b, c := year/100, year%100
	d, e := b/4, b%4
	f := (b + 8) / 25
	g := (b - f + 1) / 3
	h := (19*a + b - d - g + 15) % 30
	i, k := c/4, c%4
	l := (32 + 2*e + 2*i - h - k) % 7
	m := (a + 11*h + 22*l) / 451
	n := h + l - 7*m + 114
	return Date(year, time.Month(n/31), n%31+1).AddDate(0, 0, -2)
}

// nthWeekday is the n-th such weekday of the month.
func nthWeekday(year int, month time.Month, weekday time.Weekday, n int) time.Time {
	first := Date(year, month, 1)
	offset := (int(weekday) - int(first.Weekday()) + 7) % 7
	return first.AddDate(0, 0, offset+7*(n-1))
}

func lastWeekday(year int, month time.Month, weekday time.Weekday) time.Time {
	d := Date(year, month+1, 1).AddDate(0, 0, -1)
	for d.Weekday() != weekday {
		d = d.AddDate(0, 0, -1)
	}
	return d
}

// observed moves a Saturday holiday to Friday and a Sunday one to Monday.
func observed(d time.Time) time.Time {
	switch d.Weekday() {
	case time.Saturday:
		return d.AddDate(0, 0, -1)
	case time.Sunday:
		return d.AddDate(0, 0, 1)
	}
	return d
}

// IsHoliday reports whether the NYSE is closed on d for a holiday or an exceptional closure (weekends are not
// holidays; d is judged against the holidays of its own year, as Python's nyse_holidays(d.year) does).
func IsHoliday(d time.Time) bool {
	d = Day(d)
	year := d.Year()
	// The NYSE does not observe a Saturday New Year on the preceding Friday.
	if newYear := Date(year, 1, 1); newYear.Weekday() != time.Saturday && d.Equal(observed(newYear)) {
		return true
	}
	if year >= 2022 && d.Equal(observed(Date(year, 6, 19))) {
		return true
	}
	if year >= 1998 && d.Equal(nthWeekday(year, 1, time.Monday, 3)) {
		return true
	}
	for _, holiday := range []time.Time{
		observed(Date(year, 7, 4)), observed(Date(year, 12, 25)),
		nthWeekday(year, 2, time.Monday, 3), lastWeekday(year, 5, time.Monday), nthWeekday(year, 9, time.Monday, 1),
		nthWeekday(year, 11, time.Thursday, 4), goodFriday(year),
	} {
		if d.Equal(holiday) {
			return true
		}
	}
	return specialClosures[d]
}

// IsTradingDay reports whether the NYSE holds a session on d.
func IsTradingDay(d time.Time) bool {
	d = Day(d)
	if weekday := d.Weekday(); weekday == time.Saturday || weekday == time.Sunday {
		return false
	}
	return !IsHoliday(d)
}

// AddTradingDays moves n sessions from d; n = 0 returns d itself.
func AddTradingDays(d time.Time, n int) time.Time {
	d = Day(d)
	step := 1
	if n < 0 {
		step, n = -1, -n
	}
	for n > 0 {
		d = d.AddDate(0, 0, step)
		if IsTradingDay(d) {
			n--
		}
	}
	return d
}

// TradingDaysBetween lists the sessions of [start, end].
func TradingDaysBetween(start, end time.Time) []time.Time {
	var out []time.Time
	for d := Day(start); !d.After(Day(end)); d = d.AddDate(0, 0, 1) {
		if IsTradingDay(d) {
			out = append(out, d)
		}
	}
	return out
}

// LastCompletedTradingDay is the session strictly before now's New York date.
func LastCompletedTradingDay(now time.Time) time.Time {
	return AddTradingDays(Day(now.In(newYork)), -1)
}

// LatestClosedSession is the most recent session whose daily bar has settled at now: today from 17:00 New York on
// (an hour after the close, which also covers 13:00 early closes), else the session before.
func LatestClosedSession(now time.Time) time.Time {
	local := now.In(newYork)
	today := Day(local)
	if IsTradingDay(today) && local.Hour() >= 17 {
		return today
	}
	return AddTradingDays(today, -1)
}
