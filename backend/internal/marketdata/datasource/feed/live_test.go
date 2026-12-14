//go:build live

package feed_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/csindex"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/eastmoney"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/sec"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/tencent"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/tiingo"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/yahoo"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
	"github.com/shopspring/decimal"
)

func TestFoundationLiveSources(t *testing.T) {
	if os.Getenv("IA_MD_LIVE") != "1" {
		t.Skip("set IA_MD_LIVE=1 for public read-only probes")
	}
	credentials, err := config.LoadCredentials("")
	if err != nil {
		t.Fatal("source configuration could not be read")
	}
	policy := httpx.Once()
	policy.Total, policy.Connect = 10*time.Second, 5*time.Second
	options := feed.Options{Client: httpx.NewClient(policy)}
	y, err := yahoo.New(yahoo.Options{Foundation: options})
	if err != nil {
		t.Fatal(err)
	}
	defer y.Close()
	t.Log("Representative historical windows; recent full-window acceptance is a separate T6 check")
	t.Run("YahooAuthenticatedChart", func(t *testing.T) {
		authenticated, err := yahoo.New(yahoo.Options{TimeoutSeconds: 8})
		if err != nil {
			t.Fatal(err)
		}
		defer authenticated.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		day := feed.DateField("2024-06-07")
		result, old, err := authenticated.FetchWithLegacy(ctx, feed.Request{Symbol: "NVDA", Market: "US", AssetType: "stock", Start: day, End: day})
		if err != nil || old.Err != nil || len(result.Attempts) != 1 || len(result.Bars) != 1 || len(old.Bars) != 1 {
			t.Fatalf("authenticated sample unavailable: chart attempts=%s foundation=%v legacy=%v", attempts(result.Attempts), err, old.Err)
		}
		t.Logf("one authenticated chart attempt %s: normalized DTO close=%s, legacy close=%s", attempts(result.Attempts), result.Bars[0].Close, old.Bars[0].Close)
		verifyNvidiaSplit(t, result)
	})
	tiingoOptions := options
	tiingoOptions.IsVerifiedStock = func(req feed.Request) bool { return req.Symbol == "AAPL" || req.Symbol == "NVDA" }
	ti := tiingo.New(tiingoOptions)
	em, qq, cs := eastmoney.New(options), tencent.New(options), csindex.New(options)
	sources := map[string]feed.Source{"yfinance": y, "tiingo": ti, "eastmoney": em, "tencent": qq, "csindex": cs}
	if credentials.SECUserAgent == "" {
		t.Log("SEC directory restricted: SEC_USER_AGENT is absent, zero calls")
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		m, err := sec.New(sec.Options{UserAgent: credentials.SECUserAgent}).Lookup(ctx, feed.Request{Symbol: "AAPL", Market: "US", AssetType: "stock"})
		cancel()
		t.Logf("SEC AAPL name=%q exchange=%q type=%q attempts=%s err=%v", m.Name, m.Exchange, m.AssetType, attempts(m.Attempts), err)
	}

	for _, test := range []struct {
		id, from, to string
		vendors      map[string]string
	}{
		{"US:stock:AAPL", "2020-08-05", "2020-09-02", map[string]string{"yfinance": "AAPL", "tiingo": "AAPL"}},
		{"US:stock:NVDA", "2024-06-05", "2024-06-07", map[string]string{"yfinance": "NVDA", "tiingo": "NVDA"}},
		{"CN:stock:600519.SH", "2024-08-01", "2025-08-01", map[string]string{"eastmoney": "1.600519", "tencent": "sh600519"}},
		{"CN:stock:002594.SZ", "2024-08-01", "2025-08-01", map[string]string{"eastmoney": "0.002594", "tencent": "sz002594"}},
		{"CN:stock:688981.SH", "2024-08-01", "2025-08-01", map[string]string{"eastmoney": "1.688981", "tencent": "sh688981"}},
		{"CN:stock:300750.SZ", "2024-08-01", "2025-08-01", map[string]string{"eastmoney": "0.300750", "tencent": "sz300750"}},
		{"CN:stock:835185.BJ", "2024-08-01", "2025-08-01", map[string]string{"eastmoney": "0.835185", "tencent": "bj835185"}},
		{"CN:stock:920185.BJ", "2025-07-29", "2025-08-01", map[string]string{"eastmoney": "0.920185", "tencent": "bj920185"}},
		{"HK:stock:00700.HK", "2024-08-01", "2025-08-01", map[string]string{"eastmoney": "116.00700", "tencent": "hk00700", "yfinance": "0700.HK"}},
		{"HK:stock:00005.HK", "2024-08-01", "2025-08-01", map[string]string{"eastmoney": "116.00005", "tencent": "hk00005", "yfinance": "0005.HK"}},
		{"HK:stock:00939.HK", "2025-04-28", "2025-05-02", map[string]string{"eastmoney": "116.00939"}},
	} {
		t.Run(test.id, func(t *testing.T) {
			market := strings.Split(test.id, ":")[0]
			minOverlap := 1
			if feed.DateField(test.to).Sub(feed.DateField(test.from)) >= 365*24*time.Hour {
				minOverlap = 200
			}
			results := fetchLive(t, sources, test.vendors, market, "stock", test.from, test.to)
			switch market {
			case "US":
				if yResult, found := results["yfinance"]; found {
					if test.id == "US:stock:NVDA" {
						verifyNvidiaSplit(t, yResult)
					}
				}
				compare(t, results, "yfinance", "tiingo", decimal.RequireFromString("0.0001"), true, 1)
			case "CN":
				compare(t, results, "eastmoney", "tencent", decimal.RequireFromString("0.01"), false, minOverlap)
			case "HK":
				if len(test.vendors) > 1 {
					compare(t, results, "tencent", "yfinance", decimal.RequireFromString("0.01"), false, minOverlap)
					for _, provider := range []string{"tencent", "yfinance"} {
						compare(t, results, "eastmoney", provider, decimal.RequireFromString("0.01"), false, minOverlap)
					}
				}
			}
		})
	}

	body, err := os.ReadFile("../../../../../config/universes/core_indices.json")
	if err != nil {
		t.Fatal(err)
	}
	var universe struct {
		Indices []struct {
			ID      string            `json:"security_id"`
			Vendors map[string]string `json:"vendor_symbols"`
		}
	}
	if err := json.Unmarshal(body, &universe); err != nil || len(universe.Indices) != 13 {
		t.Fatalf("expected 13 core indices: %v (%d)", err, len(universe.Indices))
	}
	for _, index := range universe.Indices {
		t.Run(index.ID, func(t *testing.T) {
			market := strings.Split(index.ID, ":")[0]
			results := fetchLive(t, sources, index.Vendors, market, "index", "2025-07-29", "2025-08-01")
			verified := 0
			for provider, result := range results {
				if indexSampleDays(result.Bars) {
					verified++
					continue
				}
				t.Logf("%s did not return all four expected index sessions", provider)
			}
			if verified < 2 {
				t.Error("coverage restricted: fewer than two sources returned the four expected raw index sessions")
			}
		})
	}
}

