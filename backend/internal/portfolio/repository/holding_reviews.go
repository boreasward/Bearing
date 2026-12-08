package repository

import (
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/portfolio/model"
)

const reviewColumns = "id, plan_id, session, verdict, reasons, counter, refs, agent_session, created_at, updated_at"

// UpsertHoldingReview keeps one review per (plan, session): a rerun of the session overwrites it. Refs is JSON text.
func UpsertHoldingReview(tx *gorm.DB, r model.HoldingReview) (model.HoldingReview, error) {
	saved, err := one[model.HoldingReview](tx,
		"INSERT INTO v3_holding_reviews (plan_id, session, verdict, reasons, counter, refs, agent_session) "+
			"VALUES (?, ?, ?, ?, ?, ?::jsonb, ?) ON CONFLICT (plan_id, session) DO UPDATE SET verdict = EXCLUDED.verdict, "+
			"reasons = EXCLUDED.reasons, counter = EXCLUDED.counter, refs = EXCLUDED.refs, "+
			"agent_session = EXCLUDED.agent_session, updated_at = clock_timestamp() RETURNING "+reviewColumns,
		r.PlanID, r.Session, r.Verdict, r.Reasons, r.Counter, string(r.Refs), r.AgentSession)
	if err != nil {
		return model.HoldingReview{}, err
	}
	if saved == nil {
		return model.HoldingReview{}, gorm.ErrRecordNotFound
	}
	return *saved, nil
}
