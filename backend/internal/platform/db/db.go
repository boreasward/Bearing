// Package db holds the gorm connection and the migration runner. The schema is defined only by the SQL files in the
// repository's migrations/ directory; gorm never creates or changes tables.
package db

import (
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Open connects to url. gorm's own logging is off: callers report errors.
func Open(url string) (*gorm.DB, error) {
	return gorm.Open(postgres.Open(url), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
}
