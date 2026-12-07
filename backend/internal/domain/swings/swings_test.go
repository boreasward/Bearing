package swings_test

import (
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/domain/swings"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
)

func TestGoldenPoints(t *testing.T) {
	for _, c := range golden.Prefixed(t, golden.Load(t, "swings"), "swings.points.") {
		var in struct {
			Bars []indicators.Bar
			K    int
		}
		c.Decode(t, &in)
		c.Check(t, swings.Find(in.Bars, in.K))
	}
}

func TestGoldenLowSince(t *testing.T) {
	c := golden.Named(t, golden.Load(t, "swings"), "swings.low_since")
	var in struct {
		Bars  []indicators.Bar
		Asked []struct {
			Since *string
			K     int
		}
	}
	c.Decode(t, &in)
	var got []*indicators.Dec
	for _, a := range in.Asked {
		var since *time.Time
		if a.Since != nil {
			day, err := time.Parse(time.DateOnly, *a.Since)
			if err != nil {
				t.Fatal(err)
			}
			since = &day
		}
		got = append(got, indicators.DecPtr(swings.LowSince(in.Bars, since, a.K)))
	}
	c.Check(t, got)
}
