package collect

import (
	"testing"

	"github.com/boreasward/Bearing/backend/internal/domain/security"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
)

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
