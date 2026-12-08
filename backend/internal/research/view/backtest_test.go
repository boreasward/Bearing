package view_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/research/view"
)

// testdata/backtest.json holds what facts.backtest_view gives for the inputs.
type expected struct {
	Places []struct {
		In    json.RawMessage `json:"in"`
		Two   *string         `json:"two"`
		Three *string         `json:"three"`
	} `json:"places"`
}

func backtestData(t *testing.T) expected {
	t.Helper()
	data, err := os.ReadFile("testdata/backtest.json")
	if err != nil {
		t.Fatal(err)
	}
	var out expected
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func same(t *testing.T, name string, want json.RawMessage, got any) {
	t.Helper()
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if err := contracttest.Exact(want, encoded); err != nil {
		t.Errorf("%s: %v", name, err)
	}
}

func TestPlacesMatchPython(t *testing.T) {
	for _, c := range backtestData(t).Places {
		two, three, err := view.Places(c.In)
		if err != nil {
			t.Fatal(err)
		}
		same(t, string(c.In), mustJSON(c.Two), two)
		same(t, string(c.In), mustJSON(c.Three), three)
	}
}

func mustJSON(v any) json.RawMessage {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return data
}

// The ticker's history: a replayed stock that never fired is ok with no rows, one the run did not replay is
// insufficient, a stale run says so.
func TestTickerHistoryStates(t *testing.T) {
	conn := contracttest.SeededDB(t)
	var today basis.Date
	_ = today.UnmarshalJSON([]byte(`"2027-06-01"`))
	cfg := config.DefaultAssistant()
	if err := conn.Exec(`UPDATE v3_backtest_runs SET report = jsonb_set(report, '{tickers}', '["T0","QUIET"]')`).Error; err != nil {
		t.Fatal(err)
	}
	for ticker, want := range map[string]string{"QUIET": "ok||true", "GONE": "insufficient|上次回测不含这只股票，重跑后才有|true"} {
		got, err := view.TickerHistory(conn, ticker, cfg, today)
		if err != nil {
			t.Fatal(err)
		}
		note := ""
		if got.Note != nil {
			note = *got.Note
		}
		stale := got.Run != nil && got.Run.Stale
		if s := got.Status + "|" + note + "|" + map[bool]string{true: "true", false: "false"}[stale]; s != want || got.Total != 0 || len(got.Rows) != 0 {
			t.Errorf("%s: %s %+v", ticker, s, got)
		}
	}
	cfg.Backtest.HoldCap = 5
	got, err := view.TickerHistory(conn, "T0", cfg, today)
	if err != nil || got.Status != "stale_params" || got.Run == nil || len(got.Rows) != 0 {
		t.Errorf("%+v %v", got, err)
	}
	page, err := view.ReadBacktest(conn, cfg, today)
	if err != nil || page.Status != "stale_params" || *page.Note != "信号参数已变，需要重跑回测" || page.Run == nil || len(page.ByKind) != 0 {
		t.Errorf("%+v %v", page, err)
	}
}
