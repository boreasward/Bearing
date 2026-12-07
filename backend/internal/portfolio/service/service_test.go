package service_test

import (
	"encoding/json"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/portfolio/service"
)

// The expected texts are what facts.exposure + deps.exposure_payload give for the same inputs.
func TestExposureMatchesPython(t *testing.T) {
	for _, c := range []struct{ equity, market, want string }{
		{"100160.500000000000", "55020.00000000", `{"pct":"0.5493","cap":"0.8","room":"25108.40","incomplete":false}`},
		{"", "0", `{"pct":null,"cap":"0.8","room":null,"incomplete":false}`},
		{"0", "5", `{"pct":null,"cap":"0.8","room":null,"incomplete":false}`},
		{"1000", "900", `{"pct":"0.9000","cap":"0.8","room":"0.00","incomplete":false}`},
		{"3", "2", `{"pct":"0.6667","cap":"0.8","room":"0.40","incomplete":false}`},
	} {
		var got service.Exposure
		if c.equity == "" {
			got = service.ComputeExposure(nil, basis.MustParse(c.market), basis.MustParse("0.8"), false)
		} else {
			equity := basis.MustParse(c.equity)
			got = service.ComputeExposure(&equity, basis.MustParse(c.market), basis.MustParse("0.8"), false)
		}
		data, err := json.Marshal(got.Payload())
		if err != nil || string(data) != c.want {
			t.Errorf("equity %q market %s: %s, want %s", c.equity, c.market, data, c.want)
		}
	}
}

func env(t *testing.T) service.Env {
	t.Helper()
	var session basis.Date
	if err := session.UnmarshalJSON([]byte(`"2026-11-04"`)); err != nil {
		t.Fatal(err)
	}
	clock := service.Clock{
		Now:       func() time.Time { return contracttest.SeedNow },
		Assistant: func() (config.Assistant, error) { return config.DefaultAssistant(), nil },
	}
	got, err := clock.NewEnv(session)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func page(t *testing.T, conn *gorm.DB) map[string]any {
	t.Helper()
	result, err := service.ReadAccountPage(conn, env(t))
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func exec(t *testing.T, conn *gorm.DB, query string) {
	t.Helper()
	if err := conn.Exec(query).Error; err != nil {
		t.Fatal(err)
	}
}

// Branches the seed does not reach: a reconciliation row, a recently closed plan, a position without a bar.
func TestAccountReconciliationOutcomesAndMissingClose(t *testing.T) {
	conn := contracttest.SeededDB(t)
	exec(t, conn, `INSERT INTO v3_equity (request_id, as_of, equity, note) VALUES ('r1', '2026-11-03', 100000.00, '券商')`)
	exec(t, conn, `INSERT INTO v3_trades (request_id, ticker, side, quantity, price, fee, executed_at, note)
	  VALUES ('zzz', 'ZZZ', 'buy', 10, 5, 0, '2026-11-02T15:00:00Z', '')`)
	exec(t, conn, `UPDATE v3_plans SET status = 'closed', ended_session = '2026-11-04', outcome = '{"realized_pnl": "12"}'
	  WHERE id = (SELECT min(id) FROM v3_plans)`)
	got := page(t, conn)

	reconciliation, _ := got["reconciliation"].(map[string]any)
	if reconciliation["reported"] != "100000.00" || reconciliation["as_of"] != "2026-11-03" || reconciliation["difference"] != "-110.500000000000" {
		t.Errorf("reconciliation = %v", reconciliation)
	}
	outcomes, _ := got["recent_outcomes"].([]any)
	if len(outcomes) != 1 || outcomes[0].(map[string]any)["outcome"].(map[string]any)["realized_pnl"] != "12" {
		t.Errorf("recent_outcomes = %v", outcomes)
	}
	exposure := got["exposure"].(map[string]any)
	if exposure["incomplete"] != true {
		t.Errorf("exposure = %v", exposure)
	}
}

// Card and action branches the seed does not reach.
func TestCardAndActionsOfATargetSaleWithSignals(t *testing.T) {
	conn := contracttest.SeededDB(t)
	exec(t, conn, `UPDATE v3_plans SET signal_kinds = '["pullback_end", "other"]', sizing = '{"short": true, "short_amount": "12.5"}',
	  warnings = '["stop_far"]', sell_instruction = 'target', sell_quantity = 100, stage = 2, tranche_shares = 100,
	  confirmed_stop_order = 36, stop_quantity_stale = true WHERE ticker = 'AAA'`)
	detail, err := service.ReadPlanDetail(conn, env(t), 1)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(detail)
	if err != nil {
		t.Fatal(err)
	}
	var card map[string]any
	if err := json.Unmarshal(data, &card); err != nil {
		t.Fatal(err)
	}
	want := `{"kind":"target_sell","reason":"目标位","sell_quantity":"100","stop":null,"text":"下次开盘卖出 100 股（第 2 目标位）"}`
	if got, _ := json.Marshal(card["next_action"]); string(got) != want {
		t.Errorf("next_action = %s", got)
	}
	for key, want := range map[string]string{
		"signal_kinds": `["pullback_end","other"]`, "signal_kind_texts": `["回调结束","other"]`, "short": `true`,
		"short_amount": `"12.5"`, "warnings": `["stop_far"]`, "sell_quantity": `"100"`, "stop_order_status": `"confirmed"`,
		"stop_quantity_stale": `true`,
	} {
		if got, _ := json.Marshal(card[key]); string(got) != want {
			t.Errorf("%s = %s, want %s", key, got, want)
		}
	}
	actions, err := service.PlanActions(conn, env(t))
	if err != nil {
		t.Fatal(err)
	}
	// the target sale sorts before the unconfirmed stop order
	if len(actions) != 2 || actions[0].Kind != "target_sell" || actions[0].Ticker != "AAA" || actions[1].Kind != "stop_order" {
		t.Errorf("actions = %+v", actions)
	}
}
