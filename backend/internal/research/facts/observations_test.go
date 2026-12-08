package facts

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
)

// A stored fact that cannot be read is left out, as financial_series leaves out a row with bad dates; the background
// is computed from the rest. The expected values are Python's for the same rows:
//
//	_pe_json(financial_series(rows, limit=12), bars, bars[-1]["close"])
//
// (investment_assistant.facts.checkups and derivation.indicators.fiscal, with the bad row among the twelve).
func TestPEBackgroundSkipsBadRow(t *testing.T) {
	var payloads []json.RawMessage
	for i, q := range []struct {
		start, end, filed string
		income            int
	}{
		{"2025-01-01", "2025-03-31", "2025-05-01", 80}, {"2025-04-01", "2025-06-30", "2025-08-01", 90},
		{"2025-07-01", "2025-09-30", "2025-11-01", 100}, {"2025-10-01", "2025-12-31", "2026-02-01", 110},
		{"2026-01-01", "2026-03-31", "2026-05-01", 120}, {"2026-04-01", "2026-06-30", "2026-08-01", 140},
	} {
		for _, m := range []struct {
			metric, unit string
			value        int
		}{{"net_income", "USD", q.income}, {"weighted_shares", "shares", 50}} {
			payloads = append(payloads, json.RawMessage(fmt.Sprintf(`{"id":"%s%d","metric":"%s","value":%d,"unit":"%s",`+
				`"basis":"us-gaap:consolidated","start":"%s","end":"%s","accession":"a%d","filed":"%s"}`,
				m.metric, i, m.metric, m.value, m.unit, q.start, q.end, i, q.filed)))
		}
	}
	bad := json.RawMessage(`{"id":"bad","metric":"net_income","value":9,"start":"2026-07-01","end":20260930}`)
	payloads = append(payloads[:7:7], append([]json.RawMessage{bad}, payloads[7:]...)...)

	var bars []indicators.Bar
	for _, b := range []struct{ day, close string }{{"2026-02-02", "80"}, {"2026-05-04", "150"}, {"2026-08-03", "120"}} {
		day, err := time.Parse(time.DateOnly, b.day)
		if err != nil {
			t.Fatal(err)
		}
		bars = append(bars, indicators.Bar{Date: day, Close: basis.MustParse(b.close)})
	}
	got, err := json.Marshal(peBackground(indicators.FinancialSeries(observationsOf(payloads), financialQuarters), bars))
	if err != nil {
		t.Fatal(err)
	}
	diffs, err := golden.Compare(json.RawMessage(`{"status":"ok","pe":"12.8","low":"10.5","high":"17.9","position":"0.31"}`), got)
	if err != nil || len(diffs) > 0 {
		t.Errorf("%s: %v %v", got, diffs, err)
	}
}
