package handler

// The steps of the daily job research owns: the facts run, the final brief and the signals nothing settled.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/research/facts"
	"github.com/boreasward/Bearing/backend/internal/research/facts/brief"
	"github.com/boreasward/Bearing/backend/internal/research/repository"
)

func body(c *gin.Context, into any) bool {
	if err := json.NewDecoder(c.Request.Body).Decode(into); err != nil {
		pyapi.Fail(c, pyapi.BadArgument("请求体不是这个接口的 JSON"))
		return false
	}
	return true
}

// failed answers an error of one of these steps; an unusable database is said as such, so the job can stop with the
// right exit code.
func failed(c *gin.Context, err error) {
	var unavailable *facts.Unavailable
	var refused *pyapi.Error
	switch {
	case errors.As(err, &unavailable):
		pyapi.Write(c, http.StatusServiceUnavailable, map[string]any{"error": "database_unavailable", "detail": unavailable.Reason})
	case errors.As(err, &refused):
		pyapi.Fail(c, err)
	default:
		fmt.Fprintf(os.Stderr, "research: %s: %v\n", c.FullPath(), err)
		pyapi.Write(c, http.StatusInternalServerError, map[string]any{"error": "internal", "detail": err.Error()})
	}
}

// FactsRun is POST /internal/facts/run: ia facts run, and the draft it wrote.
func (h *Handler) FactsRun(c *gin.Context) {
	var in struct {
		Now     time.Time `json:"now"`
		Trigger string    `json:"trigger"`
		Collect bool      `json:"collect"`
	}
	if !body(c, &in) {
		return
	}
	if in.Now.IsZero() || in.Trigger != "scheduled" && in.Trigger != "manual_batch" {
		pyapi.Fail(c, pyapi.BadArgument("now 与 trigger（scheduled 或 manual_batch）要给出"))
		return
	}
	if h.Facts == nil {
		failed(c, errors.New("the facts job is not set up"))
		return
	}
	job, err := h.Facts()
	if err != nil {
		failed(c, err)
		return
	}
	job.DB = h.DB
	result, err := job.Run(c.Request.Context(), in.Now.UTC(), in.Trigger, in.Collect)
	if err != nil {
		failed(c, err)
		return
	}
	draft, err := os.ReadFile(result.DraftPath)
	if err != nil {
		failed(c, err)
		return
	}
	c.PureJSON(http.StatusOK, struct {
		facts.Result
		DraftMD string `json:"draft_md"`
	}{result, string(draft)})
}

// BriefRender is POST /internal/brief/render: the final brief of the session's latest run, as of cutoff_at.
func (h *Handler) BriefRender(c *gin.Context) {
	var in struct {
		Session   basis.Date `json:"session"`
		CutoffAt  time.Time  `json:"cutoff_at"`
		BriefPath string     `json:"brief_path"`
	}
	if !body(c, &in) {
		return
	}
	if in.Session.Time().IsZero() || in.CutoffAt.IsZero() || in.BriefPath == "" {
		pyapi.Fail(c, pyapi.BadArgument("session、cutoff_at、brief_path 都要给出"))
		return
	}
	cfg, err := h.Clock.Config()
	if err != nil {
		failed(c, err)
		return
	}
	var view brief.View
	session := in.Session.Time()
	err = facts.Transaction(c.Request.Context(), h.DB, true, func(tx *gorm.DB) error {
		run, err := repository.LatestRun(tx, &session)
		if err != nil {
			return err
		}
		if run == nil {
			return pyapi.New("no_run")
		}
		stored := facts.RunFacts{}
		if err := json.Unmarshal(run.Market, &stored.Market); err != nil {
			return fmt.Errorf("market of run %s: %w", run.RunID, err)
		}
		if err := json.Unmarshal(run.Coverage, &stored.Coverage); err != nil {
			return fmt.Errorf("coverage of run %s: %w", run.RunID, err)
		}
		view, err = facts.BriefView(tx, facts.AsOf{Session: session, Cutoff: in.CutoffAt.UTC(), Config: cfg}, stored)
		return err
	})
	if err != nil {
		failed(c, err)
		return
	}
	c.PureJSON(http.StatusOK, gin.H{"markdown": brief.Render(view, true), "discord_lines": brief.DiscordLines(view, in.BriefPath)})
}

// CloseUnprocessed is POST /internal/signals/close-unprocessed.
func (h *Handler) CloseUnprocessed(c *gin.Context) {
	var in struct {
		Session basis.Date `json:"session"`
	}
	if !body(c, &in) {
		return
	}
	if in.Session.Time().IsZero() {
		pyapi.Fail(c, pyapi.BadArgument("session 要给出"))
		return
	}
	var closed int64
	err := facts.Transaction(c.Request.Context(), h.DB, false, func(tx *gorm.DB) (err error) {
		closed, err = repository.CloseUnprocessed(tx, in.Session.Time())
		return err
	})
	if err != nil {
		failed(c, err)
		return
	}
	pyapi.OK(c, map[string]any{"closed": closed})
}
