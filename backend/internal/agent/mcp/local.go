package mcp

import (
	"context"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/agent/repository"
	"github.com/boreasward/Bearing/backend/internal/domain/pyjson"
)

const maxSummary = 300

// saveSummary is save_summary: the one-line summary of the session's brief, creating the brief as a draft if need be.
func (d *Dispatcher) saveSummary(ctx context.Context, env ToolEnv, text string) (any, error) {
	if n := pyjson.RuneCount(text); n < 1 || n > maxSummary {
		return nil, refuse("invalid_argument: text 需为 1–%d 字", maxSummary)
	}
	var row any
	err := d.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) (err error) {
		row, err = repository.SaveSummary(tx, env.Session, text)
		return err
	})
	return row, err
}
