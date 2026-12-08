package facts_test

// The brief view against the database tests of the Python one (tests/test_v3_view.py, test_v3_brief.py,
// test_backtest_view.py) and one day with everything at once: the draft and the final text, the stored holdings and
// the actions must be Python's (contracts/scenarios/view.*).

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/domain/signals"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
	"github.com/boreasward/Bearing/backend/internal/research/facts"
	"github.com/boreasward/Bearing/backend/internal/research/facts/brief"
)

type viewCall struct {
	Session indicators.Date     `json:"session"`
	Cutoff  time.Time           `json:"cutoff"`
	Config  json.RawMessage     `json:"config"`
	Run     facts.RunFacts      `json:"run"`
	Tables  map[string][]string `json:"tables"`
}

type viewWant struct {
	Draft    string          `json:"draft"`
	Final    string          `json:"final"`
	Holdings json.RawMessage `json:"holdings"`
	Actions  json.RawMessage `json:"actions"`
}

func configOf(t *testing.T, file json.RawMessage) config.Assistant {
	t.Helper()
	path := filepath.Join(t.TempDir(), "assistant.json")
	if err := os.WriteFile(path, file, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadAssistant(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func sameText(t *testing.T, label, got, want string) {
	t.Helper()
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := range max(len(g), len(w)) {
		var a, b string
		if i < len(g) {
			a = g[i]
		}
		if i < len(w) {
			b = w[i]
		}
		if a != b {
			t.Errorf("%s line %d:\n got %q\nwant %q", label, i+1, a, b)
			return
		}
	}
}

func sameJSON(t *testing.T, label string, want, got json.RawMessage) {
	t.Helper()
	diffs, err := golden.Compare(want, got)
	if err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	for _, diff := range diffs {
		t.Errorf("%s: %s", label, diff)
	}
}

func TestBriefViewMatchesPython(t *testing.T) {
	for _, c := range golden.ContractCases(t, "scenarios", "view.") {
		t.Run(c.Name, func(t *testing.T) {
			var in struct {
				Calls []viewCall `json:"calls"`
			}
			c.Decode(t, &in)
			var out struct {
				Calls []viewWant `json:"calls"`
			}
			if err := json.Unmarshal(c.Output, &out); err != nil {
				t.Fatal(err)
			}
			for i, call := range in.Calls {
				conn := emptySchema(t)
				dbtest.LoadRows(t, conn, call.Tables)
				asOf := facts.AsOf{Session: call.Session.T(), Cutoff: call.Cutoff, Config: configOf(t, call.Config)}
				var view brief.View
				var actions map[string]*brief.NextAction
				// the job reads the view in a read-only transaction
				err := conn.Transaction(func(tx *gorm.DB) (err error) {
					if view, err = facts.BriefView(tx, asOf, call.Run); err != nil {
						return err
					}
					actions, err = facts.ActionsByTicker(tx, asOf)
					return err
				})
				if err != nil {
					t.Fatal(err)
				}
				want := out.Calls[i]
				sameText(t, "draft", brief.Render(view, false), want.Draft)
				sameText(t, "final", brief.Render(view, true), want.Final)
				records := []map[string]any{}
				for _, h := range view.Holdings {
					records = append(records, h.Record())
				}
				sameJSON(t, "holdings", want.Holdings, stored(t, records))
				sameJSON(t, "actions", want.Actions, stored(t, actions))
			}
		})
	}
}

// A stock whose records sell more than they hold gets a position_invalid row and no action
// (test_holdings_view_fallbacks). The account section cannot be built from such a ledger, here as in Python.
func TestHoldingsViewMarksABrokenLedger(t *testing.T) {
	conn := emptySchema(t)
	exec := func(sql string) {
		t.Helper()
		if err := conn.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO v3_trades (request_id, ticker, side, quantity, price, executed_at) VALUES " +
		"('a', 'AAA', 'buy', 10, 100, '2026-11-02T15:00Z'), ('b', 'BBB', 'sell', 3, 10, '2026-11-02T15:00Z')")
	asOf := facts.AsOf{Session: time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC),
		Cutoff: time.Date(2026, 11, 5, 3, 30, 0, 0, time.UTC), Config: defaultConfig(t)}
	rows, err := facts.HoldingsView(conn, asOf, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Ticker != "AAA" || rows[0].Error != "" || rows[0].LastClose != nil ||
		rows[1].Ticker != "BBB" || rows[1].Error != "position_invalid" || rows[1].Quantity != nil {
		t.Errorf("%+v", rows)
	}
	if _, err := facts.BriefView(conn, asOf, facts.RunFacts{}); err == nil {
		t.Error("a ledger that does not add up has no account view")
	}
}

// A stored plan may carry something that is not a signal kind: it is left out and the draft is still written.
func TestPendingPlanSignalKindsKeepsStrings(t *testing.T) {
	c := golden.ContractOne(t, "scenarios", "view.view_holds_pending_plans_and_account")
	var in struct {
		Calls []viewCall `json:"calls"`
	}
	c.Decode(t, &in)
	call := in.Calls[0]
	conn := emptySchema(t)
	dbtest.LoadRows(t, conn, call.Tables)
	changed := conn.Exec(`UPDATE v3_plans SET signal_kinds = '["pullback_end", 3, null, {"a": 1}]' WHERE status = 'pending'`)
	if changed.Error != nil || changed.RowsAffected == 0 {
		t.Fatalf("%d %v", changed.RowsAffected, changed.Error)
	}
	view, err := facts.BriefView(conn, facts.AsOf{Session: call.Session.T(), Cutoff: call.Cutoff,
		Config: configOf(t, call.Config)}, call.Run)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.PendingPlans) == 0 || !slices.Equal(view.PendingPlans[0].SignalKinds, []string{signals.NameOf("pullback_end")}) {
		t.Fatalf("%+v", view.PendingPlans)
	}
	if !strings.Contains(brief.Render(view, false), signals.NameOf("pullback_end")) {
		t.Error("the draft is without the signal")
	}
}

// One holding can be unchecked for two reasons on one pass, and both stay (facts/review.py).
func TestReviewUncheckedKeepsDuplicates(t *testing.T) {
	c := golden.ContractOne(t, "scenarios", "review.unchecked_keeps_one_entry_per_reason")
	var in struct {
		Calls []struct {
			Session indicators.Date     `json:"session"`
			Cutoff  time.Time           `json:"cutoff"`
			Tables  map[string][]string `json:"tables"`
		} `json:"calls"`
	}
	c.Decode(t, &in)
	conn := emptySchema(t)
	dbtest.LoadRows(t, conn, in.Calls[0].Tables)
	result, err := facts.ReviewPlans(conn, facts.AsOf{Session: in.Calls[0].Session.T(), Cutoff: in.Calls[0].Cutoff,
		Config: defaultConfig(t)})
	if err != nil || !slices.Equal(result.Unchecked, []string{"AAA", "AAA"}) {
		t.Errorf("%v %v", result.Unchecked, err)
	}
}
