package view

import (
	"encoding/json"
	"errors"
	"slices"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
)

// shanghai has had no daylight saving since 1991.
var shanghai = time.FixedZone("Asia/Shanghai", 8*3600)

// NextRunAt is core.schedule.next_run_at: the first scheduled Beijing time strictly after now. weekdays are ISO (1 is
// Monday).
func NextRunAt(now time.Time, weekdays []int, hour, minute int) (time.Time, error) {
	local := now.In(shanghai)
	for offset := 0; offset < 8; offset++ {
		day := local.AddDate(0, 0, offset)
		candidate := time.Date(day.Year(), day.Month(), day.Day(), hour, minute, 0, 0, shanghai)
		weekday := int(candidate.Weekday())
		if weekday == 0 {
			weekday = 7
		}
		if slices.Contains(weekdays, weekday) && candidate.After(local) {
			return candidate, nil
		}
	}
	return time.Time{}, errors.New("weekdays must be a non-empty subset of 1..7")
}

// Schedule is when the daily job runs.
type Schedule struct {
	Weekdays []int  `json:"weekdays"`
	Hour     int    `json:"hour"`
	Minute   int    `json:"minute"`
	TZ       string `json:"tz"`
	NextAt   string `json:"next_at"`
}

// Weekly is the weekly part of a brief.
type Weekly struct {
	Present  bool           `json:"present"`
	PushedAt *basis.Instant `json:"pushed_at"`
}

// Brief is how the run's brief ended.
type Brief struct {
	Status         string          `json:"status"`
	Error          *string         `json:"error"`
	Runtime        *string         `json:"runtime"`
	Provider       *string         `json:"provider"`
	Model          *string         `json:"model"`
	Usage          json.RawMessage `json:"usage"`
	ElapsedSeconds *int            `json:"elapsed_seconds"`
	PushedFinalAt  *basis.Instant  `json:"pushed_final_at"`
	PushedErrorAt  *basis.Instant  `json:"pushed_error_at"`
	Unfinished     bool            `json:"unfinished"`
	Weekly         Weekly          `json:"weekly"`
}

// RunRow is one daily run with its brief.
type RunRow struct {
	Session    basis.Date     `json:"session"`
	Trigger    string         `json:"trigger"`
	Status     string         `json:"status"`
	Error      *string        `json:"error"`
	StartedAt  *basis.Instant `json:"started_at"`
	FinishedAt *basis.Instant `json:"finished_at"`
	Brief      *Brief         `json:"brief"`
}

// Runs is the body of GET /api/runs.
type Runs struct {
	Schedule Schedule `json:"schedule"`
	Runs     []RunRow `json:"runs"`
}

type runBriefRow struct {
	Session        basis.Date
	Trigger        string
	Status         string
	Error          *string
	StartedAt      *basis.Instant
	FinishedAt     *basis.Instant
	BriefSession   *basis.Date
	BriefStatus    *string
	BriefError     *string
	Runtime        *string
	Provider       *string
	Model          *string
	Usage          json.RawMessage
	ElapsedSeconds *int
	PushedFinalAt  *basis.Instant
	PushedErrorAt  *basis.Instant
	PushedWeeklyAt *basis.Instant
	WeeklyPresent  *bool
}

// RunsWithBriefs is facts_repo.runs_with_briefs as the run page shows it.
func RunsWithBriefs(tx *gorm.DB, limit int) ([]RunRow, error) {
	var rows []runBriefRow
	err := tx.Raw(`SELECT r.session, r.trigger, r.status, r.error, r.started_at, r.finished_at, b.session AS brief_session,
	  b.status AS brief_status, b.error AS brief_error, b.runtime, b.provider, b.model, b.usage, b.elapsed_seconds,
	  b.pushed_final_at, b.pushed_error_at, b.pushed_weekly_at, b.weekly_md IS NOT NULL AS weekly_present
	  FROM v3_runs r LEFT JOIN v3_briefs b ON b.session = r.session
	  ORDER BY r.session DESC, r.started_at DESC LIMIT ?`, limit).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := []RunRow{}
	for _, r := range rows {
		row := RunRow{Session: r.Session, Trigger: r.Trigger, Status: r.Status, Error: r.Error, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt}
		if r.BriefSession != nil {
			status := ""
			if r.BriefStatus != nil {
				status = *r.BriefStatus
			}
			row.Brief = &Brief{
				Status: status, Error: r.BriefError, Runtime: r.Runtime, Provider: r.Provider, Model: r.Model, Usage: r.Usage,
				ElapsedSeconds: r.ElapsedSeconds, PushedFinalAt: r.PushedFinalAt, PushedErrorAt: r.PushedErrorAt,
				Unfinished: status != "final",
				Weekly:     Weekly{Present: r.WeeklyPresent != nil && *r.WeeklyPresent, PushedAt: r.PushedWeeklyAt},
			}
		}
		out = append(out, row)
	}
	return out, nil
}
