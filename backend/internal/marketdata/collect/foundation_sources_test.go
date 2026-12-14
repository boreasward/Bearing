package collect

import (
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/security"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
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
