package calendar_test

import (
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/calendar"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
)

func day(t *testing.T, text string) time.Time {
	t.Helper()
	d, err := time.Parse(time.DateOnly, text)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func dates(days []time.Time) []string {
	out := []string{}
	for _, d := range days {
		out = append(out, d.Format(time.DateOnly))
	}
	return out
}

func TestGolden(t *testing.T) {
	cases := golden.Load(t, "calendar")
	for _, name := range []string{"calendar.closed_weekdays.1995_2012", "calendar.closed_weekdays.2013_2040"} {
		c := golden.Named(t, cases, name)
		var in struct{ Start, End string }
		c.Decode(t, &in)
		var closed []time.Time
		for d := day(t, in.Start); !d.After(day(t, in.End)); d = d.AddDate(0, 0, 1) {
			if w := d.Weekday(); w != time.Saturday && w != time.Sunday && !calendar.IsTradingDay(d) {
				closed = append(closed, d)
			}
		}
		c.Check(t, dates(closed))
	}

	steps := golden.Named(t, cases, "calendar.add_trading_days")
	var moves []struct {
		Day string
		N   int
	}
	steps.Decode(t, &moves)
	var moved []time.Time
	for _, m := range moves {
		moved = append(moved, calendar.AddTradingDays(day(t, m.Day), m.N))
	}
	steps.Check(t, dates(moved))

	spans := golden.Named(t, cases, "calendar.trading_days_between")
	var ranges []struct{ Start, End string }
	spans.Decode(t, &ranges)
	between := [][]string{}
	for _, r := range ranges {
		between = append(between, dates(calendar.TradingDaysBetween(day(t, r.Start), day(t, r.End))))
	}
	spans.Check(t, between)

	for name, fn := range map[string]func(time.Time) time.Time{
		"calendar.latest_closed_session":      calendar.LatestClosedSession,
		"calendar.last_completed_trading_day": calendar.LastCompletedTradingDay,
	} {
		c := golden.Named(t, cases, name)
		var moments []time.Time
		c.Decode(t, &moments)
		var got []time.Time
		for _, m := range moments {
			got = append(got, fn(m))
		}
		c.Check(t, dates(got))
	}
}
