package facts

// The day's collection, asked of marketdata (facts/collect.py: which families, in what order). marketdata fetches,
// stores and records them; research only says whose data and reads what came back.

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/boreasward/Bearing/backend/internal/clients/marketdata"
)

var (
	dailyFamilies = []string{"universe", "bars", "earnings", "sector", "fred", "news", "sec_filings", "fundamentals"}
	extraFamilies = []string{"news", "sec_filings", "fundamentals"}
)

const unreachableReason = "marketdata 不可达"

// collect runs the families of one request. When marketdata gives no answer at all, every family asked for is a
// failed fetch: the run goes on with the data already stored, and the draft says what was not fetched. Those rows are
// not written to data_fetch_runs, which is marketdata's table.
func (j Job) collect(ctx context.Context, req marketdata.CollectRequest) ([]marketdata.FetchRun, error) {
	answer, err := j.Marketdata.Collect(ctx, req)
	switch {
	case err == nil:
		return answer.Rows, nil
	case errors.Is(err, marketdata.ErrUnavailable):
		return nil, &Unavailable{Reason: err.Error()}
	case !errors.Is(err, marketdata.ErrUnreachable) || ctx.Err() != nil:
		return nil, err
	}
	slog.Warn("marketdata did not answer; the collection counts as failed", "scope", req.Scope, "error", err)
	rows := make([]marketdata.FetchRun, 0, len(req.Families))
	for _, family := range req.Families {
		rows = append(rows, marketdata.FetchRun{"family": family, "job": "v3", "trigger": req.Trigger,
			"run_id": req.RunID, "scope": req.Scope, "session": req.Session, "status": "failed", "target_count": 0,
			"ok_count": 0, "failures": []any{map[string]any{"target": "*", "reason": unreachableReason}},
			"detail": map[string]any{}})
	}
	return rows, nil
}

func (j Job) request(families []string, scope, trigger, runID string, session, now time.Time) marketdata.CollectRequest {
	return marketdata.CollectRequest{Families: families, Scope: scope, Trigger: trigger, RunID: runID,
		Session: session.Format(time.DateOnly), Now: now}
}
