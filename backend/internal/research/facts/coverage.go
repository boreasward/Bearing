package facts

// What each fetch family got, what is missing and why. Rows of the same family (the daily pass and any backfill) add
// up, missing targets dedupe by target, and a whole-call failure is the '*' sentinel, never a target.

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/boreasward/Bearing/backend/internal/clients/marketdata"
	"github.com/boreasward/Bearing/backend/internal/research/facts/brief"
)

type fetchRow struct {
	Family      string          `json:"family"`
	Status      string          `json:"status"`
	TargetCount int             `json:"target_count"`
	OKCount     int             `json:"ok_count"`
	Failures    []brief.Missing `json:"failures"`
	Detail      struct {
		Reason  *string `json:"reason"`
		Targets []struct {
			Target string  `json:"target"`
			OK     bool    `json:"ok"`
			Latest *string `json:"latest"`
		} `json:"targets"`
	} `json:"detail"`
}

// Coverage merges a run's fetch rows. With a session, a bars target only counts when it got that session's bar.
func Coverage(rows []marketdata.FetchRun, session *time.Time) (brief.Coverage, error) {
	out := brief.Coverage{Families: map[string]*brief.Family{}, MissingBars: []string{}}
	for _, given := range rows {
		data, err := json.Marshal(given)
		if err != nil {
			return out, err
		}
		var row fetchRow
		if err := json.Unmarshal(data, &row); err != nil {
			return out, fmt.Errorf("fetch run: %w", err)
		}
		if session != nil && row.Family == "bars" {
			day := session.Format(time.DateOnly)
			for _, t := range row.Detail.Targets {
				if t.OK && t.Latest != nil && *t.Latest != "" && *t.Latest < day {
					reason := fmt.Sprintf("当天日线缺失（最新 %s）", *t.Latest)
					row.OKCount--
					row.Failures = append(row.Failures, brief.Missing{Target: t.Target, Reason: &reason})
				}
			}
		}
		family := out.Families[row.Family]
		if family == nil {
			family = &brief.Family{Missing: []brief.Missing{}}
			out.Families[row.Family] = family
		}
		family.Total += row.TargetCount
		family.OK += row.OKCount
		if family.Skipped == nil && row.Status == "skipped" {
			family.Skipped = row.Detail.Reason
		}
		for _, failure := range row.Failures {
			if !slices.ContainsFunc(family.Missing, func(m brief.Missing) bool { return m.Target == failure.Target }) {
				family.Missing = append(family.Missing, failure)
			}
		}
	}
	for _, family := range out.Families {
		slices.SortStableFunc(family.Missing, func(a, b brief.Missing) int { return cmp.Compare(a.Target, b.Target) })
	}
	if bars := out.Families["bars"]; bars != nil {
		for _, m := range bars.Missing {
			if m.Target != "*" {
				out.MissingBars = append(out.MissingBars, m.Target)
			}
		}
	}
	return out, nil
}
