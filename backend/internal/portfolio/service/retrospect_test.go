package service_test

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/portfolio/service"
)

// testdata/retrospect_extra.sql adds ended plans to the seed; retrospect_want.json is what facts.retrospect.retrospect_view
// gives on that database: trades attributed to their plan, levels kept in their basis across a split, the hypothetical
// replay to the third target and the trend break, the weekly snapshots and the rule statistics.
func TestRetrospectMatchesPython(t *testing.T) {
	conn := contracttest.SeededDB(t)
	script, err := os.ReadFile("testdata/retrospect_extra.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(t, conn, string(script))
	data, err := os.ReadFile("testdata/retrospect_want.json")
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]json.RawMessage
	if err := json.Unmarshal(data, &want); err != nil {
		t.Fatal(err)
	}
	day := func(text string) *time.Time {
		d, err := time.Parse("2006-01-02", text)
		if err != nil {
			t.Fatal(err)
		}
		return &d
	}
	var weeks struct {
		Weekly struct {
			WeekEnd string `json:"week_end"`
		} `json:"weekly"`
	}
	weekOf := func(name string) *time.Time {
		if err := json.Unmarshal(want[name], &weeks); err != nil {
			t.Fatal(err)
		}
		return day(weeks.Weekly.WeekEnd)
	}
	for name, run := range map[string]struct {
		limit int
		week  *time.Time
	}{"default": {20, nil}, "limit": {3, nil}, "week": {20, weekOf("week")}, "monday": {20, weekOf("monday")}} {
		view, err := service.ReadRetrospect(conn, env(t), run.limit, run.week)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got, err := json.Marshal(view)
		if err != nil {
			t.Fatal(err)
		}
		if err := contracttest.Equivalent(want[name], got); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// week_end_of: any day of a calendar week is its last trading day; a week beyond the calendar is refused.
func TestWeekEndOf(t *testing.T) {
	for in, want := range map[string]string{
		"2026-11-02": "2026-11-06", "2026-11-08": "2026-11-06", "2026-02-16": "2026-02-20", "2026-04-03": "2026-04-02",
		"2026-11-26": "2026-11-27",
	} {
		d, err := time.Parse("2006-01-02", in)
		if err != nil {
			t.Fatal(err)
		}
		got, err := service.WeekEndOf(d)
		if err != nil || got.Format("2006-01-02") != want {
			t.Errorf("%s: %v %v, want %s", in, got, err, want)
		}
	}
	_, err := service.WeekEndOf(time.Date(9999, 12, 28, 0, 0, 0, 0, time.UTC))
	if err == nil || err.Error() != "invalid_argument: 9999-12-28 所在的日历周无法归一（越出日历或没有交易日）" {
		t.Errorf("err = %v", err)
	}
}
