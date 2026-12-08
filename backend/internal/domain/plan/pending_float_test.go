package plan_test

import (
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/plan"
)

// The daily review hands pending_check the stored float of the close, and Python compares a float with a Decimal
// exactly: a stored 31.2 is below a stop of 31.20, 0.1 is not below 0.1, 0.5 is not below 0.5.
func TestPendingCheckComparesTheStoredFloatExactly(t *testing.T) {
	cases := []struct {
		close float64
		stop  string
		hit   bool
	}{{31.2, "31.20", true}, {30.95, "30.950000", true}, {0.1, "0.1", false}, {0.5, "0.5", false}}
	for _, c := range cases {
		stop, f := basis.MustParse(c.stop), c.close
		p := plan.Plan{Stop: &stop, ValidFrom: time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC),
			ValidUntil: time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC)}
		bar := &plan.Bar{Close: basis.MustParse(basis.PyFloatRepr(c.close)), FloatClose: &f}
		got := plan.PendingCheck(p, bar, nil, p.ValidFrom) != nil
		if got != c.hit {
			t.Errorf("close %v stop %s: hit %v, want %v", c.close, c.stop, got, c.hit)
		}
	}
}
