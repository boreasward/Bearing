// Package plan is the arithmetic of a trade plan: rule levels, validity, earnings flags and sizing
// (execution/plan_levels.py), and the plan line — pending review, staged-exit holding checks, next-session actions, close
// outcomes, split adjustment and deviations (execution/plan_line.py). Pure functions; dates are time.Time values whose
// calendar day is what counts, amounts are Decimal.
package plan

import "time"

// The NYSE trading calendar (data/calendar.py).
//
// 合并时待去重→internal/domain/calendar（分析侧那一份由第 3 期的运行写）。

// specialClosures are the modern NYSE full-day exceptional closures.
var specialClosures = map[string]bool{
	"2001-09-11": true, "2001-09-12": true, "2001-09-13": true, "2001-09-14": true,
	"2004-06-11": true, "2007-01-02": true,
	"2012-10-29": true, "2012-10-30": true,
	"2018-12-05": true, "2025-01-09": true,
}

func date(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// Day is the calendar day of t (its own location) as a date value.
func Day(t time.Time) time.Time { return date(t.Year(), t.Month(), t.Day()) }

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
	month, day0 := (h+l-7*m+114)/31, (h+l-7*m+114)%31
	return date(year, time.Month(month), day0+1).AddDate(0, 0, -2)
}

// nthWeekday is the n-th weekday of the month.
func nthWeekday(year int, month time.Month, weekday time.Weekday, n int) time.Time {
	d := date(year, month, 1)
	offset := (int(weekday) - int(d.Weekday()) + 7) % 7
	return d.AddDate(0, 0, offset+7*(n-1))
}

// lastWeekday is the last weekday of the month.
func lastWeekday(year int, month time.Month, weekday time.Weekday) time.Time {
	d := date(year, month+1, 1).AddDate(0, 0, -1)
	for d.Weekday() != weekday {
		d = d.AddDate(0, 0, -1)
	}
	return d
}

// observed moves a fixed holiday off the weekend: Saturday to Friday, Sunday to Monday.
func observed(d time.Time) time.Time {
	switch d.Weekday() {
	case time.Saturday:
		return d.AddDate(0, 0, -1)
	case time.Sunday:
		return d.AddDate(0, 0, 1)
	}
	return d
}

// IsHoliday reports whether the NYSE is closed on d for a holiday or an exceptional closure (weekends are not holidays;
// d is judged against the holidays of its own year, as Python's nyse_holidays(d.year) does).
func IsHoliday(d time.Time) bool {
	d = Day(d)
	if specialClosures[d.Format("2006-01-02")] {
		return true
	}
	year := d.Year()
	var days []time.Time
	// NYSE does not observe a Saturday New Year on the preceding Friday.
	if newYear := date(year, 1, 1); newYear.Weekday() != time.Saturday {
		days = append(days, observed(newYear))
	}
	if year >= 2022 {
		days = append(days, observed(date(year, 6, 19)))
	}
	days = append(days, observed(date(year, 7, 4)), observed(date(year, 12, 25)))
	if year >= 1998 {
		days = append(days, nthWeekday(year, 1, time.Monday, 3))
	}
	days = append(days,
		nthWeekday(year, 2, time.Monday, 3),
		lastWeekday(year, 5, time.Monday),
		nthWeekday(year, 9, time.Monday, 1),
		nthWeekday(year, 11, time.Thursday, 4),
		goodFriday(year),
	)
	for _, holiday := range days {
		if holiday.Equal(d) {
			return true
		}
	}
	return false
}

// IsTradingDay reports whether the NYSE has a session on d.
func IsTradingDay(d time.Time) bool {
	d = Day(d)
	if wd := d.Weekday(); wd == time.Saturday || wd == time.Sunday {
		return false
	}
	return !IsHoliday(d)
}

// AddTradingDays moves n sessions from d (backwards when n is negative); 0 returns d.
func AddTradingDays(d time.Time, n int) time.Time {
	cur := Day(d)
	step := 1
	if n < 0 {
		step, n = -1, -n
	}
	for n > 0 {
		cur = cur.AddDate(0, 0, step)
		if IsTradingDay(cur) {
			n--
		}
	}
	return cur
}

// TradingDaysBetween lists the sessions from start to end, both included.
func TradingDaysBetween(start, end time.Time) []time.Time {
	var out []time.Time
	for cur, last := Day(start), Day(end); !cur.After(last); cur = cur.AddDate(0, 0, 1) {
		if IsTradingDay(cur) {
			out = append(out, cur)
		}
	}
	return out
}

var newYork = func() *time.Location {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		panic(err)
	}
	return loc
}()

// LastCompletedTradingDay is the conservative cutoff: the NYSE session strictly before today's New York date.
func LastCompletedTradingDay(now time.Time) time.Time {
	return AddTradingDays(Day(now.In(newYork)), -1)
}
