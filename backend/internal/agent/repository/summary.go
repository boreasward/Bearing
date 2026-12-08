package repository

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
)

// BriefRow is a whole v3_briefs row, as save_summary answers it.
type BriefRow struct {
	ID             int64           `json:"id"`
	Session        basis.Date      `json:"session"`
	RunID          *string         `json:"run_id"`
	Status         string          `json:"status"`
	Error          *string         `json:"error"`
	DraftMD        string          `json:"draft_md"`
	FinalMD        *string         `json:"final_md"`
	Summary        *string         `json:"summary"`
	Agenda         json.RawMessage `json:"agenda"`
	Runtime        *string         `json:"runtime"`
	Provider       *string         `json:"provider"`
	Model          *string         `json:"model"`
	Usage          json.RawMessage `json:"usage"`
	ElapsedSeconds *int64          `json:"elapsed_seconds"`
	PushedErrorAt  *basis.Instant  `json:"pushed_error_at"`
	PushedFinalAt  *basis.Instant  `json:"pushed_final_at"`
	WeeklyMD       *string         `json:"weekly_md"`
	PushedWeeklyAt *basis.Instant  `json:"pushed_weekly_at"`
	CreatedAt      basis.Instant   `json:"created_at"`
	UpdatedAt      basis.Instant   `json:"updated_at"`
}

// SaveSummary sets the summary of the session's brief, starting the brief as a draft when there is none.
func SaveSummary(tx *gorm.DB, session basis.Date, summary string) (BriefRow, error) {
	var out BriefRow
	err := tx.Exec("INSERT INTO v3_briefs (session, status, draft_md, agenda, usage) VALUES (?, 'draft', '', '{}', '{}') "+
		"ON CONFLICT (session) DO NOTHING", session).Error
	if err != nil {
		return out, fmt.Errorf("v3_briefs: %w", err)
	}
	var day, created, updated time.Time
	var agenda, usage []byte
	var pushedError, pushedFinal, pushedWeekly *time.Time
	// Rows, not Row: gorm's Row is nil when the statement is not sent, which a summary with a lone surrogate is not
	rows, err := tx.Raw("UPDATE v3_briefs SET summary = ?, updated_at = clock_timestamp() WHERE session = ? RETURNING "+
		"id, session, run_id, status, error, draft_md, final_md, summary, agenda, runtime, provider, model, usage, "+
		"elapsed_seconds, pushed_error_at, pushed_final_at, weekly_md, pushed_weekly_at, created_at, updated_at",
		summary, session).Rows()
	if err != nil {
		return out, fmt.Errorf("v3_briefs: %w", err)
	}
	defer rows.Close()
	if !rows.Next() {
		return out, fmt.Errorf("v3_briefs: %w", errors.Join(rows.Err(), sql.ErrNoRows))
	}
	err = rows.Scan(&out.ID, &day, &out.RunID, &out.Status, &out.Error, &out.DraftMD, &out.FinalMD,
		&out.Summary, &agenda, &out.Runtime, &out.Provider, &out.Model, &usage, &out.ElapsedSeconds, &pushedError,
		&pushedFinal, &out.WeeklyMD, &pushedWeekly, &created, &updated)
	if err != nil {
		return out, fmt.Errorf("v3_briefs: %w", err)
	}
	instant := func(at *time.Time) *basis.Instant {
		if at == nil {
			return nil
		}
		value := basis.InstantOf(*at)
		return &value
	}
	out.Session, out.CreatedAt, out.UpdatedAt = basis.DateOf(day), basis.InstantOf(created), basis.InstantOf(updated)
	out.PushedErrorAt, out.PushedFinalAt, out.PushedWeeklyAt = instant(pushedError), instant(pushedFinal), instant(pushedWeekly)
	out.Agenda, out.Usage = append(json.RawMessage(nil), agenda...), append(json.RawMessage(nil), usage...)
	return out, nil
}
