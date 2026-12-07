package view

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	portfolioclient "github.com/boreasward/Bearing/backend/internal/clients/portfolio"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
)

// ChangePercent is f"{(last - prev) / prev * 100:.2f}".
func ChangePercent(last, prev decimal.Decimal) (string, error) {
	ratio, err := basis.Quo(basis.Sub(last, prev), prev)
	if err != nil {
		return "", err
	}
	percent := basis.Mul(ratio, basis.FromInt(100))
	text := basis.Quantize(percent, -2, basis.HalfEven).String()
	if percent.Sign() < 0 && !strings.HasPrefix(text, "-") {
		text = "-" + text // Python keeps the sign of a loss that rounds away
	}
	return text, nil
}

// WatchRow is the last two closes of a stock with an active plan.
type WatchRow struct {
	Ticker    string  `json:"ticker"`
	Source    string  `json:"source"`
	PlanID    int64   `json:"plan_id"`
	LastClose *string `json:"last_close"`
	PrevClose *string `json:"prev_close"`
	ChangePct *string `json:"change_pct"`
}

// watchRows is facts.watch.watch_rows: holdings first, then pending plans, one row per stock.
func watchRows(tx *gorm.DB, session basis.Date, cutoff time.Time, plans []portfolioclient.PlanRef) ([]WatchRow, error) {
	rows := []WatchRow{}
	seen := map[string]bool{}
	for _, group := range []struct{ source, status string }{{"holding", "open"}, {"pending", "pending"}} {
		for _, plan := range plans {
			if plan.Status != group.status || seen[plan.Ticker] {
				continue
			}
			seen[plan.Ticker] = true
			row := WatchRow{Ticker: plan.Ticker, Source: group.source, PlanID: plan.ID}
			var closes []decimal.Decimal // newest first
			err := tx.Raw("SELECT close FROM (SELECT DISTINCT ON (price_date) price_date, close FROM price_bars "+
				"WHERE ticker = ? AND price_date <= ? AND fetched_at <= ? ORDER BY price_date DESC, revision DESC LIMIT 2) bars "+
				"ORDER BY price_date DESC", strings.ToUpper(plan.Ticker), session, cutoff).Scan(&closes).Error
			if err != nil {
				return nil, err
			}
			if len(closes) == 2 {
				last, err := basis.CloseValue(closes[0])
				if err != nil {
					return nil, fmt.Errorf("close of %s: %w", plan.Ticker, err)
				}
				prev, err := basis.CloseValue(closes[1])
				if err != nil {
					return nil, fmt.Errorf("close of %s: %w", plan.Ticker, err)
				}
				lastText, prevText := basis.PyString(last), basis.PyString(prev)
				row.LastClose, row.PrevClose = &lastText, &prevText
				if !prev.IsZero() {
					change, err := ChangePercent(last, prev)
					if err != nil {
						return nil, err
					}
					row.ChangePct = &change
				}
			}
			rows = append(rows, row)
		}
	}
	return rows, nil
}

// ReadMarket is the body of GET /api/market: the run's snapshot with its session and the watch rows.
func ReadMarket(tx *gorm.DB, run Run, cutoff time.Time, plans portfolioclient.PlanContext) (map[string]any, error) {
	snapshot := map[string]json.RawMessage{}
	if len(run.Market) > 0 && string(run.Market) != "null" {
		if err := json.Unmarshal(run.Market, &snapshot); err != nil {
			return nil, fmt.Errorf("market snapshot of %s: %w", run.RunID, err)
		}
	}
	watch, err := watchRows(tx, run.Session, cutoff, plans.Plans)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	for key, value := range snapshot {
		out[key] = value
	}
	out["session"], out["calc_version"], out["watch"] = run.Session, snapshot["calc_version"], watch
	return out, nil
}
