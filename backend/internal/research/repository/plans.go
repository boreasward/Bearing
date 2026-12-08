package repository

// The plan line. The facts job reads it and — a temporary exception until phase 5 moves these writes behind the
// portfolio service (OWNERSHIP.md) — updates v3_plans and appends v3_plan_events when it reviews the plans.

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/research/model"
)

const (
	planColumns = "id, session, ticker, status, kind, origin, entry_type, entry_low, entry_high, stop, " +
		`target1, initial_stop, atr, "trailing", confirmed_stop_order, levels_source, ` +
		"max_hold_sessions, valid_from, valid_until, shares, sizing, warnings, thesis, " +
		"invalidation, counter, refs, agent_session, start_session, reviewed_through, " +
		"stop_hit_session, target_hit_session, sell_instruction, ended_session, end_reason, " +
		"outcome, research_id, sell_quantity, rotation_id, funded_by_rotation_id, stop_quantity_stale, " +
		"target2, target3, target_sources, stage, tranche_shares, signal_kinds, " +
		"created_at, updated_at"
	eventColumns = "id, plan_id, session, event, reason, before, after, source, refs, created_at"
)

// ActiveStatuses are the statuses of a plan still in force.
var ActiveStatuses = []string{"pending", "open"}

// updatable are the columns UpdatePlan may change, in plan_repo.py's order.
var updatable = []string{"status", "stop", "initial_stop", "entry_low", "entry_high", "target1", "atr", "trailing",
	"confirmed_stop_order", "start_session", "reviewed_through", "stop_hit_session", "target_hit_session",
	"sell_instruction", "ended_session", "end_reason", "outcome", "valid_from", "valid_until", "shares", "sizing",
	"warnings", "thesis", "invalidation", "max_hold_sessions", "levels_source", "sell_quantity", "rotation_id",
	"stop_quantity_stale", "target2", "target3", "target_sources", "stage", "tranche_shares", "signal_kinds"}

var jsonbColumns = []string{"sizing", "warnings", "outcome", "target_sources", "signal_kinds"}

func readPlan(rows scanner) (model.Plan, error) {
	var p model.Plan
	var sizing, warnings, refs, outcome, targets, kinds []byte
	err := rows.Scan(&p.ID, &p.Session, &p.Ticker, &p.Status, &p.Kind, &p.Origin, &p.EntryType, &p.EntryLow, &p.EntryHigh,
		&p.Stop, &p.Target1, &p.InitialStop, &p.ATR, &p.Trailing, &p.ConfirmedStopOrder, &p.LevelsSource,
		&p.MaxHoldSessions, &p.ValidFrom, &p.ValidUntil, &p.Shares, &sizing, &warnings, &p.Thesis, &p.Invalidation,
		&p.Counter, &refs, &p.AgentSession, &p.StartSession, &p.ReviewedThrough, &p.StopHitSession,
		&p.TargetHitSession, &p.SellInstruction, &p.EndedSession, &p.EndReason, &outcome, &p.ResearchID,
		&p.SellQuantity, &p.RotationID, &p.FundedByRotationID, &p.StopQuantityStale, &p.Target2, &p.Target3, &targets,
		&p.Stage, &p.TrancheShares, &kinds, &p.CreatedAt, &p.UpdatedAt)
	p.Sizing, p.Warnings, p.Refs, p.Outcome = raw(sizing), raw(warnings), raw(refs), raw(outcome)
	p.TargetSources, p.SignalKinds = raw(targets), raw(kinds)
	return p, err
}

// Plan is one plan by id, or nil.
func Plan(conn *gorm.DB, id int64) (*model.Plan, error) {
	return one(conn, readPlan, "SELECT "+planColumns+" FROM v3_plans WHERE id = ?", id)
}

// ActivePlan is the one valid plan (pending or open) of a ticker, or nil.
func ActivePlan(conn *gorm.DB, ticker string) (*model.Plan, error) {
	return one(conn, readPlan, "SELECT "+planColumns+" FROM v3_plans WHERE ticker = ? "+
		"AND status IN ('pending', 'open') ORDER BY id DESC LIMIT 1", ticker)
}

// PlansByStatus are the plans of the given statuses, newest first; a limit of 0 is no limit.
func PlansByStatus(conn *gorm.DB, statuses []string, limit int) ([]model.Plan, error) {
	bounded := ""
	if limit > 0 {
		bounded = fmt.Sprintf(" LIMIT %d", limit)
	}
	return all(conn, readPlan, "SELECT "+planColumns+" FROM v3_plans WHERE status = ANY(?::text[]) "+
		"ORDER BY created_at DESC, id DESC"+bounded, textArray(statuses))
}

