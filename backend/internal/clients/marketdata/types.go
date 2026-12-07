// Package marketdata is the client of the marketdata service's internal API, and the shapes both sides exchange.
package marketdata

import (
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
)

// TargetFacts is what the caller knows about whose data is wanted.
type TargetFacts struct {
	Pool          []string `json:"pool"`
	Holdings      []string `json:"holdings"`
	PaperHoldings []string `json:"paper_holdings"`
	ActiveChains  []string `json:"active_chains"`
	SectorETFs    []string `json:"sector_etfs"`
}

// CollectRequest runs the named families in the given order. Scope is daily (with Facts) or screen_new_members
// (with Explicit). Session is YYYY-MM-DD; Now is the cutoff and fetched_at of what gets stored.
type CollectRequest struct {
	Families []string     `json:"families"`
	Scope    string       `json:"scope"`
	Trigger  string       `json:"trigger"`
	RunID    string       `json:"run_id"`
	Session  string       `json:"session"`
	Now      time.Time    `json:"now"`
	Facts    *TargetFacts `json:"facts,omitempty"`
	Explicit []string     `json:"explicit,omitempty"`
}

// FetchRun is one data_fetch_runs row (the keys of Python's tally.row, plus the written id).
type FetchRun = map[string]any

// CollectResponse has one row per family in request order; WriteStatus is {written, error}.
type CollectResponse struct {
	Rows        []FetchRun     `json:"rows"`
	WriteStatus map[string]any `json:"write_status"`
}

// BarsRequest asks for a stock's history (YYYY-MM-DD, both ends included); nothing is stored.
type BarsRequest struct {
	Ticker string `json:"ticker"`
	Start  string `json:"start"`
	End    string `json:"end"`
}

// Bar is one daily bar; the prices keep their scale.
type Bar struct {
	Date        string         `json:"date"`
	Open        indicators.Dec `json:"open"`
	High        indicators.Dec `json:"high"`
	Low         indicators.Dec `json:"low"`
	Close       indicators.Dec `json:"close"`
	AdjClose    indicators.Dec `json:"adj_close"`
	Volume      int64          `json:"volume"`
	SplitFactor indicators.Dec `json:"split_factor"`
}

// BarsResponse lists the bars and the days Yahoo answered with an incomplete row.
type BarsResponse struct {
	Bars    []Bar    `json:"bars"`
	Skipped []string `json:"skipped"`
}

// SectorsRequest classifies the stocks that have no classification yet; marketdata stores the answers.
type SectorsRequest struct {
	Tickers []string  `json:"tickers"`
	Now     time.Time `json:"now"`
}

// SectorsResponse: Added in request order, Groups only for those that have one, Failed with reasons.
type SectorsResponse struct {
	Added  []string          `json:"added"`
	Groups map[string]string `json:"groups"`
	Failed map[string]string `json:"failed"`
}

// ErrorBody is every failed answer. Kind database_unavailable (503) is Python's Unavailable.
type ErrorBody struct {
	Kind    string `json:"error"`
	Message string `json:"message"`
}

// The error kinds of the internal API.
const (
	KindInvalidRequest      = "invalid_request"
	KindDatabaseUnavailable = "database_unavailable"
	KindFetchFailed         = "fetch_failed"
	KindInternal            = "internal"
)
