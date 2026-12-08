package agent

import (
	"encoding/json"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
)

// Spec is the runtime, provider and model of a session (runtime.base.RuntimeSpec).
type Spec struct {
	Runtime  string `json:"runtime"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

// BriefRunRequest asks for the brief session of a trading session.
type BriefRunRequest struct {
	Session basis.Date `json:"session"`
	// Lease says that the caller holds pi.lock itself (runlock.Lease): the session runs under it.
	Lease string `json:"lease,omitempty"`
	// Spec is used instead of the settings page's selection; BudgetSeconds instead of the configured budget.
	Spec          *Spec `json:"spec,omitempty"`
	BudgetSeconds *int  `json:"budget_seconds,omitempty"`
}

// BriefResult is how a brief session ended (daily.session.run_brief_session).
type BriefResult struct {
	Attempts       int             `json:"attempts"`
	Complete       bool            `json:"complete"`
	Usage          map[string]int  `json:"usage"`
	ElapsedSeconds float64         `json:"elapsed_seconds"`
	Error          *string         `json:"error"`
	Agenda         json.RawMessage `json:"agenda"`
}
