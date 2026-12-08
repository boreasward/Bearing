package facts_test

// The daily check-up step (tests/test_v3_checkups.py): who is checked, the stored shape of every check-up, the
// signals with their preset outcomes and the scored returns.

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/research/facts"
	"github.com/boreasward/Bearing/backend/internal/research/model"
	"github.com/boreasward/Bearing/backend/internal/research/repository"
)

func signalRows(rows []model.Signal) []map[string]any {
	out := []map[string]any{}
	for _, s := range rows {
		out = append(out, map[string]any{"id": s.ID, "ticker": s.Ticker, "session": indicators.Date(s.Session),
			"kind": s.Kind, "close": indicators.Dec(s.Close), "stop": indicators.DecPtr(s.Stop), "outcome": s.Outcome,
			"outcome_reason": s.OutcomeReason, "plan_id": s.PlanID, "ret5": indicators.DecPtr(s.Ret5),
			"ret10": indicators.DecPtr(s.Ret10), "ret20": indicators.DecPtr(s.Ret20)})
	}
	return out
}

func allSignals(t *testing.T, conn *gorm.DB) []model.Signal {
	t.Helper()
	var sessions []string
	if err := conn.Raw("SELECT DISTINCT session::text FROM v3_signals").Scan(&sessions).Error; err != nil {
		t.Fatal(err)
	}
	var out []model.Signal
	for _, session := range sessions {
		day, err := time.Parse(time.DateOnly, session)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := repository.SignalsOn(conn, day)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, rows...)
	}
	slices.SortFunc(out, func(a, b model.Signal) int { return int(a.ID - b.ID) })
	return out
}

// check-ups are compared through the JSON that is stored, so that what v3_checkups.body holds is what is checked.
func bodies(t *testing.T, rows []facts.Checkup) []json.RawMessage {
	t.Helper()
	out := []json.RawMessage{}
	for _, row := range rows {
		out = append(out, stored(t, row))
	}
	return out
}

func TestCheckupsMatchPython(t *testing.T) {
	s := loadScenario(t, "checkups.mixed")
	var args struct {
		Industry map[string]*facts.Industry `json:"industry"`
	}
	if err := json.Unmarshal(s.args, &args); err != nil {
		t.Fatal(err)
	}
	// the whole step runs in the caller's transaction, as the job runs it
	err := s.conn.Transaction(func(tx *gorm.DB) error {
		targets, err := facts.Targets(tx)
		if err != nil {
			return err
		}
		s.is(t, "targets", targets)
		rows, err := facts.BuildCheckups(tx, s.asOf, args.Industry)
		if err != nil {
			return err
		}
		s.is(t, "rows", bodies(t, rows))
		saved, err := facts.RecordSignals(tx, s.asOf, rows)
		if err != nil {
			return err
		}
		s.is(t, "saved", signalRows(saved))
		filled, err := facts.FillReturns(tx, s.asOf)
		if err != nil {
			return err
		}
		s.is(t, "filled", filled)
		again, err := facts.BuildCheckups(tx, s.asOf, args.Industry)
		if err != nil {
			return err
		}
		s.is(t, "again", bodies(t, again))
		s.is(t, "signals", signalRows(allSignals(t, tx)))
		// a second pass on the same day stores nothing twice and scores nothing twice
		second, err := facts.RecordSignals(tx, s.asOf, rows)
		if err != nil {
			return err
		}
		s.is(t, "saved", signalRows(second))
		if n, err := facts.FillReturns(tx, s.asOf); err != nil || n != 0 {
			t.Errorf("returns filled twice: %d %v", n, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// One failing stock leaves its own row or none, and the transaction stays usable for the others
// (test_a_stock_that_raises_…, test_background_error_keeps_signals, test_one_failing_stock_…).
func TestCheckupsIsolateFailures(t *testing.T) {
	s := loadScenario(t, "checkups.mixed")
	exec := func(conn *gorm.DB, sql string) {
		t.Helper()
		if err := conn.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	// AAAA's earnings history now has a row that cannot be read (its latest answer still can), and storing BREK's
	// signal fails inside the database
	exec(s.conn, "ALTER TABLE earnings_dates ALTER COLUMN status DROP NOT NULL")
	exec(s.conn, "UPDATE earnings_dates SET status = NULL WHERE ticker = 'AAAA' AND earnings_date < '2026-11-04'")
	exec(s.conn, "ALTER TABLE v3_signals ADD CONSTRAINT no_brek CHECK (ticker <> 'BREK')")
	err := s.conn.Transaction(func(tx *gorm.DB) error {
		rows, err := facts.BuildCheckups(tx, s.asOf, nil)
		if err != nil {
			return err
		}
		first := rows[0]
		if first.Ticker != "AAAA" || first.Status != "ok" || len(first.Signals) != 1 {
			t.Errorf("AAAA: %+v", first)
		}
		if first.Background.Earnings.NextDate != nil || first.Background.Industry.Group == nil ||
			first.Reasons[len(first.Reasons)-1] != "背景数据读取失败（财报），背景从略" {
			t.Errorf("only the failing part degrades: %+v %v", first.Background, first.Reasons)
		}
		saved, err := facts.RecordSignals(tx, s.asOf, rows)
		if err != nil {
			return err
		}
		var tickers []string
		for _, signal := range saved {
			tickers = append(tickers, signal.Ticker)
		}
		// a failing background does not lose the signal; the stock that cannot be written loses only its own
		if !slices.Contains(tickers, "AAAA") || slices.Contains(tickers, "BREK") || !slices.Contains(tickers, "WEAK") {
			t.Errorf("recorded: %v", tickers)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSignalParamsTakeConfigOverrides(t *testing.T) {
	s := loadScenario(t, "checkups.mixed")
	cfg := s.asOf.Config
	cfg.V3.Signals = map[string]any{"swing_k": json.Number("4"), "breakout_volume_ratio": json.Number("2")}
	params, err := facts.SignalParams(cfg)
	if err != nil || params.SwingK != 4 || params.BreakoutVolumeRatio.String() != "2" || params.NoRepeatSessions != 10 {
		t.Errorf("%+v %v", params, err)
	}
}