func indexSampleDays(bars []feed.Bar) bool {
	const sessions = 4
	if len(bars) != sessions {
		return false
	}
	first := feed.DateField("2025-07-29")
	for i, bar := range bars {
		if !bar.Date.Equal(first.AddDate(0, 0, i)) {
			return false
		}
	}
	return true
}

func fetchLive(t *testing.T, sources map[string]feed.Source, symbols map[string]string, market, asset, from, to string) map[string]feed.Result {
	t.Helper()
	results := map[string]feed.Result{}
	for _, provider := range []string{"yfinance", "tiingo", "eastmoney", "tencent", "csindex"} {
		symbol := symbols[provider]
		if symbol == "" {
			continue
		}
		req := feed.Request{Symbol: symbol, Market: market, AssetType: asset, Start: feed.DateField(from), End: feed.DateField(to)}
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
		r, err := sources[provider].Fetch(ctx, req)
		cancel()
		if err != nil || len(r.Bars) == 0 {
			t.Logf("%s %s unavailable attempts=%s err=%v", provider, symbol, attempts(r.Attempts), err)
			for _, a := range r.Actions {
				t.Logf("%s %s partial ex=%s split=%v cash=%v %s rights=%v", provider, symbol, a.Date.Format(time.DateOnly), a.SplitFactor, a.CashDividend, a.DividendCurrency, a.RightsRatio)
			}
			if len(symbols) == 1 {
				t.Error("coverage restricted: designated source returned no prices")
			}
			continue
		}
		if !r.BarsComplete {
			t.Logf("%s %s incomplete price window attempts=%s", provider, symbol, attempts(r.Attempts))
			observed := false
			for _, gap := range r.Gaps {
				if bar := gap.ObservedBar; bar != nil {
					t.Errorf("%s %s rejected %s close=%s volume=%s: %s", provider, symbol, bar.Date.Format(time.DateOnly), bar.Close, bar.Volume, gap.Reason)
					observed = true
				}
			}
			if !observed {
				continue
			}
		}
		first, last := r.Bars[0], r.Bars[len(r.Bars)-1]
		t.Logf("%s %s→%s %s %s %s bars=%d %s..%s close=%s vol=%v[%s] turnover=%v[%s] basis=%s chain=%t events=%d+%d complete=%t attempts=%s",
			provider, symbol, r.Metadata.Symbol, r.Metadata.Exchange, r.Metadata.Zone, r.Metadata.Currency, len(r.Bars),
			first.Date.Format(time.DateOnly), last.Date.Format(time.DateOnly), last.Close, last.Volume, last.VolumeUnit, last.Turnover, last.TurnoverUnit,
			r.Basis.Format(time.DateOnly), r.SplitChainComplete, len(r.Actions), len(r.TailActions), r.ActionsComplete, attempts(r.Attempts))
		for _, a := range r.Actions {
			t.Logf("%s %s ex=%s split=%v cash=%v %s rights=%v", provider, symbol, a.Date.Format(time.DateOnly), a.SplitFactor, a.CashDividend, a.DividendCurrency, a.RightsRatio)
		}
		if market == "CN" && asset == "stock" {
			ratios(t, provider, r.Bars)
		}
		results[provider] = r
	}
	return results
}

