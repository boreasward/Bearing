// Package model holds the rows the daily job reads and writes. Nothing here is migrated from Go: backend/migrations/ is the
// only source of the schema.
package model

import "time"

// Brief is what the job needs back of a v3_briefs row: which pushes have gone out.
type Brief struct {
	ID             int64
	Session        time.Time
	Status         string
	PushedErrorAt  *time.Time
	PushedFinalAt  *time.Time
	PushedWeeklyAt *time.Time
}

// Setting is a v3_settings row.
type Setting struct{ Key, Value string }

// Spec is the model selected on the settings page.
type Spec struct{ Runtime, Provider, Model string }
