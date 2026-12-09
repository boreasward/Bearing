package repository

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/signals"
	"github.com/boreasward/Bearing/backend/internal/research/model"
)

const (
	checkupColumns = "id, run_id, session, ticker, role, status, trend, body, created_at"
	signalColumns  = "id, ticker, session, kind, close, stop, outcome, outcome_reason, plan_id, ret5, ret10, ret20, created_at"
)

// horizonColumns are the days after a signal that get a scored return.
var horizonColumns = map[int]string{5: "ret5", 10: "ret10", 20: "ret20"}

// NewCheckup is one check-up to store; a zero Session is read from the body's "session".
type NewCheckup struct {
	Session time.Time
	Ticker  string
	Role    string
	Status  string
	Trend   string
	Body    any
}

// InsertCheckups stores one run's check-ups; a (run_id, ticker) already there is left as it was. It returns the rows
// added.
func InsertCheckups(conn *gorm.DB, runID string, rows []NewCheckup) (int, error) {
	added := 0
	for _, row := range rows {
		body, err := planJSON(row.Body)
		if err != nil {
			return added, fmt.Errorf("v3_checkups %s: %w", row.Ticker, err)
		}
		var session any = row.Session
		if row.Session.IsZero() {
			var held struct {
				Session string `json:"session"`
			}
			if err := json.Unmarshal([]byte(body), &held); err != nil {
				return added, err
			}
			session = held.Session
		}
		result := conn.Exec("INSERT INTO v3_checkups (run_id, session, ticker, role, status, trend, body) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?::jsonb) ON CONFLICT (run_id, ticker) DO NOTHING",
			runID, session, row.Ticker, row.Role, row.Status, row.Trend, body)
		if result.Error != nil {
			return added, result.Error
		}
		added += int(result.RowsAffected)
	}
	return added, nil
}

// Checkups are every check-up of one run, by ticker.
func Checkups(conn *gorm.DB, runID string) ([]model.Checkup, error) {
	return all(conn, func(rows scanner) (model.Checkup, error) {
		var c model.Checkup
		var body []byte
		err := rows.Scan(&c.ID, &c.RunID, &c.Session, &c.Ticker, &c.Role, &c.Status, &c.Trend, &body, &c.CreatedAt)
		c.Body = raw(body)
		return c, err
	}, "SELECT "+checkupColumns+" FROM v3_checkups WHERE run_id = ? ORDER BY ticker", runID)
}

func readSignal(rows scanner) (model.Signal, error) {
	var s model.Signal
	err := rows.Scan(&s.ID, &s.Ticker, &s.Session, &s.Kind, &s.Close, &s.Stop, &s.Outcome, &s.OutcomeReason, &s.PlanID,
		&s.Ret5, &s.Ret10, &s.Ret20, &s.CreatedAt)
	return s, err
}

// InsertSignals records signals; one already there for (ticker, session, kind) is not touched. It returns every signal
// row of those tickers on those sessions (old and new), by session, ticker and kind.
func InsertSignals(conn *gorm.DB, rows []model.Signal) ([]model.Signal, error) {
	var keys []string // "session ticker", for the distinct pairs
	for _, row := range rows {
		err := conn.Exec("INSERT INTO v3_signals (ticker, session, kind, close, stop, outcome, outcome_reason, plan_id) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (ticker, session, kind) DO NOTHING",
			row.Ticker, row.Session, row.Kind, numeric(row.Close), numericPtr(row.Stop), row.Outcome, row.OutcomeReason,
			row.PlanID).Error
		if err != nil {
			return nil, err
		}
		keys = append(keys, row.Session.Format(time.DateOnly)+" "+row.Ticker)
	}
	if len(keys) == 0 {
		return nil, nil
	}
	slices.Sort(keys)
	var tickers, sessions textArray
	for _, key := range slices.Compact(keys) {
		session, ticker, _ := strings.Cut(key, " ")
		tickers, sessions = append(tickers, ticker), append(sessions, session)
	}
	return all(conn, readSignal, "SELECT "+signalColumns+" FROM v3_signals WHERE (ticker, session) IN "+
		"(SELECT * FROM unnest(?::text[], ?::date[])) ORDER BY session, ticker, kind", tickers, sessions)
}

// SignalsOn are the signals of one session, by ticker and kind.
func SignalsOn(conn *gorm.DB, session time.Time) ([]model.Signal, error) {
	return all(conn, readSignal, "SELECT "+signalColumns+" FROM v3_signals WHERE session = ? ORDER BY ticker, kind", session)
}

// PendingReturns are the signals that still lack one of the 5, 10 or 20 day returns, oldest first.
func PendingReturns(conn *gorm.DB) ([]model.Signal, error) {
	return all(conn, readSignal, "SELECT "+signalColumns+" FROM v3_signals "+
		"WHERE ret5 IS NULL OR ret10 IS NULL OR ret20 IS NULL ORDER BY session, id")
}

// SetReturn fills one return, `horizon` days after the signal; a return already there is not overwritten.
func SetReturn(conn *gorm.DB, signalID int64, horizon int, value decimal.Decimal) error {
	column, known := horizonColumns[horizon]
	if !known {
		return fmt.Errorf("horizon must be one of [5, 10, 20], got %d", horizon)
	}
	return conn.Exec("UPDATE v3_signals SET "+column+" = ? WHERE id = ? AND "+column+" IS NULL", numeric(value), signalID).Error
}

// SignalStats counts, per signal kind and horizon, the signals, those with a return, the wins and the mean.
func SignalStats(conn *gorm.DB) ([]model.SignalStat, error) {
	var out []model.SignalStat
	for _, horizon := range []int{5, 10, 20} {
		column := horizonColumns[horizon]
		rows, err := all(conn, func(rows scanner) (model.SignalStat, error) {
			var s model.SignalStat
			err := rows.Scan(&s.Kind, &s.Horizon, &s.Count, &s.N, &s.Wins, &s.Mean)
			return s, err
		}, "SELECT kind, "+strconv.Itoa(horizon)+" AS horizon, count(*), count("+column+"), "+
			"count(*) FILTER (WHERE "+column+" > 0), avg("+column+") FROM v3_signals GROUP BY kind")
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
	}
	slices.SortFunc(out, func(a, b model.SignalStat) int {
		if c := strings.Compare(a.Kind, b.Kind); c != 0 {
			return c
		}
		return a.Horizon - b.Horizon
	})
	return out, nil
}

// CloseUnprocessed marks the day's buy signals that nothing settled as unprocessed (a day without a model, or one the
// session did not get through) and returns how many.
func CloseUnprocessed(conn *gorm.DB, session time.Time) (int64, error) {
	updated := conn.Exec("UPDATE v3_signals SET outcome = 'unprocessed' "+
		"WHERE session = ? AND kind = ANY(?::text[]) AND outcome IS NULL", session, textArray(signals.BuyKinds))
	if updated.Error != nil {
		return 0, fmt.Errorf("v3_signals: %w", updated.Error)
	}
	return updated.RowsAffected, nil
}
