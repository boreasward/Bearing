// Package repository holds the SQL of the agent service. The caller owns the transaction.
package repository

import "gorm.io/gorm"

// all runs a query and returns its rows (never nil).
func all[T any](tx *gorm.DB, query string, args ...any) ([]T, error) {
	rows := []T{}
	if err := tx.Raw(query, args...).Scan(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// one returns the first row of a query, or nil.
func one[T any](tx *gorm.DB, query string, args ...any) (*T, error) {
	rows, err := all[T](tx, query, args...)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}
