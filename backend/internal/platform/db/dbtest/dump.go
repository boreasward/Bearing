package dbtest

import (
	"testing"

	"gorm.io/gorm"
)

// Dump runs each query, which returns one text column, with the session in UTC: what contracts/scenarios holds of the
// tables a step wrote.
func Dump(t *testing.T, conn *gorm.DB, queries map[string]string) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	err := conn.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL TIME ZONE 'UTC'").Error; err != nil {
			return err
		}
		for table, query := range queries {
			rows := []string{}
			if err := tx.Raw(query).Scan(&rows).Error; err != nil {
				return err
			}
			out[table] = rows
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// SameDump fails the test for every table whose rows differ from what Python wrote.
func SameDump(t *testing.T, step string, want, got map[string][]string) {
	t.Helper()
	for table, rows := range want {
		if len(rows) != len(got[table]) {
			t.Errorf("%s: %s: Python wrote %d rows, Go %d", step, table, len(rows), len(got[table]))
			continue
		}
		for i := range rows {
			if rows[i] != got[table][i] {
				t.Errorf("%s: %s row %d\n  Python %s\n  Go     %s", step, table, i, rows[i], got[table][i])
				break // the first differing row of a table is enough to find the cause
			}
		}
	}
}
