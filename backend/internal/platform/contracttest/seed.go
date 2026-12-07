package contracttest

import (
	"os"
	"path/filepath"
	"testing"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
)

// EmptyDB is a throwaway schema with every migration applied and no rows (the database of contracts/http/empty/). The
// test is skipped when no disposable database is configured.
func EmptyDB(t *testing.T) *gorm.DB {
	t.Helper()
	conn, _ := dbtest.Schema(t)
	if _, err := db.Migrate(conn, filepath.Join(Root(t), "migrations"), false); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return conn
}

// SeededDB is EmptyDB plus contracts/http/seed.sql: the database the HTTP snapshots were taken on.
func SeededDB(t *testing.T) *gorm.DB {
	t.Helper()
	conn := EmptyDB(t)
	script, err := os.ReadFile(filepath.Join(Root(t), "contracts", "http", "seed.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Exec(string(script)).Error; err != nil {
		t.Fatalf("run seed.sql: %v", err)
	}
	return conn
}
