package repository

import (
	"encoding/json"
	"strings"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
)

// Direct reads of the research tables the retrospect needs (see OWNERSHIP.md).

// WatchIndustries is facts.checkups.watch_industries: ticker to industry of every watchlist row that has one.
func WatchIndustries(tx *gorm.DB) (map[string]string, error) {
	rows, err := all[struct{ Ticker, Industry string }](tx,
		"SELECT ticker, industry FROM watchlist_items WHERE industry IS NOT NULL AND btrim(industry) <> ''")
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, row := range rows {
		out[strings.ToUpper(row.Ticker)] = row.Industry
	}
	return out, nil
}

// Candidate is the screen row of a ticker.
type Candidate struct {
	TriggerRules json.RawMessage
	Industry     *string
}

// CandidateAt is facts_repo.candidate_at: the ticker's candidate row of the session with the highest id, or nil.
func CandidateAt(tx *gorm.DB, session basis.Date, ticker string) (*Candidate, error) {
	return one[Candidate](tx,
		"SELECT trigger_rules, industry FROM v3_candidates WHERE session = ? AND ticker = ? ORDER BY id DESC LIMIT 1",
		session, ticker)
}

// Signal is a recorded signal with what became of it.
type Signal struct {
	Kind    string
	Outcome *string
}

// SignalsOn is the signals of one session.
func SignalsOn(tx *gorm.DB, session basis.Date) ([]Signal, error) {
	return all[Signal](tx, "SELECT kind, outcome FROM v3_signals WHERE session = ? ORDER BY ticker, kind", session)
}
