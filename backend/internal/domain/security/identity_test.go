package security

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// repoFile resolves a path relative to the repository root (this package lives in backend/internal/domain/security).
func repoFile(t *testing.T, rel string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestParseID(t *testing.T) {
	id, err := ParseID("HK:stock:0700.HK")
	if err != nil || id.String() != "HK:stock:00700.HK" {
		t.Fatal(id, err)
	}

	accepted := []struct{ in, want string }{
		{"US:stock:AAPL", "US:stock:AAPL"},
		{"US:stock:BRK.B", "US:stock:BRK-B"},
		{"US:stock:BRK-B", "US:stock:BRK-B"},
		{" us:STOCK:aapl ", "US:stock:AAPL"},
		{"US:index:SPX", "US:index:SPX"},
		{"US:index:ndx", "US:index:NDX"},
		{"CN:stock:600519.SH", "CN:stock:600519.SH"},
		{"CN:stock:300750.sz", "CN:stock:300750.SZ"},
		{"CN:stock:835185.BJ", "CN:stock:835185.BJ"},
		{"CN:index:000001.SH", "CN:index:000001.SH"},
		{"CN:index:399001.SZ", "CN:index:399001.SZ"},
		{"HK:stock:700.HK", "HK:stock:00700.HK"},
		{"HK:stock:00700.HK", "HK:stock:00700.HK"},
		{"HK:stock:5.HK", "HK:stock:00005.HK"},
		{"HK:stock:09988.HK", "HK:stock:09988.HK"},
		{"HK:index:hsi", "HK:index:HSI"},
		{"HK:index:HSTECH", "HK:index:HSTECH"},
	}
	for _, c := range accepted {
		got, err := ParseID(c.in)
		if err != nil || got.String() != c.want {
			t.Errorf("ParseID(%q) = %v, %v; want %s", c.in, got, err, c.want)
			continue
		}
		again, err := ParseID(got.String())
		if err != nil || again != got {
			t.Errorf("ParseID is not idempotent for %q: %v, %v", c.in, again, err)
		}
	}

	rejected := []string{
		"", "AAPL", "US:AAPL", "US:stock", "US:stock:AAPL:x",
		"000001", "CN:stock:000001", "CN:stock:600519", "CN:index:000300", "CN:stock:60051.SH",
		"CN:stock:600519.HK", "CN:stock:600519.SS",
		"XX:stock:AAPL", "JP:stock:7203",
		"US:stock:", "US:stock:AAPL.SH", "US:stock:600519.SH", "US:stock:1AAPL", "US:stock:AAPL B",
		"HK:stock:123456.HK", "HK:stock:0.HK", "HK:stock:00000.HK", "HK:stock:HSI", "HK:stock:0700",
		"US:index:^GSPC", "US:index:", "HK:index:HS I",
	}
	for _, in := range rejected {
		if got, err := ParseID(in); err == nil || !errors.Is(err, ErrInvalidID) {
			t.Errorf("ParseID(%q) = %v, %v; want ErrInvalidID", in, got, err)
		}
	}

	for _, in := range []string{"US:etf:SPY", "CN:etf:510300.SH", "HK:etf:02800.HK", "US:fund:VTSAX", "US:option:AAPL"} {
		if got, err := ParseID(in); !errors.Is(err, ErrUnsupportedAsset) {
			t.Errorf("ParseID(%q) = %v, %v; want ErrUnsupportedAsset", in, got, err)
		}
	}
}

func TestMarketLocation(t *testing.T) {
	for market, name := range map[string]string{"US": "America/New_York", "CN": "Asia/Shanghai", "HK": "Asia/Hong_Kong"} {
		loc, ok := Location(market)
		if !ok || loc.String() != name {
			t.Errorf("Location(%s) = %v, %v; want %s", market, loc, ok, name)
		}
	}
	if _, ok := Location("JP"); ok {
		t.Error("Location(JP) should be unknown")
	}
}

func TestVendorSymbol(t *testing.T) {
	cases := []struct {
		id, vendor, want string
		ok               bool
	}{
		{"US:stock:AAPL", "yfinance", "AAPL", true},
		{"US:stock:AAPL", "tiingo", "AAPL", true},
		{"US:stock:AAPL", "eastmoney", "", false},
		{"US:stock:AAPL", "tencent", "", false},
		{"US:stock:BRK-B", "yfinance", "BRK-B", true},
		{"US:stock:BRK-B", "tiingo", "BRK-B", true},
		{"US:index:SPX", "yfinance", "", false},
		{"US:index:SPX", "tiingo", "", false},
		{"CN:stock:600519.SH", "yfinance", "600519.SS", true},
		{"CN:stock:600519.SH", "tiingo", "600519", true},
		{"CN:stock:600519.SH", "eastmoney", "1.600519", true},
		{"CN:stock:600519.SH", "tencent", "sh600519", true},
		{"CN:stock:600519.SH", "csindex", "", false},
		{"CN:stock:000001.SZ", "yfinance", "000001.SZ", true},
		{"CN:stock:000001.SZ", "tiingo", "000001", true},
		{"CN:stock:000001.SZ", "eastmoney", "0.000001", true},
		{"CN:stock:000001.SZ", "tencent", "sz000001", true},
		{"CN:stock:835185.BJ", "yfinance", "", false},
		{"CN:stock:835185.BJ", "tiingo", "", false},
		{"CN:stock:835185.BJ", "eastmoney", "0.835185", true},
		{"CN:stock:835185.BJ", "tencent", "bj835185", true},
		{"CN:index:000300.SH", "yfinance", "000300.SS", true},
		{"CN:index:000300.SH", "tiingo", "", false},
		{"CN:index:000300.SH", "eastmoney", "1.000300", true},
		{"CN:index:000300.SH", "tencent", "sh000300", true},
		{"CN:index:000300.SH", "csindex", "000300", true},
		{"CN:index:399006.SZ", "yfinance", "399006.SZ", true},
		{"CN:index:399006.SZ", "eastmoney", "0.399006", true},
		{"CN:index:399006.SZ", "tencent", "sz399006", true},
		{"CN:index:399006.SZ", "csindex", "", false},
		{"HK:stock:00005.HK", "yfinance", "0005.HK", true},
		{"HK:stock:00005.HK", "tiingo", "", false},
		{"HK:stock:00005.HK", "eastmoney", "116.00005", true},
		{"HK:stock:00005.HK", "tencent", "hk00005", true},
		{"HK:stock:00700.HK", "yfinance", "0700.HK", true},
		{"HK:stock:00700.HK", "eastmoney", "116.00700", true},
		{"HK:stock:00700.HK", "tencent", "hk00700", true},
		{"HK:stock:09988.HK", "yfinance", "9988.HK", true},
		{"HK:stock:80737.HK", "yfinance", "80737.HK", true},
		{"HK:index:HSI", "yfinance", "", false},
		{"HK:index:HSI", "eastmoney", "", false},
		{"HK:index:HSI", "tencent", "hkHSI", true},
		{"HK:index:HSTECH", "tencent", "hkHSTECH", true},
		{"US:stock:AAPL", "stooq", "", false},
	}
	for _, c := range cases {
		id, err := ParseID(c.id)
		if err != nil {
			t.Fatal(c.id, err)
		}
		got, ok := VendorSymbol(id, c.vendor, nil)
		if got != c.want || ok != c.ok {
			t.Errorf("VendorSymbol(%s, %s) = %q, %v; want %q, %v", c.id, c.vendor, got, ok, c.want, c.ok)
		}
	}

	spx := ID{"US", "index", "SPX"}
	explicit := map[string]string{"yfinance": "^GSPC", "tencent": "us.INX", "tiingo": ""}
	if got, ok := VendorSymbol(spx, "yfinance", explicit); !ok || got != "^GSPC" {
		t.Errorf("explicit yfinance = %q, %v", got, ok)
	}
	if got, ok := VendorSymbol(spx, "eastmoney", explicit); ok {
		t.Errorf("an unmapped vendor on an index must not be guessed: %q", got)
	}
	// An explicit entry wins over the deterministic rule, and an empty one means "this vendor does not carry it".
	aapl := ID{"US", "stock", "AAPL"}
	if got, ok := VendorSymbol(aapl, "yfinance", map[string]string{"yfinance": "AAPL.O"}); !ok || got != "AAPL.O" {
		t.Errorf("explicit override = %q, %v", got, ok)
	}
	if got, ok := VendorSymbol(aapl, "tiingo", map[string]string{"tiingo": ""}); ok {
		t.Errorf("explicitly unsupported vendor = %q, %v", got, ok)
	}
	if _, ok := VendorSymbol(ID{"JP", "stock", "7203"}, "yfinance", nil); ok {
		t.Error("unknown market must not map")
	}
}

func TestCoreIndices(t *testing.T) {
	seeds, err := ParseCoreIndicesJSON(repoFile(t, "config/universes/core_indices.json"))
	if err != nil {
		t.Fatal(err)
	}
	wantIDs := map[string][]string{
		"US": {"US:index:SPX", "US:index:NDX", "US:index:IXIC", "US:index:DJI"},
		"CN": {"CN:index:000001.SH", "CN:index:399001.SZ", "CN:index:000300.SH", "CN:index:399006.SZ", "CN:index:000688.SH", "CN:index:000905.SH"},
		"HK": {"HK:index:HSI", "HK:index:HSCEI", "HK:index:HSTECH"},
	}
	got := map[string][]string{}
	seen := map[string]bool{}
	currency := map[string]string{"US": "USD", "CN": "CNY", "HK": "HKD"}
	for _, s := range seeds {
		key := s.ID.String()
		if seen[key] {
			t.Errorf("duplicate seed %s", key)
		}
		seen[key] = true
		got[s.ID.Market] = append(got[s.ID.Market], key)
		if s.ID.AssetType != "index" {
			t.Errorf("%s is not an index", key)
		}
		if s.NameZH == "" || s.NameEN == "" {
			t.Errorf("%s misses a name: %+v", key, s)
		}
		if s.Currency != currency[s.ID.Market] {
			t.Errorf("%s currency = %q", key, s.Currency)
		}
		for _, vendor := range []string{"yfinance", "eastmoney", "tencent"} {
			if sym, ok := VendorSymbol(s.ID, vendor, s.VendorSymbols); !ok || sym == "" {
				t.Errorf("%s has no %s symbol", key, vendor)
			}
		}
		// Wherever a deterministic rule exists it must agree with the seed's explicit symbol.
		for vendor, explicit := range s.VendorSymbols {
			if derived, ok := VendorSymbol(s.ID, vendor, nil); ok && derived != explicit {
				t.Errorf("%s %s: derived %q != explicit %q", key, vendor, derived, explicit)
			}
		}
	}
	if len(seeds) != 13 || len(got["US"]) != 4 || len(got["CN"]) != 6 || len(got["HK"]) != 3 {
		t.Fatalf("counts: total %d, %v", len(seeds), got)
	}
	for market, want := range wantIDs {
		if strings.Join(got[market], ",") != strings.Join(want, ",") {
			t.Errorf("%s indices = %v, want %v", market, got[market], want)
		}
	}
	spx := seeds[0]
	if spx.VendorSymbols["yfinance"] != "^GSPC" || spx.VendorSymbols["eastmoney"] != "100.SPX" || spx.VendorSymbols["tencent"] != "us.INX" {
		t.Errorf("SPX vendor symbols: %v", spx.VendorSymbols)
	}
}

func TestParseCoreIndicesJSONRejects(t *testing.T) {
	entry := func(id, currency, vendors string) string {
		return `{"name":"core","as_of":"2026-12-13","source":"x","indices":[{"security_id":"` + id +
			`","name_zh":"中","name_en":"en","currency":"` + currency + `","vendor_symbols":` + vendors + `}]}`
	}
	good := entry("US:index:SPX", "USD", `{"yfinance":"^GSPC"}`)
	if _, err := ParseCoreIndicesJSON([]byte(good)); err != nil {
		t.Fatal(err)
	}
	bad := map[string]string{
		"not json":         `{`,
		"stock seed":       entry("US:stock:AAPL", "USD", `{}`),
		"etf seed":         entry("US:etf:SPY", "USD", `{}`),
		"bad id":           entry("CN:index:000300", "CNY", `{}`),
		"wrong currency":   entry("US:index:SPX", "CNY", `{}`),
		"unknown vendor":   entry("US:index:SPX", "USD", `{"stooq":"^SPX"}`),
		"empty symbol":     entry("US:index:SPX", "USD", `{"yfinance":""}`),
		"unknown field":    strings.Replace(good, `"source":"x"`, `"source":"x","extra":1`, 1),
		"empty list":       `{"name":"core","as_of":"2026-12-13","source":"x","indices":[]}`,
		"non-canonical id": entry("HK:index:hsi", "HKD", `{}`),
	}
	for name, doc := range bad {
		if _, err := ParseCoreIndicesJSON([]byte(doc)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	dup := `{"name":"core","as_of":"2026-12-13","source":"x","indices":[` +
		`{"security_id":"US:index:SPX","name_zh":"a","name_en":"a","currency":"USD","vendor_symbols":{}},` +
		`{"security_id":"US:index:SPX","name_zh":"b","name_en":"b","currency":"USD","vendor_symbols":{}}]}`
	if _, err := ParseCoreIndicesJSON([]byte(dup)); err == nil {
		t.Error("duplicate seeds accepted")
	}
}
