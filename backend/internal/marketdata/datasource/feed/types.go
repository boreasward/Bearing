// Package feed defines the original provider values consumed by market data collection.
package feed

import (
	"context"
	"regexp"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
	"github.com/shopspring/decimal"
)

// Request names a provider symbol. Start and End are inclusive civil dates. Basis is the provider's actual
// adjustment date. A zero Basis lets the adapter use its clock in the exchange zone.
type Request struct {
	Symbol, Market, AssetType, Zone string
	Start, End, Basis               time.Time
}

type Source interface {
	Fetch(context.Context, Request) (Result, error)
}

type Directory interface {
	Lookup(context.Context, Request) (Metadata, error)
}

// Metadata contains fields supported by the source. An empty field is unknown. Attempts records the requests
// made for a standalone Lookup. Fetch aggregates those same requests in Result.Attempts.
type Metadata struct {
	NameLanguage                                              string // "zh" or "en" when the vendor identifies the name field
	Symbol, Market, AssetType, Name, Exchange, Zone, Currency string
	FirstTrade, LastTrade                                     time.Time // vendor history bounds
	ListedDate                                                time.Time // independently verified listing date, when known
	Attempts                                                  []httpx.Attempt
}

// USExchange maps supported provider venue names and MICs to the same US listing exchange.
// An empty result means the input does not identify a supported venue. US is only market-level evidence.
func USExchange(venue string) string {
	switch strings.ToUpper(strings.TrimSpace(venue)) {
	case "NASDAQ", "XNAS", "XNGS", "XNCM", "XNMS", "NMS", "NGM", "NCM", "NASDAQGS", "NASDAQGM", "NASDAQCM", "NASDAQ GLOBAL SELECT", "NASDAQ GLOBAL MARKET", "NASDAQ CAPITAL MARKET":
		return "NASDAQ"
	case "NYSE", "XNYS", "NYQ", "NEW YORK STOCK EXCHANGE":
		return "NYSE"
	case "AMEX", "XASE", "ASE", "NYSE AMERICAN", "NYSEAMERICAN", "NYSE MKT":
		return "AMEX"
	case "NYSE ARCA", "NYSEARCA", "ARCX", "PCX":
		return "NYSE ARCA"
	case "BATS", "BATSUS":
		return "BATS"
	case "IEX":
		return "IEX"
	case "OTC", "OTCMKTS", "XOTC":
		return "OTC"
	case "XBOS":
		return "XBOS"
	case "US":
		return "US"
	}
	return ""
}

type PriceBasis string

const (
	Raw           PriceBasis = "raw"
	SplitAdjusted PriceBasis = "split_adjusted"
)

type Unit string

const (
	Shares         Unit = "shares"
	Lots           Unit = "lots_100"
	CurrencyUnits  Unit = "currency"
	TenThousand    Unit = "currency_10000"
	HundredMillion Unit = "currency_100000000"
)

// Bar contains provider prices and quantities. Nil means absent, a pointer to zero is a reported zero.
// Date is the exchange calendar day represented at midnight UTC.
type Bar struct {
	Date                             time.Time
	Open, High, Low, Close, AdjClose *decimal.Decimal
	Volume, Turnover                 *decimal.Decimal
	VolumeUnit, TurnoverUnit         Unit
	Currency                         string
	PriceBasis                       PriceBasis
}

func (b Bar) HasPrices() bool {
	return b.Open != nil && b.High != nil && b.Low != nil && b.Close != nil
}

// Action is effective on Date. Share factors include the original share. Cash dividends and rights ratios
// are per old share as quoted by the provider, subject to PriceBasis. RawNote keeps the provider explanation.
type Action struct {
	Date                             time.Time
	SplitFactor, CashDividend        *decimal.Decimal
	RightsRatio, RightsPrice         *decimal.Decimal
	DividendCurrency, RightsCurrency string
	PriceBasis                       PriceBasis
	RawNote                          string
}

