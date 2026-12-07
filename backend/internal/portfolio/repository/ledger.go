// Package repository holds the SQL of the portfolio service. Callers own the transaction.
package repository

import (
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/portfolio/model"
)

const (
	tradeSelect = "t.id, t.request_id, t.ticker, t.side, t.quantity, t.price, t.fee, t.executed_at, " +
		"t.plan_id, t.note, v.created_at AS voided_at, t.created_at"
	tradeVoidJoin  = " FROM v3_trades t LEFT JOIN v3_voids v ON v.kind = 'trade' AND v.target_id = t.id"
	cashFlowSelect = "c.id, c.request_id, c.kind, c.amount, c.effective_at, c.note, v.created_at AS voided_at, c.created_at"
	cashFlowJoin   = " FROM v3_cash_flows c LEFT JOIN v3_voids v ON v.kind = 'cash_flow' AND v.target_id = c.id"
	equityColumns  = "id, request_id, as_of, equity, note, created_at"
	voidColumns    = "id, request_id, kind, target_id, reason, created_at"
)

// all runs a query and returns its rows (never nil).
func all[T any](tx *gorm.DB, query string, args ...any) ([]T, error) {
	rows := []T{}
	if err := tx.Raw(query, args...).Scan(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// one returns the first row of a query, or nil.
func one[T any](tx *gorm.DB, query string, args ...any) (*T, error) {
	rows, err := all[T](tx, query, args...)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

// Trades lists trades oldest first; a ticker restricts them to it.
func Trades(tx *gorm.DB, ticker string) ([]model.Trade, error) {
	query := "SELECT " + tradeSelect + tradeVoidJoin
	var args []any
	if ticker != "" {
		query += " WHERE t.ticker = ?"
		args = append(args, ticker)
	}
	return all[model.Trade](tx, query+" ORDER BY t.executed_at, t.id", args...)
}

// RecentTrades lists the latest trades with their voids.
func RecentTrades(tx *gorm.DB, limit int) ([]model.RecentTrade, error) {
	return all[model.RecentTrade](tx,
		"SELECT "+tradeSelect+", v.id AS voided_by, v.reason AS void_reason"+tradeVoidJoin+" ORDER BY t.id DESC LIMIT ?", limit)
}

// CashFlows lists every cash flow, by effective time.
func CashFlows(tx *gorm.DB) ([]model.CashFlow, error) {
	return all[model.CashFlow](tx, "SELECT "+cashFlowSelect+cashFlowJoin+" ORDER BY c.effective_at, c.id")
}

// RecentCashFlows lists the latest cash flows with their voids.
func RecentCashFlows(tx *gorm.DB, limit int) ([]model.RecentCashFlow, error) {
	return all[model.RecentCashFlow](tx,
		"SELECT "+cashFlowSelect+", v.id AS voided_by, v.reason AS void_reason"+cashFlowJoin+" ORDER BY c.id DESC LIMIT ?", limit)
}

// LatestEquity is the newest account equity by as_of, then id.
func LatestEquity(tx *gorm.DB) (*model.Equity, error) {
	return one[model.Equity](tx, "SELECT "+equityColumns+" FROM v3_equity ORDER BY as_of DESC, id DESC LIMIT 1")
}

// RecentEquity lists the latest reconciliation rows.
func RecentEquity(tx *gorm.DB, limit int) ([]model.Equity, error) {
	return all[model.Equity](tx, "SELECT "+equityColumns+" FROM v3_equity ORDER BY id DESC LIMIT ?", limit)
}

// RecentVoids lists the latest voids.
func RecentVoids(tx *gorm.DB, limit int) ([]model.Void, error) {
	return all[model.Void](tx, "SELECT "+voidColumns+" FROM v3_voids ORDER BY id DESC LIMIT ?", limit)
}
