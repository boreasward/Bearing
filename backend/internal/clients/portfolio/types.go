// Package portfolio is how other services read the portfolio service: the interface and its HTTP implementation. The
// wire format is that of the internal endpoints (the same serialisation as the public API).
package portfolio

import (
	"encoding/json"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
)

// PlanRef is an active plan as the watch pages need it.
type PlanRef struct {
	ID     int64  `json:"id"`
	Ticker string `json:"ticker"`
	Status string `json:"status"`
	Thesis string `json:"thesis"`
}

// Action is the next-session action of one holding (facts.view.actions_by_ticker, 继续持有 included).
type Action struct {
	Kind          string  `json:"kind"`
	Text          string  `json:"text"`
	Stop          *string `json:"stop"`
	Reason        *string `json:"reason"`
	SellQuantity  *string `json:"sell_quantity"`
	StaleQuantity bool    `json:"stale_quantity"`
}

// PlanContext is the active plans (plans_by_status(("pending", "open")), newest first) and the actions by ticker.
type PlanContext struct {
	Plans   []PlanRef         `json:"plans"`
	Actions map[string]Action `json:"actions"`
}

// Plan is the part of a plan row other services read.
type Plan struct {
	ID          int64           `json:"id"`
	Session     basis.Date      `json:"session"`
	Ticker      string          `json:"ticker"`
	Status      string          `json:"status"`
	SignalKinds json.RawMessage `json:"signal_kinds"`
}
