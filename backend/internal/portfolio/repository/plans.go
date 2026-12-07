package repository

import (
	"fmt"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/portfolio/model"
)

const planColumns = `id, session, ticker, status, kind, origin, entry_type, entry_low, entry_high, stop, ` +
	`target1, initial_stop, atr, "trailing", confirmed_stop_order, levels_source, ` +
	`max_hold_sessions, valid_from, valid_until, shares, sizing, warnings, thesis, ` +
	`invalidation, counter, refs, agent_session, start_session, reviewed_through, ` +
	`stop_hit_session, target_hit_session, sell_instruction, ended_session, end_reason, ` +
	`outcome, research_id, sell_quantity, rotation_id, funded_by_rotation_id, stop_quantity_stale, ` +
	`target2, target3, target_sources, stage, tranche_shares, signal_kinds, ` +
	`created_at, updated_at`

// PlansByStatus lists the plans of the given statuses, newest first; limit 0 means all.
func PlansByStatus(tx *gorm.DB, statuses []string, limit int) ([]model.Plan, error) {
	query := "SELECT " + planColumns + " FROM v3_plans WHERE status IN ? ORDER BY created_at DESC, id DESC"
	if limit > 0 {
		query += fmt.Sprintf(" LIMIT %d", limit)
	}
	return all[model.Plan](tx, query, statuses)
}

// Plan is the plan with the id, or nil.
func Plan(tx *gorm.DB, id int64) (*model.Plan, error) {
	return one[model.Plan](tx, "SELECT "+planColumns+" FROM v3_plans WHERE id = ?", id)
}

// Events lists one plan's change records in session order.
func Events(tx *gorm.DB, planID int64) ([]model.PlanEvent, error) {
	return all[model.PlanEvent](tx,
		"SELECT id, plan_id, session, event, reason, before, after, source, refs, created_at FROM v3_plan_events "+
			"WHERE plan_id = ? ORDER BY session, id", planID)
}
