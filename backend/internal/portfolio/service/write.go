package service

import (
	"encoding/json"
	"strings"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/pyjson"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/portfolio/model"
	"github.com/boreasward/Bearing/backend/internal/portfolio/repository"
)

// Preview is the answer to an unconfirmed write: the text the user confirms, nothing written.
type Preview struct {
	Write   bool   `json:"write"`
	Preview string `json:"preview"`
}

func preview(text string) (any, error) { return Preview{Preview: text}, nil }

// write runs a confirmed request in one transaction (env.write): any error leaves nothing behind.
func write(db *gorm.DB, work func(tx *gorm.DB) (any, error)) (out any, err error) {
	err = db.Transaction(func(tx *gorm.DB) (err error) {
		out, err = work(tx)
		return err
	})
	return out, err
}

// planText is format(value.normalize(), 'f'), the form Decimals have inside the plan tables' JSON.
func planText(d decimal.Decimal) string {
	text := basis.Fixed(basis.Fix(d))
	if strings.Contains(text, ".") {
		text = strings.TrimRight(strings.TrimRight(text, "0"), ".")
	}
	return text
}

// planJSON is the JSON text of a value whose decimals are already planText and whose dates are strings.
func planJSON(value any) (string, error) {
	// encoding/json would write U+FFFD for a surrogate Python fails to encode, so it is looked for first
	if text, err := pyjson.Dumps(value); err == nil {
		if err := pyapi.Encodable(text); err != nil {
			return "", err
		}
	}
	data, err := json.Marshal(value)
	return string(data), err
}

// object is a JSON object of a change record.
type object map[string]any

// newEvent is a change record the user caused with the request.
func newEvent(env Env, planID int64, event, reason string, before, after object, requestID string) (model.PlanEvent, error) {
	row := model.PlanEvent{PlanID: planID, Session: env.Session, Event: event, Reason: reason, Source: "user"}
	for _, part := range []struct {
		into  *json.RawMessage
		value any
	}{{&row.Before, before}, {&row.After, after}, {&row.Refs, []string{requestID}}} {
		text, err := planJSON(part.value)
		if err != nil {
			return row, err
		}
		*part.into = json.RawMessage(text)
	}
	return row, nil
}

func addEvent(tx *gorm.DB, env Env, planID int64, event, reason string, before, after object, requestID string) (*model.PlanEvent, error) {
	row, err := newEvent(env, planID, event, reason, before, after, requestID)
	if err != nil {
		return nil, err
	}
	return repository.InsertEvent(tx, row)
}

// PlanView is a plan row as the write endpoints answer it: without the retired columns.
type PlanView struct{ model.Plan }

// MarshalJSON drops validation.RETIRED_PLAN_KEYS.
func (v PlanView) MarshalJSON() ([]byte, error) {
	data, err := json.Marshal(v.Plan)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	for _, key := range []string{"rotation_id", "funded_by_rotation_id", "research_id", "max_hold_sessions"} {
		delete(fields, key)
	}
	return json.Marshal(fields)
}

func planViewOf(row *model.Plan) *PlanView {
	if row == nil {
		return nil
	}
	return &PlanView{*row}
}

// planIDOf is the plan_id the handler put into the body from the path.
func planIDOf(body pyapi.Object) (int64, error) {
	value, ok := pyapi.Int(body.Raw("plan_id"))
	if !ok {
		return 0, badArgument("plan_id 必须是整数")
	}
	if !value.IsInt64() {
		return 0, refused("unknown_plan")
	}
	return value.Int64(), nil
}
