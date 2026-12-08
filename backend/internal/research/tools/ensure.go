package tools

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/clients/marketdata"
	"github.com/boreasward/Bearing/backend/internal/domain/identity"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/platform/toolapi"
	"github.com/boreasward/Bearing/backend/internal/research/facts"
	"github.com/boreasward/Bearing/backend/internal/research/facts/brief"
)

// ensureFamilies are the data families ensure_data fetches for a stock outside the watchlist.
var ensureFamilies = []string{"bars", "news", "sec_filings", "earnings", "fundamentals"}

// ensureData is ensure_data: marketdata fetches and stores the families, the answer is the coverage by family.
func ensureData(ctx context.Context, _ *gorm.DB, env Env, args pyapi.Object) (any, error) {
	ticker, err := tickerArg(args, "ticker")
	if err != nil {
		return nil, err
	}
	if _, err := identity.StockID(ticker); err != nil {
		return nil, refused("invalid_ticker: 非美股代码")
	}
	now := env.Now().UTC()
	runID, err := facts.NewRunID(now)
	if err != nil {
		return nil, err
	}
	answer, err := env.Marketdata.Collect(ctx, marketdata.CollectRequest{
		Families: ensureFamilies, Scope: "screen_new_members", Trigger: "manual_family", RunID: runID,
		Session: env.Session.String(), Now: now, Explicit: []string{ticker},
	})
	if errors.Is(err, marketdata.ErrUnreachable) || errors.Is(err, marketdata.ErrUnavailable) {
		slog.Warn("ensure_data: marketdata gave no answer", "ticker", ticker, "error", err)
		return nil, fmt.Errorf("marketdata: %w", toolapi.ErrUnavailable)
	}
	if err != nil {
		return nil, err
	}
	day := env.Session.Time()
	cov, err := facts.Coverage(answer.Rows, &day)
	if err != nil {
		return nil, err
	}
	return map[string]any{"families": cov.Families, "lines": append([]string{}, brief.CoverageLines(cov)...)}, nil
}