func attempts(all []httpx.Attempt) string {
	out := make([]string, 0, len(all))
	for _, a := range all {
		out = append(out, fmt.Sprintf("%d/%s", a.Status, a.Kind))
	}
	return strings.Join(out, ",")
}

func verifyNvidiaSplit(t *testing.T, r feed.Result) {
	t.Helper()
	if !r.SplitChainComplete || len(r.Bars) == 0 {
		t.Error("NVDA split chain through Basis is unverified")
		return
	}
	for _, tail := range r.TailActions {
		if tail.Date.Equal(feed.DateField("2024-06-10")) && tail.SplitFactor != nil && tail.SplitFactor.Equal(decimal.NewFromInt(10)) {
			t.Logf("NVDA 2024-06-10 10:1 tail split, pre-split close=%s", rawPrice(r, r.Bars[len(r.Bars)-1], r.Bars[len(r.Bars)-1].Close))
			return
		}
	}
	t.Error("NVDA 10:1 split absent from tail")
}

func rawPrice(r feed.Result, b feed.Bar, price *decimal.Decimal) decimal.Decimal {
	value := *price
	if b.PriceBasis == feed.SplitAdjusted {
		for _, actions := range [][]feed.Action{r.Actions, r.TailActions} {
			for _, a := range actions {
				if a.Date.After(b.Date) && a.SplitFactor != nil {
					value = value.Mul(*a.SplitFactor)
				}
			}
		}
	}
	return value
}

