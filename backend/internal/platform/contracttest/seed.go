package contracttest

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
)

// EmptyDB is a throwaway schema with every migration applied and no rows (the database of contracts/http/empty/). The
// test is skipped when no disposable database is configured.
func EmptyDB(t *testing.T) *gorm.DB {
	t.Helper()
	conn, _ := dbtest.Schema(t)
	if _, err := db.Migrate(conn, filepath.Join(Root(t), "backend", "migrations"), false); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return conn
}

// SeededDB is EmptyDB plus contracts/http/seed.sql: the database the HTTP snapshots were taken on.
func SeededDB(t *testing.T) *gorm.DB {
	t.Helper()
	return seed(t, EmptyDB(t))
}

// MCPSeededDB is EmptyDB plus contracts/mcp/seed.sql: the database of the tool surface cases.
func MCPSeededDB(t *testing.T) *gorm.DB {
	t.Helper()
	return run(t, EmptyDB(t), "mcp")
}

// SeededDBIn is SeededDB on connections whose session TimeZone is zone, as a server configured that way would give.
// The zone the process writes instants in is UTC again when the test ends.
func SeededDBIn(t *testing.T, zone string) *gorm.DB {
	t.Helper()
	scoped, _ := dbtest.SchemaURL(t)
	parsed, err := url.Parse(scoped)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	query.Set("timezone", zone)
	parsed.RawQuery = query.Encode()
	conn, err := db.Open(parsed.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		basis.UseZone(time.UTC)
		if pool, err := conn.DB(); err == nil {
			_ = pool.Close()
		}
	})
	if _, err := db.Migrate(conn, filepath.Join(Root(t), "backend", "migrations"), false); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return seed(t, conn)
}

func seed(t *testing.T, conn *gorm.DB) *gorm.DB {
	t.Helper()
	return run(t, conn, "http")
}

func run(t *testing.T, conn *gorm.DB, dir string) *gorm.DB {
	t.Helper()
	script, err := os.ReadFile(filepath.Join(Root(t), "contracts", dir, "seed.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Exec(string(script)).Error; err != nil {
		t.Fatalf("run seed.sql: %v", err)
	}
	return conn
}
