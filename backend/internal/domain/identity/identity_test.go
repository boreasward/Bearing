package identity_test

import (
	"reflect"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/domain/identity"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
)

func TestStockID(t *testing.T) {
	for in, want := range map[string]string{" nvda ": "US:stock:NVDA", "BRK-B": "US:stock:BRK-B", "BF.B": "US:stock:BF.B"} {
		if got, err := identity.StockID(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "1ABC", "ABCDEFGHIJK", "600519.SH", "0700.HK", "A B"} {
		if _, err := identity.StockID(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// The golden values are value.strip().upper() in Python.
func TestNormalizeTickerMatchesPython(t *testing.T) {
	for _, c := range golden.Cases(t, "identity", "normalize_ticker.") {
		var value string
		c.Decode(t, &value)
		c.Check(t, identity.NormalizeTicker(value))
	}
}

// scope_tickers: the plans first, then the day's buy signals that are not among them.
func TestScopeAndInScope(t *testing.T) {
	scope := identity.Scope([]string{"AAA", "CCC", "AAA"}, []string{"BBB", "CCC", "BBB"})
	// the plan list is taken as it comes, a signal is added once
	if !reflect.DeepEqual(scope, []string{"AAA", "CCC", "AAA", "BBB"}) {
		t.Errorf("scope = %v", scope)
	}
	if got := identity.Scope(nil, nil); got == nil || len(got) != 0 {
		t.Errorf("empty scope = %#v", got)
	}
	for _, c := range []struct {
		mode, ticker string
		want         bool
	}{{"brief", "BBB", true}, {"brief", "ZZZ", false}, {"chat", "ZZZ", true}} {
		if got := identity.InScope(c.mode, c.ticker, scope); got != c.want {
			t.Errorf("%s %s: %v", c.mode, c.ticker, got)
		}
	}
}
