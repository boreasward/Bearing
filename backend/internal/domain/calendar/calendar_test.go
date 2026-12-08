// The cases of tests/test_data_calendar.py.
package calendar

import (
	"slices"
	"testing"
	"time"
)

func day(text string) time.Time {
	d, err := time.Parse(time.DateOnly, text)
	if err != nil {
		panic(err)
	}
	return d
}

func texts(days []time.Time) []string {
	var out []string
	for _, d := range days {
		out = append(out, d.Format(time.DateOnly))
	}
	return out
}

func TestIsTradingDay(t *testing.T) {
	open := []string{"2024-03-04", "2021-12-31", "2019-12-31", "2020-06-19", "2021-06-18", "2022-12-30", "2024-11-29"}
	closed := []string{
		"2024-03-02", "2024-03-03", "2024-01-01", "2024-07-04", "2024-12-25", "2024-01-15", "2024-11-28",
		"2024-09-02", "2024-03-29", "2021-07-05", "2021-12-24", "2022-06-20", "2023-06-19", "2019-04-19",
		"2031-04-11", "2023-01-02", "2001-09-11", "2001-09-14", "2004-06-11", "2007-01-02", "2012-10-29",
		"2012-10-30", "2018-12-05", "2025-01-09",
	}
	for _, d := range open {
		if !IsTradingDay(day(d)) {
			t.Errorf("%s is a session", d)
		}
	}
	for _, d := range closed {
		if IsTradingDay(day(d)) {
			t.Errorf("%s is closed", d)
		}
	}
}

func TestAddTradingDays(t *testing.T) {
	for _, c := range []struct {
		from string
		n    int
		want string
	}{
		{"2024-03-01", 1, "2024-03-04"}, {"2024-01-12", 1, "2024-01-16"}, {"2024-11-25", 5, "2024-12-03"},
		{"2019-04-18", 1, "2019-04-22"}, {"2025-01-08", 1, "2025-01-10"}, {"2024-11-27", 1, "2024-11-29"},
		{"2024-03-02", 0, "2024-03-02"}, {"2024-03-04", -1, "2024-03-01"},
	} {
		if got := AddTradingDays(day(c.from), c.n).Format(time.DateOnly); got != c.want {
			t.Errorf("%s %+d = %s, want %s", c.from, c.n, got, c.want)
		}
	}
}

func TestTradingDaysBetween(t *testing.T) {
	got := texts(TradingDaysBetween(day("2024-03-01"), day("2024-03-06")))
	if want := []string{"2024-03-01", "2024-03-04", "2024-03-05", "2024-03-06"}; !slices.Equal(got, want) {
		t.Errorf("got %v", got)
	}
	if got := TradingDaysBetween(day("2024-03-06"), day("2024-03-01")); len(got) != 0 {
		t.Errorf("reversed range = %v", got)
	}
}

func at(zone string, year int, month time.Month, d, hour int) time.Time {
	location, err := time.LoadLocation(zone)
	if err != nil {
		panic(err)
	}
	return time.Date(year, month, d, hour, 0, 0, 0, location)
}

func TestLastCompletedTradingDayExcludesTheWholeNewYorkToday(t *testing.T) {
	const ny = "America/New_York"
	for _, c := range []struct {
		now  time.Time
		want string
	}{
		{at(ny, 2024, 3, 11, 10), "2024-03-08"}, {at(ny, 2024, 3, 11, 18), "2024-03-08"},
		{at("UTC", 2024, 3, 12, 1), "2024-03-08"}, {at(ny, 2024, 3, 12, 8), "2024-03-11"},
		{at(ny, 2025, 1, 10, 10), "2025-01-08"}, {at(ny, 2024, 11, 30, 10), "2024-11-29"},
		{at(ny, 2024, 12, 2, 10), "2024-11-29"},
	} {
		if got := LastCompletedTradingDay(c.now).Format(time.DateOnly); got != c.want {
			t.Errorf("%v = %s, want %s", c.now, got, c.want)
		}
	}
}

// bars.latest_closed_session: a session's daily bar has settled at 17:00 New York.
func TestLatestClosedSession(t *testing.T) {
	const ny = "America/New_York"
	for _, c := range []struct {
		now  time.Time
		want string
	}{
		{at(ny, 2024, 3, 11, 16), "2024-03-08"}, {at(ny, 2024, 3, 11, 17), "2024-03-11"},
		{at("UTC", 2024, 3, 11, 21), "2024-03-11"}, {at("UTC", 2024, 3, 11, 20), "2024-03-08"},
		{at(ny, 2024, 3, 9, 23), "2024-03-08"},
	} {
		got := LatestClosedSession(c.now)
		if got.Format(time.DateOnly) != c.want || got.Location() != time.UTC || got.Hour() != 0 {
			t.Errorf("%v = %v, want %s at 00:00 UTC", c.now, got, c.want)
		}
	}
}
