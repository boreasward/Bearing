package plan_test

import (
	"sort"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/plan"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
)

func TestGoldenHolidays(t *testing.T) {
	for _, c := range contracttest.Cases(t, "plan", "nyse_holidays") {
		var args struct{ Year int }
		c.Decode(t, &args)
		got := []string{}
		for d := time.Date(args.Year, 1, 1, 0, 0, 0, 0, time.UTC); d.Year() == args.Year; d = d.AddDate(0, 0, 1) {
			if plan.IsHoliday(d) {
				got = append(got, iso(d))
			}
		}
		sort.Strings(got)
		c.Check(t, got)
	}
}

func TestGoldenAddTradingDays(t *testing.T) {
	for _, c := range contracttest.Cases(t, "plan", "add_trading_days") {
		var args struct {
			Day string
			N   int
		}
		c.Decode(t, &args)
		c.Check(t, iso(plan.AddTradingDays(day(t, args.Day), args.N)))
	}
}

func TestGoldenHeldSessions(t *testing.T) {
	for _, c := range contracttest.Cases(t, "plan", "held_sessions") {
		var args struct {
			StartSession string `json:"start_session"`
			Session      string
		}
		c.Decode(t, &args)
		c.Check(t, plan.HeldSessions(day(t, args.StartSession), day(t, args.Session)))
	}
}

func TestGoldenLastCompletedTradingDay(t *testing.T) {
	for _, c := range contracttest.Cases(t, "plan", "last_completed_trading_day") {
		var args struct{ Now string }
		c.Decode(t, &args)
		now, err := time.Parse(time.RFC3339, args.Now)
		if err != nil {
			t.Fatal(err)
		}
		c.Check(t, iso(plan.LastCompletedTradingDay(now)))
	}
}

func TestTradingDaysBetween(t *testing.T) {
	// the Thanksgiving week of 2026: Thursday is closed
	got := plan.TradingDaysBetween(day(t, "2026-11-23"), day(t, "2026-11-29"))
	if len(got) != 4 || iso(got[3]) != "2026-11-27" {
		t.Fatalf("got %v", got)
	}
	if len(plan.TradingDaysBetween(day(t, "2026-11-24"), day(t, "2026-11-23"))) != 0 {
		t.Fatal("end before start is empty")
	}
	if !plan.IsTradingDay(day(t, "2026-11-27")) || plan.IsTradingDay(day(t, "2026-11-28")) {
		t.Fatal("IsTradingDay")
	}
}
