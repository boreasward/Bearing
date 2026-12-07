// Package model holds the rows the marketdata service writes and the few it reads back. Columns the database sets are
// absent. Prices and amounts are decimals; a nil pointer is SQL NULL.
package model

import (
	"time"

	"github.com/shopspring/decimal"
)

// Bar is one daily bar of price_bars.
type Bar struct {
	Date        time.Time
	Open        decimal.Decimal
	High        decimal.Decimal
	Low         decimal.Decimal
	Close       decimal.Decimal
	AdjClose    decimal.Decimal
	Volume      int64
	SplitFactor decimal.Decimal
}

// BarCounts are store_bars' and store_macro's counts.
type BarCounts struct {
	Inserted  int
	Unchanged int
}

// Split is one stored split event.
type Split struct {
	Date   time.Time
	Factor decimal.Decimal
}

// NewsItem is one news_items row with the tickers it belongs to.
type NewsItem struct {
	Source      string // yfinance / sec_8k
	Title       string
	URL         string
	Publisher   *string
	PublishedAt *time.Time
	Tickers     []string
}

// NewsCounts are store_news' counts.
type NewsCounts struct {
	Inserted int
	Existing int
}

// Earnings is one answer about the next earnings date. ID and FetchedAt are set on rows read back.
type Earnings struct {
	ID        string
	Status    string // known / unknown
	Date      *time.Time
	FetchedAt time.Time
}

// EarningsStored says what store_earnings did: inserted or unchanged.
type EarningsStored struct {
	Status string
	ID     string
}

// Macro is one observation of a macro series.
type Macro struct {
	Date  time.Time
	Value decimal.Decimal
}

// FilingMeta is SEC's acceptance time and items of an accession; nil means not given.
type FilingMeta struct {
	AccessionNumber string
	AcceptedAt      *time.Time
	Items           []string
}

// FilingText is a downloaded original with the analysis the datasource extracted from its files.
type FilingText struct {
	Form                string
	FilingDate          time.Time
	AccessionNumber     string
	PrimaryDocument     string
	Path                string
	EdgarURL            string
	AcceptedAt          *time.Time
	Items               []string
	Downloaded          bool
	DownloadedDocuments *int
	Analysis            map[string]any // carries "sources": [{url, sha256, path}, …]
}

// Observation is one input row of us_research_observations. DisclosedAt is nil, a time.Time, or SEC's text (a
// ten-character date means midnight UTC). Payload holds JSON values (numbers as json.Number, int or float64).
type Observation struct {
	NaturalKey  string
	Payload     map[string]any
	DisclosedAt any
	SourceURL   *string
	SourceHash  *string
}

// ObservationCounts are store_observation_rows' result; Latest is the newest disclosure among the stored rows.
type ObservationCounts struct {
	Inserted            int
	Existing            int
	Latest              *time.Time
	DownloadedDocuments int
}

// Sector is one sector_classifications row.
type Sector struct {
	Ticker         string
	SIC            *string
	SICDescription *string
	Group          *string
	Source         string
	FetchedAt      time.Time
}

// CollectionState is the latest outcome of one (security, dataset).
type CollectionState struct {
	Status  string
	Count   int
	Error   *string
	Details map[string]any
}

// Failure is one failed target of a fetch run.
type Failure struct {
	Target string `json:"target"`
	Reason string `json:"reason"`
}

// FetchRun is one data_fetch_runs row; ID and CreatedAt are set by the database.
type FetchRun struct {
	ID          int64
	Family      string
	Job         string
	Trigger     string // scheduled / manual_batch / manual_family
	RunID       *string
	Scope       string // family / ticker
	Ticker      *string
	Session     *time.Time
	Status      string // success / partial / failed / skipped
	TargetCount int
	OKCount     int
	Failures    []Failure
	Detail      map[string]any
	StartedAt   time.Time
	FinishedAt  time.Time
	CreatedAt   time.Time
}