func compare(t *testing.T, results map[string]feed.Result, left, right string, tolerance decimal.Decimal, relative bool, minOverlap int) {
	t.Helper()
	a, hasA := results[left]
	b, hasB := results[right]
	if !hasA || !hasB || !canCompare(a) || !canCompare(b) {
		t.Errorf("coverage restricted: %s/%s raw close overlap unverified", left, right)
		return
	}
	byDay := map[time.Time]feed.Bar{}
	for _, bar := range observations(b) {
		byDay[bar.Date] = bar
	}
	count := 0
	maximum := decimal.Zero
	var maxDay time.Time
	for _, bar := range observations(a) {
		other, ok := byDay[bar.Date]
		if !ok {
			continue
		}
		count++
		pairs := [][2]*decimal.Decimal{{bar.Close, other.Close}}
		if relative {
			pairs = append(pairs, [2]*decimal.Decimal{bar.Open, other.Open}, [2]*decimal.Decimal{bar.High, other.High}, [2]*decimal.Decimal{bar.Low, other.Low})
		}
		for _, pair := range pairs {
			x, y := rawPrice(a, bar, pair[0]), rawPrice(b, other, pair[1])
			delta := x.Sub(y).Abs()
			if relative && !y.IsZero() {
				delta = delta.Div(y.Abs())
			}
			if delta.GreaterThan(maximum) {
				maximum, maxDay = delta, bar.Date
			}
		}
	}
	metric := "close"
	if relative {
		metric = "OHLC"
		verifySplitAgreement(t, a, b)
	}
	if count < minOverlap {
		t.Errorf("coverage restricted: %s/%s %s overlap=%d sessions, want at least %d", left, right, metric, count, minOverlap)
	}
	if maximum.GreaterThan(tolerance) {
		t.Errorf("%s/%s %s overlap=%d, max delta=%s at %s (allowed=%s)", left, right, metric, count, maximum, maxDay.Format(time.DateOnly), tolerance)
		return
	}
	t.Logf("%s/%s %s overlap=%d max delta=%s", left, right, metric, count, maximum)
}

func verifySplitAgreement(t *testing.T, a, b feed.Result) {
	t.Helper()
	if !a.SplitChainComplete || !b.SplitChainComplete {
		t.Error("coverage restricted: split-chain parity unverified")
		return
	}
	splits := func(r feed.Result) map[time.Time]decimal.Decimal {
		out := make(map[time.Time]decimal.Decimal)
		for _, events := range [][]feed.Action{r.Actions, r.TailActions} {
			for _, event := range events {
				if event.SplitFactor != nil {
					out[event.Date] = *event.SplitFactor
				}
			}
		}
		return out
	}
	left, right := splits(a), splits(b)
	if len(left) != len(right) {
		t.Errorf("split count mismatch: %d/%d", len(left), len(right))
		return
	}
	for date, ratio := range left {
		if !ratio.Equal(right[date]) {
			t.Errorf("split ratio mismatch %s: %s/%s", date.Format(time.DateOnly), ratio, right[date])
		}
	}
}

// Include rejected observations in the public-source verdict. They remain outside the usable price series.
func observations(r feed.Result) []feed.Bar {
	bars := append([]feed.Bar(nil), r.Bars...)
	for _, gap := range r.Gaps {
		if gap.ObservedBar != nil {
			bars = append(bars, *gap.ObservedBar)
		}
	}
	return bars
}

func canCompare(r feed.Result) bool {
	return len(r.Bars) > 0 && (r.Bars[0].PriceBasis == feed.Raw || r.SplitChainComplete)
}

func ratios(t *testing.T, provider string, bars []feed.Bar) {
	t.Helper()
	var low, high decimal.Decimal
	count := 0
	for _, b := range bars {
		if b.Volume == nil || !b.Volume.IsPositive() || b.Turnover == nil || !b.Turnover.IsPositive() || !b.Close.IsPositive() ||
			b.TurnoverUnit != feed.CurrencyUnits || b.VolumeUnit != feed.Lots && b.VolumeUnit != feed.Shares {
			continue
		}
		shares := *b.Volume
		if b.VolumeUnit == feed.Lots {
			shares = shares.Shift(2)
		}
		ratio := b.Turnover.Div(shares.Mul(*b.Close))
		if count == 0 || ratio.LessThan(low) {
			low = ratio
		}
		high = decimal.Max(high, ratio)
		count++
	}
	if count == 0 {
		t.Logf("%s volume/turnover unit coverage restricted: no usable turnover and shares pair", provider)
		return
	}
	t.Logf("%s turnover/(shares*close) n=%d range=%s..%s", provider, count, low.Round(4), high.Round(4))
	if low.LessThan(decimal.RequireFromString("0.85")) || high.GreaterThan(decimal.RequireFromString("1.15")) {
		t.Errorf("%s volume/turnover ratio is outside [0.85, 1.15]", provider)
	}
}