type Gap struct {
	Start, End  time.Time
	Kind        string // bars, actions (in-window), splits (through Basis), or tail_actions
	Reason      string
	ObservedBar *Bar // rejected provider observation kept for diagnostics
}

// Result carries observed data and coverage independently. TailActions are strictly after End and are only for
// basis conversion. SplitChainComplete proves the split chain through Basis, independently of other event types.
// SplitsComplete, DividendsComplete, and RightsComplete describe the in-window evidence for each category.
type Result struct {
	Metadata                                          Metadata
	Bars                                              []Bar
	Actions, TailActions                              []Action
	Basis                                             time.Time
	BarsComplete, ActionsComplete, SplitChainComplete bool
	SplitsComplete, DividendsComplete, RightsComplete bool
	Gaps                                              []Gap
	Attempts                                          []httpx.Attempt
}

func (r *Result) AddAction(req Request, a Action) {
	if InWindow(a.Date, req.Start, req.End) {
		r.Actions = append(r.Actions, a)
	} else if a.Date.After(req.End) && !a.Date.After(req.Basis) {
		r.TailActions = append(r.TailActions, a)
	}
}

func (r *Result) Gap(kind string, start, end time.Time, reason string) {
	r.Gaps = append(r.Gaps, Gap{Start: start, End: end, Kind: kind, Reason: reason})
}

var symbolPattern = regexp.MustCompile(`^[A-Za-z0-9^.][A-Za-z0-9.^=-]{0,23}$`)

// Identity validates this phase's markets and asset types, and supplies the exchange location and default
// currency for the market. Portals with multiple trading counters must confirm the actual currency themselves.
func (req Request) Identity() (*time.Location, string, error) {
	var zone, currency string
	switch req.Market {
	case "US":
		zone, currency = "America/New_York", "USD"
	case "CN":
		zone, currency = "Asia/Shanghai", "CNY"
	case "HK":
		zone, currency = "Asia/Hong_Kong", "HKD"
	}
	if zone == "" || req.Zone != "" && req.Zone != zone || req.AssetType != "stock" && req.AssetType != "index" || !symbolPattern.MatchString(req.Symbol) {
		return nil, "", httpx.NewError("unsupported market data identity", httpx.Other)
	}
	loc, err := time.LoadLocation(zone)
	return loc, currency, err
}

// Window converts civil dates to their common representation and selects the local date of the source clock
// for an unspecified Basis. It leaves the caller's Request untouched.
func (req Request) Window(now time.Time) (Request, error) {
	loc, _, err := req.Identity()
	if err != nil {
		return Request{}, err
	}
	req.Zone = loc.String()
	if req.Basis.IsZero() {
		req.Basis = Date(now.In(loc))
	}
	req.Start, req.End, req.Basis = Date(req.Start), Date(req.End), Date(req.Basis)
	if req.Start.IsZero() || req.End.Before(req.Start) || req.Basis.Before(req.End) {
		return Request{}, httpx.NewError("invalid market data date window", httpx.Other)
	}
	return req, nil
}

func Date(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func InWindow(day, start, end time.Time) bool {
	return !day.Before(start) && !day.After(end)
}

func Invalid(reason string) error { return httpx.NewError(reason, httpx.Parse) }
func Empty(reason string) error   { return httpx.NewError(reason, httpx.Empty) }

func Decimal(text string) *decimal.Decimal {
	n, err := decimal.NewFromString(text)
	if err != nil {
		return nil
	}
	return &n
}

// DateField parses a vendor date or a timestamp that encodes a civil date at UTC midnight.
func DateField(text string) time.Time {
	if len(text) >= len(time.DateOnly) {
		text = text[:len(time.DateOnly)]
	}
	for _, layout := range []string{time.DateOnly, "2006/01/02", "20060102"} {
		if t, err := time.Parse(layout, text); err == nil {
			return t
		}
	}
	return time.Time{}
}
