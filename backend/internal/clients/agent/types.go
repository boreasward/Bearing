package agent

import "encoding/json"

// BriefResult is how a brief session ended (daily.session.run_brief_session).
type BriefResult struct {
	Attempts       int             `json:"attempts"`
	Complete       bool            `json:"complete"`
	Usage          map[string]int  `json:"usage"`
	ElapsedSeconds float64         `json:"elapsed_seconds"`
	Error          *string         `json:"error"`
	Agenda         json.RawMessage `json:"agenda"`
}
