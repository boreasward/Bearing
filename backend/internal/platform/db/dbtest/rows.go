package dbtest

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
)

// Migrated is Schema with the repository's backend/migrations applied.
func Migrated(t *testing.T) *gorm.DB {
	t.Helper()
	return MigratedBefore(t, "999")
}

// MigratedBefore is Schema with the migrations whose file name sorts before until: a database that stopped there.
func MigratedBefore(t *testing.T, until string) *gorm.DB {
	t.Helper()
	conn, _ := Schema(t)
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	err = fs.WalkDir(os.DirFS(cfg.MigrationsDir), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || path >= until {
			return err
		}
		data, err := os.ReadFile(filepath.Join(cfg.MigrationsDir, path))
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, path), data, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(conn, dir, true); err != nil {
		t.Fatal(err)
	}
	return conn
}

// LoadRows inserts rows given as the JSON text of whole rows, per table (what contracts/scenarios holds), and moves the
// id sequences past them.
func LoadRows(t *testing.T, conn *gorm.DB, rows map[string][]string) {
	t.Helper()
	// parents before the rows that point at them
	order := []string{"v3_runs", "v3_plans", "v3_trades", "v3_cash_flows", "v3_backtest_runs"}
	var tables []string
	for _, table := range order {
		if rows[table] != nil {
			tables = append(tables, table)
		}
	}
	for table := range rows {
		if !slices.Contains(order, table) {
			tables = append(tables, table)
		}
	}
	for _, table := range tables {
		for _, row := range rows[table] {
			insert := fmt.Sprintf("INSERT INTO %s SELECT * FROM json_populate_record(NULL::%s, $1::json)", table, table)
			if err := conn.Exec(insert, row).Error; err != nil {
				t.Fatalf("%s: %v\n%s", table, err, row)
			}
		}
		// the ids were given, so the sequence has to follow them
		var sequence *string
		err := conn.Raw("SELECT CASE WHEN EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = "+
			"current_schema() AND table_name = ? AND column_name = 'id' AND data_type IN ('bigint', 'integer')) "+
			"THEN pg_get_serial_sequence(?, 'id') END", table, table).Row().Scan(&sequence)
		if err != nil {
			t.Fatal(err)
		}
		if sequence != nil {
			if err := conn.Exec(fmt.Sprintf("SELECT setval('%s', (SELECT max(id) FROM %s))", *sequence, table)).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
}