// UpdatePlan changes the plan's current values; unknown columns are an error and updated_at always refreshes.
func UpdatePlan(conn *gorm.DB, id int64, fields map[string]any) (model.Plan, error) {
	var unknown []string
	for name := range fields {
		if !slices.Contains(updatable, name) {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		slices.Sort(unknown)
		return model.Plan{}, fmt.Errorf("v3_plans columns not updatable: %s", strings.Join(unknown, ", "))
	}
	var set []string
	var args []any
	for _, name := range updatable {
		value, given := fields[name]
		if !given {
			continue
		}
		column := name
		if name == "trailing" {
			column = `"trailing"` // a reserved word
		}
		if !slices.Contains(jsonbColumns, name) {
			set, args = append(set, column+" = ?"), append(args, param(value))
			continue
		}
		set = append(set, column+" = ?::jsonb")
		nullable := name == "target_sources" || name == "signal_kinds"
		if value == nil && nullable {
			args = append(args, nil) // SQL NULL, not the JSON null
			continue
		}
		encode := objectJSON
		if name == "warnings" {
			encode = listJSON
		}
		text, err := encode(value)
		if err != nil {
			return model.Plan{}, fmt.Errorf("v3_plans.%s: %w", name, err)
		}
		args = append(args, text)
	}
	set = append(set, "updated_at = clock_timestamp()")
	saved, err := one(conn, readPlan, "UPDATE v3_plans SET "+strings.Join(set, ", ")+" WHERE id = ? RETURNING "+planColumns,
		append(args, id)...)
	if err == nil && saved == nil {
		err = fmt.Errorf("no v3_plans row %d", id)
	}
	if err != nil {
		return model.Plan{}, err
	}
	return *saved, nil
}

func readEvent(rows scanner) (model.PlanEvent, error) {
	var e model.PlanEvent
	var before, after, refs []byte
	err := rows.Scan(&e.ID, &e.PlanID, &e.Session, &e.Event, &e.Reason, &before, &after, &e.Source, &refs, &e.CreatedAt)
	e.Before, e.After, e.Refs = raw(before), raw(after), raw(refs)
	return e, err
}

// InsertEvent appends one change record; a host rerun of the same (plan, session, event) returns nil.
func InsertEvent(conn *gorm.DB, event model.NewPlanEvent) (*model.PlanEvent, error) {
	before, err := objectJSON(event.Before)
	if err != nil {
		return nil, err
	}
	after, err := objectJSON(event.After)
	if err != nil {
		return nil, err
	}
	refs, err := listJSON(event.Refs)
	if err != nil {
		return nil, err
	}
	return one(conn, readEvent, "INSERT INTO v3_plan_events (plan_id, session, event, reason, before, after, source, refs) "+
		"VALUES (?, ?, ?, ?, ?::jsonb, ?::jsonb, ?, ?::jsonb) "+
		"ON CONFLICT (plan_id, session, event) WHERE source = 'host' DO NOTHING RETURNING "+eventColumns,
		event.PlanID, event.Session, event.Event, event.Reason, before, after, event.Source, refs)
}

// Events are one plan's change records in session order.
func Events(conn *gorm.DB, planID int64) ([]model.PlanEvent, error) {
	return all(conn, readEvent, "SELECT "+eventColumns+" FROM v3_plan_events WHERE plan_id = ? ORDER BY session, id", planID)
}

// EventsOn are the change records of one session.
func EventsOn(conn *gorm.DB, session time.Time) ([]model.PlanEvent, error) {
	return all(conn, readEvent, "SELECT "+eventColumns+" FROM v3_plan_events WHERE session = ? ORDER BY id", session)
}

// HoldingReviews are one session's reviews, by plan id.
func HoldingReviews(conn *gorm.DB, session time.Time) (map[int64]model.HoldingReview, error) {
	rows, err := all(conn, func(rows scanner) (model.HoldingReview, error) {
		var r model.HoldingReview
		err := rows.Scan(&r.ID, &r.PlanID, &r.Session, &r.Verdict, &r.Reasons, &r.Counter)
		return r, err
	}, "SELECT id, plan_id, session, verdict, reasons, counter FROM v3_holding_reviews WHERE session = ?", session)
	out := map[int64]model.HoldingReview{}
	for _, row := range rows {
		out[row.PlanID] = row
	}
	return out, err
}
