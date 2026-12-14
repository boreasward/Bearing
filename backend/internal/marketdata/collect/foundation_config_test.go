package collect

import (
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/security"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
)

func TestFoundationIntervals(t *testing.T) {
	cfg, err := LoadFoundationConfig("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	cal := cfg.Calendars["HK"]
	day := foundationDay("2024-12-24")
	if len(cal.Sources) == 0 {
		t.Fatal("missing calendar evidence")
	}
	before := day.Add(4*time.Hour + 9*time.Minute)
	end, _ := security.LastClosed(cal, day, before)
	if !end.Equal(foundationDay("2024-12-23")) {
		t.Fatal(end)
	}
	end, _ = security.LastClosed(cal, day, before.Add(time.Minute))
	if !end.Equal(day) {
		t.Fatal(end)
	}
	single := security.Span{Start: day, End: day}
	var p model.Profile
	spans := foundationWindows(&p, single, day, false)
	if len(spans) != 1 || !spans[0].Start.Equal(day.AddDate(0, 0, -420)) {
		t.Fatal(spans)
	}
	listed := foundationDay("2024-12-20")
	p = model.Profile{ListedDate: &listed}
	spans = foundationWindows(&p, single, day, false)
	if len(spans) != 1 || !spans[0].Start.Equal(listed) {
		t.Fatal(spans)
	}
	longer := security.Span{Start: day.AddDate(0, 0, -500), End: day}
	spans = foundationWindows(&model.Profile{}, longer, day, true)
	if len(spans) != 1 || !spans[0].Start.Equal(longer.Start) {
		t.Fatal(spans)
	}
	p.InitialStart, p.InitialEnd, p.InitialStatus = &listed, &day, "complete"
	if spans := foundationWindows(&p, single, day, false); len(spans) != 0 {
		t.Fatal(spans)
	}
}
