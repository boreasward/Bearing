package identity_test

import (
	"testing"

	"github.com/boreasward/Bearing/backend/internal/domain/identity"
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
