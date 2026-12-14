package collect

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/security"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/tiingo"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

func TestFoundationNormalize(t *testing.T) {
	id, _ := security.ParseID("US:stock:AAPL")
	start, end, basis := foundationDay("2025-01-02"), foundationDay("2025-01-06"), foundationDay("2025-01-07")
	span := security.Span{Start: start, End: end}
	bar := foundationTestBar(start, "10")
	bar.PriceBasis = feed.SplitAdjusted
	result := feed.Result{Basis: basis, Metadata: feed.Metadata{AssetType: "stock", Currency: "USD"}, SplitChainComplete: true,
		Bars:        []feed.Bar{bar, foundationTestBar(end, "50")},
		Actions:     []feed.Action{{Date: end, SplitFactor: feed.Decimal("2")}, {Date: end, CashDividend: feed.Decimal("0.25"), DividendCurrency: "USD", PriceBasis: feed.SplitAdjusted}},
		TailActions: []feed.Action{{Date: basis, SplitFactor: feed.Decimal("4")}}}
	batch, err := Normalize(result, id, span, basis.Add(45*time.Hour))
	if err == nil {
		t.Fatal("accepted split chain shorter than local basis")
	}
	batch, err = Normalize(result, id, span, basis.Add(21*time.Hour))
	if err != nil || len(batch.Bars) != 2 || !batch.Bars[0].Close.Equal(*feed.Decimal("80")) || batch.Bars[0].Volume != 125 || len(batch.Actions) != 1 || !batch.Actions[0].Active || !batch.Actions[0].CashDividend.Equal(*feed.Decimal("2")) || batch.Bars[1].PrevClose != nil {
		t.Fatalf("%+v %v", batch, err)
	}
	result.SplitChainComplete = false
	if _, err := Normalize(result, id, span, basis.Add(21*time.Hour)); err == nil {
		t.Fatal("accepted incomplete split chain")
	}
}

func TestFoundationTiingoSeparatesAvailableWindowAndTail(t *testing.T) {
	cfg, err := LoadFoundationConfig("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	calendar := cfg.Calendars["US"]
	start, end, basis := foundationDay("2025-01-01"), foundationDay("2025-01-06"), foundationDay("2025-01-07")
	missing := foundationDay("2025-01-02")
	now := basis.Add(22 * time.Hour)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tiingo/daily/AAPL":
			_, _ = fmt.Fprint(w, `{"ticker":"AAPL","assetType":"stock","exchangeCode":"NASDAQ","startDate":"2025-01-03","endDate":"2025-01-07"}`)
		case "/tiingo/daily/AAPL/prices":
			_, _ = fmt.Fprint(w, `[{"date":"2025-01-03","open":100,"high":100,"low":100,"close":100,"volume":1000,"splitFactor":1,"divCash":0},
			{"date":"2025-01-06","open":101,"high":101,"low":101,"close":101,"volume":1000,"splitFactor":1,"divCash":0}]`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	client := tiingo.New(feed.Options{BaseURL: server.URL, Client: server.Client(), Now: func() time.Time { return now }, Limiter: feed.NewLimiter(0),
		Quota: feed.NewQuota(feed.QuotaLimits{}), TradingSession: func(_ feed.Request, day time.Time) (bool, bool) { return calendar.IsTradingDay(day) },
		Credentials: func() (feed.Credentials, error) { return feed.Credentials{TiingoAPIKey: "fixture-key"}, nil }})
	result, err := client.Fetch(context.Background(), feed.Request{Symbol: "AAPL", Market: "US", AssetType: "stock", Start: start, End: end, Basis: basis})
	if err != nil || !result.ActionsComplete || result.SplitChainComplete || result.Metadata.FirstTrade.IsZero() || !result.Metadata.ListedDate.IsZero() {
		t.Fatalf("unexpected adapter evidence: %+v %v", result, err)
	}
	id, _ := security.ParseID("US:stock:AAPL")
	batch, err := Normalize(result, id, security.Span{Start: start, End: end}, now)
	if err != nil {
		t.Fatal(err)
	}
	FoundationCoverage(&batch, calendar, now, nil)
	var price, actions, tail bool
	for _, gap := range batch.Gaps {
		switch gap.Kind {
		case security.GapBars:
			price = gap.Span.Start.Equal(missing) && gap.Span.End.Equal(missing)
		case security.GapActions:
			actions = gap.Span.Start.Equal(missing) && gap.Span.End.Equal(missing)
		case security.GapBasis:
			tail = gap.Span.End.Equal(basis)
		}
	}
	if !price || !actions || !tail || len(batch.Bars) != 2 || batch.Profile.ListedDate != nil {
		t.Fatalf("coverage conflated dates: %+v", batch)
	}
}

func TestFoundationInvalidPrices(t *testing.T) {
	id, _ := security.ParseID("US:stock:AAPL")
	day := foundationDay("2025-01-06")
	for name, bar := range map[string]feed.Bar{
		"positive volume without prices": foundationTestBar(day, "0"),
		"negative prices":                foundationTestBar(day, "-2"),
		"future day":                     foundationTestBar(day.AddDate(0, 0, 2), "25"),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Normalize(feed.Result{Bars: []feed.Bar{bar}}, id, security.Span{Start: day, End: day}, day.Add(22*time.Hour))
			if kind, _ := httpx.Classify(err); kind != httpx.Parse {
				t.Fatalf("expected parse failure, got %v", err)
			}
		})
	}
}

func TestFoundationCoverageEvidence(t *testing.T) {
	cfg, err := LoadFoundationConfig("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	id, _ := security.ParseID("US:stock:AAPL")
	start, gap, end := foundationDay("2025-01-02"), foundationDay("2025-01-03"), foundationDay("2025-01-06")
	span := security.Span{Start: start, End: end}
	now := end.Add(22 * time.Hour)
	result := feed.Result{BarsComplete: true, ActionsComplete: true, Bars: []feed.Bar{foundationTestBar(start, "100"), foundationTestBar(end, "101")},
		Gaps: []feed.Gap{{Kind: "bars", Start: start, End: end, Reason: "provider page truncated"}}}
	batch, err := Normalize(result, id, span, now)
	if err != nil {
		t.Fatal(err)
	}
	FoundationCoverage(&batch, cfg.Calendars["US"], now, nil)
	if batch.BarsComplete || len(batch.Gaps) != 2 || batch.Bars[1].PrevClose != nil {
		t.Fatalf("%+v", batch)
	}
	for _, g := range batch.Gaps {
		if !g.Span.Start.Equal(gap) || !g.Span.End.Equal(gap) {
			t.Fatalf("provider gap hid observed prices: %+v", g)
		}
	}
	FoundationCoverage(&batch, cfg.Calendars["US"], now, []time.Time{gap})
	if !batch.BarsComplete || len(batch.Gaps) != 0 || batch.Bars[1].PrevClose != nil {
		t.Fatalf("%+v", batch)
	}
}
