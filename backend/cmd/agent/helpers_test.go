package main

import (
	"database/sql"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/boreasward/Bearing/backend/internal/platform/db"
)

// openOn is a gorm handle of its own over an existing pool.
func openOn(t *testing.T, pool *sql.DB) *gorm.DB {
	t.Helper()
	conn, err := gorm.Open(postgres.New(postgres.Config{Conn: pool}), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Guard(conn); err != nil {
		t.Fatal(err)
	}
	return conn
}
