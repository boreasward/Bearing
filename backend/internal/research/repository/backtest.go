package repository

// The backtest storage (migration 041). The bars live in their own table and are replaced a ticker at a time;
// price_bars is never touched. Only a run that finished done is visible. In the levels and sells JSONB prices and
// dates are strings.

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/backtest"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/research/model"
)

const tradeColumns = `"ticker", "session", "control", "kinds", "close", "atr", "levels", "status", "reason", ` +
	`"fill_session", "fill_price", "sells", "exit_session", "exit_reason", "sessions_held", "stage", "r_gross", ` +
	`"r_net", "ret5", "ret10", "ret20", "regime", "industry", "industry_tier", "atr_pct", "off_high", "trend"`

// BacktestBar is one bar of the backtest's own history, with the digits the source gave.
type BacktestBar struct {
	Date                             time.Time
	Open, High, Low, Close, AdjClose decimal.Decimal
	Volume                           int64
}

// BacktestTablesReady reports whether the three tables exist (migration 041 ran).
func BacktestTablesReady(conn *gorm.DB) (bool, error) {
	var ready bool
	err := conn.Raw("SELECT to_regclass('v3_backtest_bars') IS NOT NULL AND to_regclass('v3_backtest_runs') IS NOT NULL " +
		"AND to_regclass('v3_backtest_trades') IS NOT NULL").Row().Scan(&ready)
	return ready, err
}

