package collect

import (
	"encoding/json"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/domain/security"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
)

func TestTallyActionsSkippedOnBackupJSON(t *testing.T) {
	const field = "actions_skipped_on_backup"
	cases := map[string]func() model.FetchRun{
		"legacy": func() model.FetchRun {
			tally := NewTally("bars", "stock_bars")
			for i, ticker := range []string{"AAPL", "NVDA"} {
				tally.OK(ticker, nil, 0, Booking{ActionsSkippedOnBackup: i == 0})
			}
			return tally.Row(RowParams{})
		},
		"foundation": func() model.FetchRun {
			tally := newFoundationTally(foundationStocks)
			for i, ticker := range []string{"AAPL", "NVDA"} {
				id := security.ID{Market: security.MarketUS, AssetType: security.AssetStock, Code: ticker}
				target := foundationTarget{ID: id.String()}
				target.observe(model.Batch{Profile: model.Profile{ID: id}, IsBackup: true, ActionsComplete: i != 0,
					Bars: []security.Bar{{TradeDate: foundationDay("2025-01-03")}}})
				tally.add(target)
			}
			return tally.row(RowParams{})
		},
	}
	for _, mode := range []string{"legacy", "foundation"} {
		t.Run(mode, func(t *testing.T) {
			data, err := json.Marshal(cases[mode]().Detail)
			if err != nil {
				t.Fatal(err)
			}
			var detail struct {
				Targets []map[string]json.RawMessage `json:"targets"`
			}
			if err := json.Unmarshal(data, &detail); err != nil {
				t.Fatal(err)
			}
			if len(detail.Targets) != 2 {
				t.Fatalf("expected two target records: %s", data)
			}
			if string(detail.Targets[0][field]) != "true" {
				t.Errorf("missing true flag: %s", data)
			}
			if _, present := detail.Targets[1][field]; present {
				t.Errorf("false flag should be omitted: %s", data)
			}
		})
	}
}

func TestFoundationParity(t *testing.T) {
	day := foundationDay("2025-01-03")
	id, _ := security.ParseID("US:stock:AAPL")
	primary := model.Batch{Profile: model.Profile{ID: id}, ActionsComplete: true, Bars: []security.Bar{{TradeDate: day, Close: *feed.Decimal("100")}},
		Actions: []security.Action{{ExDate: day, Active: true, SplitFactor: *feed.Decimal("2")}}}
	for _, tt := range []struct {
		price, split, status string
		sameDay, actions     bool
	}{
		{"100.01", "2.0001", "match", true, true},
		{"100.0101", "2", "difference", true, true},
		{"100", "2.00010001", "difference", true, true},
		{"100", "2", "unverifiable", false, true},
		{"100", "2", "unverifiable", true, false},
	} {
		backup := primary
		backup.Bars = append([]security.Bar(nil), primary.Bars...)
		backup.Bars[0].Close = *feed.Decimal(tt.price)
		backup.Actions = []security.Action{{ExDate: day, Active: true, SplitFactor: *feed.Decimal(tt.split)}}
		if !tt.sameDay {
			backup.Bars[0].TradeDate = day.AddDate(0, 0, 1)
		}
		backup.ActionsComplete = tt.actions
		if got := compareFoundation(primary, backup); got.Status != tt.status {
			t.Errorf("%+v: %+v", tt, got)
		}
	}
}
