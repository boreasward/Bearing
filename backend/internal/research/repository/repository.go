// Package repository is the research service's database access: the SQL of facts/repo.py, checkup_repo.py,
// plan_repo.py and backtest_repo.py that the facts job and the backtest need, and the reads of data/repo.py with the
// same SQL. Callers own the transaction.
package repository

import (
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"strings"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/domain/pyjson"
)

// planJSON is core/dbutil's _plan_json: canonical JSON with decimals and dates as strings.
func planJSON(value any) (string, error) { return pyjson.Dumps(value) }

// objectJSON and listJSON are _plan_json(value or {}) and _plan_json(value or []).
func objectJSON(value any) (string, error) { return jsonOr(value, "{}") }

func listJSON(value any) (string, error) { return jsonOr(value, "[]") }

func jsonOr(value any, empty string) (string, error) {
	if value == nil {
		return empty, nil
	}
	text, err := planJSON(value)
	if err == nil && text == "null" {
		text = empty
	}
	return text, err
}

// numeric passes a decimal with its scale, as psycopg does: decimal's own Value drops trailing zeros, and the
// unconstrained NUMERIC columns keep what they are given.
func numeric(d decimal.Decimal) string { return indicators.Text(d) }

func numericPtr(d *decimal.Decimal) any {
	if d == nil {
		return nil
	}
	return numeric(*d)
}

// param is numeric for a value of any type.
func param(value any) any {
	switch v := value.(type) {
	case decimal.Decimal:
		return numeric(v)
	case *decimal.Decimal:
		return numericPtr(v)
	}
	return value
}

// raw copies a scanned jsonb column; SQL NULL stays nil.
func raw(data []byte) json.RawMessage {
	if data == nil {
		return nil
	}
	return json.RawMessage(append([]byte(nil), data...))
}

// textArray passes a Go slice as a Postgres array literal; gorm would otherwise expand a slice into several
// placeholders.
type textArray []string

func (a textArray) Value() (driver.Value, error) {
	quoted := make([]string, len(a))
	escape := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	for i, item := range a {
		quoted[i] = `"` + escape.Replace(item) + `"`
	}
	return "{" + strings.Join(quoted, ",") + "}", nil
}

// each runs scan for every row of the query.
func each(conn *gorm.DB, scan func(*sql.Rows) error, query string, args ...any) error {
	rows, err := conn.Raw(query, args...).Rows()
	if err != nil {
		return err
	}
	defer rows.Close() //nolint:errcheck // rows.Err reports what matters
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

type scanner interface{ Scan(...any) error }

// all reads every row of the query with one row reader.
func all[T any](conn *gorm.DB, read func(scanner) (T, error), query string, args ...any) ([]T, error) {
	var out []T
	err := each(conn, func(rows *sql.Rows) error {
		item, err := read(rows)
		if err != nil {
			return err
		}
		out = append(out, item)
		return nil
	}, query, args...)
	return out, err
}

// one is the first row of the query, or nil.
func one[T any](conn *gorm.DB, read func(scanner) (T, error), query string, args ...any) (*T, error) {
	items, err := all(conn, read, query, args...)
	if err != nil || len(items) == 0 {
		return nil, err
	}
	return &items[0], nil
}
