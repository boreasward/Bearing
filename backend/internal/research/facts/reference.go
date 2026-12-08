package facts

// The historical reference of a pending plan in the brief's shape. Which run may be shown and which numbers it gives
// is research/reference's.

import (
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/research/facts/brief"
	"github.com/boreasward/Bearing/backend/internal/research/model"
	"github.com/boreasward/Bearing/backend/internal/research/reference"
)

// runState is the newest finished run and whether it may be shown: "ok", "stale_params" or "no_run".
type runState struct {
	run   *reference.Run
	state string
}

func visibleRun(conn *gorm.DB, asOf AsOf) (runState, error) {
	run, state, err := reference.VisibleRun(conn, asOf.Config)
	return runState{run: run, state: state}, err
}

// noReference is the reference of a line that has no numbers.
func noReference() *brief.Reference {
	return &brief.Reference{Status: "no_run", Note: reference.Note("no_run"), Others: []brief.ReferenceOther{}}
}

func nonEmpty(s *string) *string {
	if s == nil || *s == "" {
		return nil
	}
	return s
}

// briefReference keeps what the brief writes of a reference.
func briefReference(r reference.Reference) *brief.Reference {
	out := &brief.Reference{Status: r.Status, Note: r.Note, Kind: r.Kind, KindText: r.KindText, Level: r.Level,
		LevelText: r.LevelText, Optimistic: r.Optimistic, Others: []brief.ReferenceOther{}}
	if r.Run != nil {
		through := r.Run.Through.String()
		out.Run = &brief.ReferenceRun{ID: r.Run.ID, Through: &through, Stale: r.Run.Stale}
	}
	if s := r.Stats; s != nil {
		signals, filled := s.Signals, s.Filled
		out.Stats = &brief.ReferenceStats{Signals: &signals, Filled: &filled, WinRate: nonEmpty(&s.WinRate),
			AvgR: nonEmpty(&s.AvgR)}
	}
	if c := r.Control; c != nil {
		level, filled := c.LevelText, c.Filled
		out.Control = &brief.ReferenceControl{LevelText: &level, Filled: &filled, AvgR: c.AvgR, Ret20: c.Ret20,
			EdgeR: c.EdgeR, EdgeRet20: c.EdgeRet20}
	}
	for _, o := range r.Others {
		out.Others = append(out.Others, brief.ReferenceOther{Kind: o.Kind, KindText: o.KindText, Level: o.Level,
			LevelText: o.LevelText, Signals: o.Signals, AvgR: o.AvgR})
	}
	return out
}

// planReference is the reference shown on a plan's brief line: its signal kinds, the market label of the day it was
// saved and the stock's industry.
func planReference(conn *gorm.DB, plan model.Plan, kinds []string, asOf AsOf, found runState) (*brief.Reference, error) {
	out, err := reference.ForPlan(conn, asOf.Config, asOf.Cutoff, found.run, found.state, plan.Ticker,
		basis.DateOf(plan.Session), kinds)
	if err != nil {
		return nil, err
	}
	return briefReference(out), nil
}
