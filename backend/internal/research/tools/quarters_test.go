package tools

import (
	"encoding/json"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/domain/pyjson"
)

// The expected rows are what data.repo.financial_quarters answers for the same facts: a quarter is a duration fact of
// 60–120 days, an instant fact shows on a quarter's end date, and a fact with conflicting sources says so.
func TestQuartersOfMatchesPython(t *testing.T) {
	var payloads []json.RawMessage
	if err := json.Unmarshal([]byte(`[{"metric":"revenue","value":100.0,"unit":"USD","start":"2026-07-01","end":"2026-09-30","period_kind":"duration","form":"10-Q","filed":"2026-10-20"},{"metric":"net_income","value":"12","unit":"USD","start":"2026-07-01","end":"2026-09-30","period_kind":"duration","form":"10-Q","filed":"2026-10-20","conflicts":[{"v":1}]},{"metric":"revenue","value":300,"unit":"USD","start":"2026-01-01","end":"2026-09-30","period_kind":"duration"},{"metric":"assets","value":5000,"unit":"USD","end":"2026-09-30","period_kind":"instant","conflicts":[]},{"metric":"assets","value":4000,"unit":"USD","end":"2026-05-15","period_kind":"instant"},{"metric":"revenue","value":90,"unit":"USD","start":"2026-04-01","end":"2026-06-30","period_kind":"duration"}]`), &payloads); err != nil {
		t.Fatal(err)
	}
	rows, err := quartersOf(payloads)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pyjson.Compact(rows)
	if err != nil {
		t.Fatal(err)
	}
	const want = `[{"conflict":false,"filed":null,"form":null,"metric":"assets","period":"2026-09-30","start":null,"unit":"USD","value":5000},` +
		`{"conflict":true,"filed":"2026-10-20","form":"10-Q","metric":"net_income","period":"2026-09-30","start":"2026-07-01","unit":"USD","value":"12"},` +
		`{"conflict":false,"filed":"2026-10-20","form":"10-Q","metric":"revenue","period":"2026-09-30","start":"2026-07-01","unit":"USD","value":100.0},` +
		`{"conflict":false,"filed":null,"form":null,"metric":"revenue","period":"2026-06-30","start":"2026-04-01","unit":"USD","value":90}]`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
