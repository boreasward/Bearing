package repository

// The research rows save_plan needs: it reads the day's signals and verdict, and settles the signals it plans or
// refuses (a registered temporary write, see OWNERSHIP.md).

import (
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/signals"
)

// BuySignalTickers are the stocks with a buy signal recorded on the session, in (ticker, kind) order, repeats
// included.
func BuySignalTickers(tx *gorm.DB, session basis.Date) ([]string, error) {
	rows, err := all[struct{ Ticker string }](tx,
		"SELECT ticker FROM v3_signals WHERE session = ? AND kind IN ? ORDER BY ticker, kind", session, signals.BuyKinds)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(rows))
	for i, row := range rows {
		out[i] = row.Ticker
	}
	return out, nil
}

// HasBuySignal is checkup_repo.has_buy_signal.
func HasBuySignal(tx *gorm.DB, ticker string, session basis.Date) (bool, error) {
	row, err := one[struct{ Found int }](tx,
		"SELECT 1 AS found FROM v3_signals WHERE ticker = ? AND session = ? AND kind IN ? LIMIT 1",
		ticker, session, signals.BuyKinds)
	return row != nil, err
}

// SetSignalOutcome is checkup_repo.set_outcome: it settles the day's buy signals of one stock that are still open (no
// outcome, or unprocessed); "planned" also replaces vetoed and unknown.
func SetSignalOutcome(tx *gorm.DB, ticker string, session basis.Date, outcome, reason string, planID *int64) error {
	open := "outcome IS NULL OR outcome = 'unprocessed'"
	if outcome == "planned" {
		open += " OR outcome IN ('vetoed', 'unknown')"
	}
	return tx.Exec("UPDATE v3_signals SET outcome = ?, outcome_reason = ?, plan_id = ? "+
		"WHERE ticker = ? AND session = ? AND kind IN ? AND ("+open+")",
		outcome, reason, planID, ticker, session, signals.BuyKinds).Error
}

// VerdictOn is the agent's second look at a stock on the session ("" without one).
func VerdictOn(tx *gorm.DB, session basis.Date, ticker string) (string, error) {
	row, err := one[struct{ Verdict string }](tx,
		"SELECT verdict FROM v3_verdicts WHERE session = ? AND ticker = ?", session, ticker)
	if err != nil || row == nil {
		return "", err
	}
	return row.Verdict, nil
}
