package repository

import (
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/research/model"
)

// VoidPending ends a plan that has not been entered: the status, the session and reason it ended with, and the change
// record. The two writes belong in the caller's transaction.
func VoidPending(conn *gorm.DB, planID int64, session time.Time, reason, source string, refs []string) error {
	if _, err := UpdatePlan(conn, planID, map[string]any{
		"status": "invalidated", "ended_session": session, "end_reason": reason,
	}); err != nil {
		return err
	}
	_, err := InsertEvent(conn, model.NewPlanEvent{
		PlanID: planID, Session: session, Event: "invalidated", Reason: reason,
		Before: map[string]any{"status": "pending"}, After: map[string]any{"status": "invalidated"},
		Source: source, Refs: refs,
	})
	return err
}
