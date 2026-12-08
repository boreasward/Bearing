package db_test

import (
	"net/url"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
)

func TestOpenLimitsPool(t *testing.T) {
	conn, _ := dbtest.Schema(t)
	pool, err := conn.DB()
	if err != nil {
		t.Fatal(err)
	}
	if got := pool.Stats().MaxOpenConnections; got != 8 {
		t.Errorf("MaxOpenConnections = %d, want 8", got)
	}
}

// Instants are written in the zone of the database session; the tests' own databases are in UTC.
func TestOpenTakesTheSessionTimeZone(t *testing.T) {
	scoped, _ := dbtest.SchemaURL(t)
	t.Cleanup(func() { basis.UseZone(time.UTC) })
	parsed, err := url.Parse(scoped)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	query.Set("timezone", "Asia/Shanghai")
	parsed.RawQuery = query.Encode()
	conn, err := db.Open(parsed.String())
	if err != nil {
		t.Fatal(err)
	}
	zone, err := db.SessionZone(conn)
	if err != nil || zone.String() != "Asia/Shanghai" {
		t.Fatalf("zone %v, %v", zone, err)
	}
	moment := basis.InstantOf(time.Date(2026, 11, 5, 3, 30, 0, 0, time.UTC))
	if got := moment.String(); got != "2026-11-05T11:30:00+08:00" {
		t.Errorf("instant = %s", got)
	}
}