// ReplaceBars swaps one ticker's bars; empty rows are an error and delete nothing.
func ReplaceBars(conn *gorm.DB, ticker string, rows []BacktestBar, fetchedAt time.Time) error {
	if len(rows) == 0 {
		return fmt.Errorf("no bars to store for %s; the stored bars are kept", ticker)
	}
	return conn.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("DELETE FROM v3_backtest_bars WHERE ticker = ?", ticker).Error; err != nil {
			return err
		}
		for len(rows) > 0 {
			batch := rows[:min(len(rows), 500)]
			rows = rows[len(batch):]
			marks := strings.TrimSuffix(strings.Repeat("(?, ?, ?, ?, ?, ?, ?, ?, ?), ", len(batch)), ", ")
			args := make([]any, 0, 9*len(batch))
			for _, r := range batch {
				args = append(args, ticker, r.Date, numeric(r.Open), numeric(r.High), numeric(r.Low), numeric(r.Close),
					numeric(r.AdjClose), r.Volume, fetchedAt)
			}
			if err := tx.Exec("INSERT INTO v3_backtest_bars (ticker, price_date, open, high, low, close, adj_close, volume, "+
				"fetched_at) VALUES "+marks, args...).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// BacktestBars are one ticker's stored bars, oldest first.
func BacktestBars(conn *gorm.DB, ticker string) ([]BacktestBar, error) {
	return all(conn, func(rows scanner) (BacktestBar, error) {
		var b BacktestBar
		err := rows.Scan(&b.Date, &b.Open, &b.High, &b.Low, &b.Close, &b.AdjClose, &b.Volume)
		return b, err
	}, "SELECT price_date, open, high, low, close, adj_close, volume FROM v3_backtest_bars WHERE ticker = ? "+
		"ORDER BY price_date", ticker)
}

// BacktestTickers are the tickers that have bars, with when they were fetched.
func BacktestTickers(conn *gorm.DB) (map[string]time.Time, error) {
	out := map[string]time.Time{}
	_, err := all(conn, func(rows scanner) (struct{}, error) {
		var ticker string
		var fetched time.Time
		err := rows.Scan(&ticker, &fetched)
		out[ticker] = fetched
		return struct{}{}, err
	}, "SELECT ticker, max(fetched_at) FROM v3_backtest_bars GROUP BY ticker")
	return out, err
}

// StartBacktestRun opens a running run.
func StartBacktestRun(conn *gorm.DB, params any) (int64, error) {
	text, err := planJSON(params)
	if err != nil {
		return 0, err
	}
	var id int64
	err = conn.Raw("INSERT INTO v3_backtest_runs (status, params) VALUES ('running', ?::jsonb) RETURNING id", text).
		Row().Scan(&id)
	return id, err
}

// AddTrades stores trade rows (signals and controls) under a run.
func AddTrades(conn *gorm.DB, runID int64, rows []backtest.TradeRow) (int, error) {
	marks := strings.TrimSuffix(strings.Repeat("?, ", 28), ", ")
	for _, row := range rows {
		// json.Marshal writes prices as str(Decimal) and sessions as dates, which is what the repository stores
		levels, err := json.Marshal(row.Levels)
		if err != nil {
			return 0, err
		}
		sells := row.Sells
		if sells == nil {
			sells = []backtest.SellRow{}
		}
		sold, err := json.Marshal(sells)
		if err != nil {
			return 0, err
		}
		err = conn.Exec("INSERT INTO v3_backtest_trades (run_id, "+tradeColumns+") VALUES ("+marks+")",
			runID, row.Ticker, row.Session.T(), row.Control, append(textArray{}, row.Kinds...), numeric(row.Close.D()),
			numeric(row.ATR.D()), string(levels), row.Status, row.Reason, dayOf(row.FillSession), decOf(row.FillPrice),
			string(sold), dayOf(row.ExitSession), row.ExitReason, row.SessionsHeld, row.Stage, decOf(row.RGross),
			decOf(row.RNet), decOf(row.Ret5), decOf(row.Ret10), decOf(row.Ret20), row.Regime, row.Industry,
			row.IndustryTier, numeric(row.ATRPct.D()), numeric(row.OffHigh.D()), row.Trend).Error
		if err != nil {
			return 0, err
		}
	}
	return len(rows), nil
}

func dayOf(d *indicators.Date) any {
	if d == nil {
		return nil
	}
	return d.T()
}

func decOf(d *indicators.Dec) any {
	if d == nil {
		return nil
	}
	return numeric(d.D())
}

// FinishBacktestRun ends a running run as done or failed; a failed one has no summary and no through.
func FinishBacktestRun(conn *gorm.DB, runID int64, status string, through *time.Time, summary, report any) error {
	if status != "done" && status != "failed" {
		return fmt.Errorf("a run ends as done or failed, not %q", status)
	}
	var summarised any
	if summary != nil {
		text, err := planJSON(summary)
		if err != nil {
			return err
		}
		summarised = text
	}
	reported, err := objectJSON(report)
	if err != nil {
		return err
	}
	result := conn.Exec("UPDATE v3_backtest_runs SET status = ?, through = ?, summary = ?::jsonb, report = ?::jsonb, "+
		"finished_at = now() WHERE id = ? AND status = 'running'", status, through, summarised, reported, runID)
	if result.Error == nil && result.RowsAffected != 1 {
		return fmt.Errorf("backtest run %d is not a running run", runID)
	}
	return result.Error
}

// LatestDoneRun is the newest run that finished done, or nil.
func LatestDoneRun(conn *gorm.DB) (*model.BacktestRun, error) {
	return one(conn, func(rows scanner) (model.BacktestRun, error) {
		var r model.BacktestRun
		var params, summary, report []byte
		err := rows.Scan(&r.ID, &r.Through, &params, &summary, &report, &r.FinishedAt)
		r.Params, r.Summary, r.Report = raw(params), raw(summary), raw(report)
		return r, err
	}, "SELECT id, through, params, summary, report, finished_at FROM v3_backtest_runs WHERE status = 'done' "+
		"ORDER BY id DESC LIMIT 1")
}

// TickerTrades are the ticker's signal trades of a run (controls left out), newest signal day first, and how many
// there are in all.
func TickerTrades(conn *gorm.DB, runID int64, ticker string, limit int) ([]backtest.TradeRow, int, error) {
	rows, err := all(conn, readTrade, "SELECT "+strings.Replace(tradeColumns, `"kinds"`, "array_to_json(kinds)", 1)+
		" FROM v3_backtest_trades WHERE run_id = ? AND ticker = ? AND NOT control ORDER BY session DESC, id LIMIT ?",
		runID, ticker, limit)
	if err != nil {
		return nil, 0, err
	}
	var total int
	err = conn.Raw("SELECT count(*) FROM v3_backtest_trades WHERE run_id = ? AND ticker = ? AND NOT control",
		runID, ticker).Row().Scan(&total)
	return rows, total, err
}

func readTrade(rows scanner) (backtest.TradeRow, error) {
	var t backtest.TradeRow
	var session time.Time
	var fillSession, exitSession *time.Time
	var kinds, levels, sells []byte
	var closing decimal.Decimal
	var atr, fillPrice, rGross, rNet, ret5, ret10, ret20, atrPct, offHigh *decimal.Decimal
	var stage *int
	var trend *string
	err := rows.Scan(&t.Ticker, &session, &t.Control, &kinds, &closing, &atr, &levels, &t.Status, &t.Reason, &fillSession,
		&fillPrice, &sells, &exitSession, &t.ExitReason, &t.SessionsHeld, &stage, &rGross, &rNet, &ret5, &ret10, &ret20,
		&t.Regime, &t.Industry, &t.IndustryTier, &atrPct, &offHigh, &trend)
	if err != nil {
		return t, err
	}
	t.Session, t.Close = indicators.Date(session), indicators.Dec(closing)
	// the columns allow NULL, but every row trade_row() writes has them
	for _, held := range []struct {
		from *decimal.Decimal
		to   *indicators.Dec
	}{{atr, &t.ATR}, {atrPct, &t.ATRPct}, {offHigh, &t.OffHigh}} {
		if held.from != nil {
			*held.to = indicators.Dec(*held.from)
		}
	}
	if stage != nil {
		t.Stage = *stage
	}
	if trend != nil {
		t.Trend = *trend
	}
	date := func(d *time.Time) *indicators.Date {
		if d == nil {
			return nil
		}
		out := indicators.Date(*d)
		return &out
	}
	t.FillSession, t.ExitSession = date(fillSession), date(exitSession)
	t.FillPrice, t.RGross, t.RNet = indicators.DecPtr(fillPrice), indicators.DecPtr(rGross), indicators.DecPtr(rNet)
	t.Ret5, t.Ret10, t.Ret20 = indicators.DecPtr(ret5), indicators.DecPtr(ret10), indicators.DecPtr(ret20)
	if err := json.Unmarshal(kinds, &t.Kinds); err != nil {
		return t, err
	}
	if levels != nil {
		if err := json.Unmarshal(levels, &t.Levels); err != nil {
			return t, err
		}
	}
	return t, json.Unmarshal(sells, &t.Sells)
}
