// Package db holds the gorm connection and the migration runner. The schema is defined only by the SQL files in the
// repository's backend/migrations/ directory; gorm never creates or changes tables.
package db

import (
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
)

// poolSize bounds the connections of one process: five processes share the database.
const poolSize = 8

// Open connects to url with a pool of at most poolSize connections, and makes the session's TimeZone the zone instants
// are written in (basis.UseZone). gorm's own logging is off: callers report errors.
func Open(url string) (*gorm.DB, error) {
	conn, err := gorm.Open(postgres.Open(Normalize(url)), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return nil, err
	}
	pool, err := conn.DB()
	if err != nil {
		return nil, err
	}
	pool.SetMaxOpenConns(poolSize)
	if err := Guard(conn); err != nil {
		_ = pool.Close()
		return nil, err
	}
	location, err := SessionZone(conn)
	if err != nil {
		_ = pool.Close()
		return nil, err
	}
	basis.UseZone(location)
	return conn, nil
}

// SessionZone is the TimeZone of the connection's session. A name Go does not know is UTC, as psycopg takes it.
func SessionZone(conn *gorm.DB) (*time.Location, error) {
	var name string
	if err := conn.Raw("SHOW TimeZone").Scan(&name).Error; err != nil {
		return nil, err
	}
	location, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC, nil
	}
	return location, nil
}
