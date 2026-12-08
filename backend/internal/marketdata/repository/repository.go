// Package repository is the marketdata service's database access: the writes of data/repo.py, rule for rule, and the
// reads its adapters need. Callers own the transaction.
package repository

import (
	"database/sql"
	"database/sql/driver"
	"strings"
	"time"

	"gorm.io/gorm"
)

// textArray passes a Go slice as a Postgres array literal; gorm would otherwise expand a slice into several
// placeholders. A nil slice is NULL.
type textArray []string

func (a textArray) Value() (driver.Value, error) {
	if a == nil {
		return nil, nil
	}
	quoted := make([]string, len(a))
	escape := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	for i, item := range a {
		quoted[i] = `"` + escape.Replace(item) + `"`
	}
	return "{" + strings.Join(quoted, ",") + "}", nil
}

func upper(tickers []string) textArray {
	out := textArray{}
	for _, t := range tickers {
		out = append(out, strings.ToUpper(t))
	}
	return out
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

// latestTimes reads (key, latest) rows into a map.
func latestTimes(conn *gorm.DB, query string, args ...any) (map[string]time.Time, error) {
	out := map[string]time.Time{}
	err := each(conn, func(rows *sql.Rows) error {
		var key string
		var latest time.Time
		if err := rows.Scan(&key, &latest); err != nil {
			return err
		}
		out[key] = latest
		return nil
	}, query, args...)
	return out, err
}
