// Package tiingo reads the Tiingo daily EOD endpoint.
package tiingo

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
	"github.com/shopspring/decimal"
)

const dailyURL = "https://api.tiingo.com/tiingo/daily/"

var (
	starterQuota  = feed.NewQuota(feed.QuotaLimits{})
	symbolPattern = regexp.MustCompile(`^[A-Z][A-Z0-9]*(?:-[A-Z0-9]+)?$`)
)

var _ feed.Source = (*Client)(nil)
var _ feed.Directory = (*Client)(nil)

type Client struct {
	options feed.Options
	http    *feed.Transport
	quota   *feed.Quota
}

func New(options feed.Options) *Client {
	quota := options.Quota
	if quota == nil {
		quota = starterQuota
	}
	return &Client{options: options, http: feed.NewTransport("tiingo", false, options), quota: quota}
}

func validate(req feed.Request) error {
	if _, _, err := req.Identity(); err != nil {
		return err
	}
	if req.Market != "US" || req.AssetType != "stock" || !symbolPattern.MatchString(req.Symbol) {
		return feed.Invalid("unsupported Tiingo symbol for this market and asset type")
	}
	return nil
}

func headers(credentials feed.Credentials) (map[string]string, error) {
	if strings.TrimSpace(credentials.TiingoAPIKey) == "" {
		return nil, httpx.NewError("TIINGO_API_KEY is not configured", httpx.Other)
	}
	return map[string]string{"Authorization": "Token " + credentials.TiingoAPIKey}, nil
}

func (c *Client) Lookup(ctx context.Context, req feed.Request) (feed.Metadata, error) {
	var result feed.Result
	err := validate(req)
	if err == nil {
		result.Metadata, err = c.lookup(ctx, req, &result)
	}
	result.Metadata.Attempts = result.Attempts
	return result.Metadata, err
}

func (c *Client) lookup(ctx context.Context, req feed.Request, result *feed.Result) (feed.Metadata, error) {
	body, err := c.http.GetJSONWithCredentials(ctx, result, dailyURL+req.Symbol, nil, headers, c.quota.Gate(req.Symbol))
	if err != nil {
		return feed.Metadata{}, err
	}
	var m struct {
		Ticker, Name, ExchangeCode, AssetType, Currency, StartDate, EndDate string
	}
	if err := json.Unmarshal(body, &m); err != nil {
		return feed.Metadata{}, result.ResponseError("invalid Tiingo metadata", httpx.Parse)
	}
	if m.Ticker == "" {
		return feed.Metadata{}, result.ResponseError("empty Tiingo metadata", httpx.Empty)
	}
	// The EOD metadata endpoint may omit asset type. The caller supplies a previously verified stock identity.
	// When Tiingo supplies a type or currency it must agree before any price request is made.
	asset := strings.ToLower(m.AssetType)
	if !strings.EqualFold(m.Ticker, req.Symbol) || !usExchange(m.ExchangeCode) || m.Currency != "" && m.Currency != "USD" ||
		asset != "" && asset != "stock" && asset != "equity" && asset != "common stock" {
		return feed.Metadata{}, result.ResponseError("Tiingo metadata identity does not match request", httpx.Parse)
	}
	if asset != "" {
		asset = "stock"
	}
	return feed.Metadata{Symbol: req.Symbol, Market: "US", AssetType: asset, Name: m.Name, Exchange: m.ExchangeCode,
		Zone: "America/New_York", Currency: "USD", FirstTrade: feed.DateField(m.StartDate), LastTrade: feed.DateField(m.EndDate)}, nil
}

func usExchange(code string) bool {
	switch strings.ToUpper(code) {
	case "NASDAQ", "NYSE", "NYSE ARCA", "NYSEARCA", "NYSE AMERICAN", "NYSEAMERICAN", "AMEX", "BATS", "IEX", "OTC", "OTCMKTS",
		"XNAS", "XNYS", "ARCX", "XASE", "XNGS", "XNCM", "XNMS", "XOTC", "BATSUS", "XBOS":
		return true
	}
	return false
}

type observation struct {
	Date                                                           string
	Open, High, Low, Close, Volume, AdjClose, SplitFactor, DivCash *decimal.Decimal
}

func (c *Client) Fetch(ctx context.Context, request feed.Request) (feed.Result, error) {
	var result feed.Result
	now := c.options.Clock()
	req, err := request.Window(now)
	if err != nil {
		return result, err
	}
	loc, _, _ := req.Identity()
	actualBasis := feed.Date(now.In(loc))
	if req.Basis.After(actualBasis) {
		return result, feed.Invalid("Tiingo adjustment basis is in the future")
	}
	req.Basis, result.Basis = actualBasis, actualBasis
	if err := validate(req); err != nil {
		return result, err
	}
	result.Metadata, err = c.lookup(ctx, req, &result)
	if err != nil {
		return result, err
	}
	if result.Metadata.AssetType == "" {
		if c.options.IsVerifiedStock == nil || !c.options.IsVerifiedStock(req) {
			return result, result.ResponseError("Tiingo metadata did not establish a stock identity", httpx.Parse)
		}
		result.Metadata.AssetType = "stock"
	}
	params := url.Values{"startDate": {req.Start.Format(time.DateOnly)}, "endDate": {req.Basis.Format(time.DateOnly)}, "resampleFreq": {"daily"}}
	body, err := c.http.GetJSONWithCredentials(ctx, &result, dailyURL+req.Symbol+"/prices", params, headers, c.quota.Gate(req.Symbol))
	if err != nil {
		return result, err
	}
	var rows []observation
	if err := json.Unmarshal(body, &rows); err != nil {
		return result, result.ResponseError("invalid Tiingo prices", httpx.Parse)
	}
	err = c.collect(req, &result, rows)
	return result, err
}

type eventEvidence struct{ split, dividend bool }

func (c *Client) collect(req feed.Request, result *feed.Result, rows []observation) error {
	result.BarsComplete = true
	observed := make(map[time.Time]eventEvidence, len(rows))
	var last time.Time
	var windowRows int
	for _, row := range rows {
		day := feed.DateField(row.Date)
		if day.IsZero() || !day.After(last) || !feed.InWindow(day, req.Start, req.Basis) {
			result.BarsComplete = false
			return result.ResponseError("unexpected date sequence in Tiingo prices", httpx.Parse)
		}
		last = day
		if !day.After(req.End) {
			windowRows++
			bar := feed.Bar{Date: day, Open: row.Open, High: row.High, Low: row.Low, Close: row.Close, AdjClose: row.AdjClose,
				Volume: row.Volume, VolumeUnit: feed.Shares, Currency: result.Metadata.Currency, PriceBasis: feed.Raw}
			if bar.HasPrices() {
				result.Bars = append(result.Bars, bar)
			} else {
				result.BarsComplete = false
				result.Gap("bars", day, day, "Tiingo price fields are incomplete")
			}
		}
		observed[day] = addEvent(req, result, day, row)
	}
	window, tailSplits := c.coverage(req, result, observed)
	result.SplitsComplete = windowRows > 0 && window.split
	result.DividendsComplete = windowRows > 0 && window.dividend
	result.ActionsComplete = result.SplitsComplete && result.DividendsComplete
	result.SplitChainComplete = result.SplitsComplete && tailSplits
	if !result.SplitChainComplete {
		result.Gap("splits", req.Start, req.Basis, "Tiingo prices did not establish the split chain through basis")
	}
	if !result.ActionsComplete {
		result.Gap("actions", req.Start, req.End, "Tiingo in-window events are incomplete")
	}
	if len(result.Bars) == 0 {
		result.BarsComplete = false
		return result.ResponseError("Tiingo returned no prices in requested window", httpx.Empty)
	}
	return nil
}

func addEvent(req feed.Request, result *feed.Result, day time.Time, row observation) eventEvidence {
	proof := eventEvidence{split: row.SplitFactor != nil && row.SplitFactor.IsPositive(), dividend: row.DivCash != nil && !row.DivCash.IsNegative()}
	event := feed.Action{Date: day, PriceBasis: feed.Raw}
	if proof.split && !row.SplitFactor.Equal(decimal.NewFromInt(1)) {
		event.SplitFactor = row.SplitFactor
	}
	if proof.dividend && row.DivCash.IsPositive() {
		event.CashDividend, event.DividendCurrency = row.DivCash, result.Metadata.Currency
	}
	if event.SplitFactor != nil || event.CashDividend != nil {
		result.AddAction(req, event)
	}
	return proof
}

func (c *Client) coverage(req feed.Request, result *feed.Result, observed map[time.Time]eventEvidence) (eventEvidence, bool) {
	window := eventEvidence{split: true, dividend: true}
	tailSplits := true
	from := req.Start
	if available := result.Metadata.FirstTrade; available.After(from) {
		for day := from; day.Before(available) && !day.After(req.End); day = day.AddDate(0, 0, 1) {
			proof, seen := observed[day]
			if seen && proof.split && proof.dividend || !seen && c.closed(req, day) {
				continue
			}
			result.Gap("actions", day, day, "Tiingo EOD does not establish event coverage before its available history")
		}
		from = available
	}
	for day := from; !day.After(req.Basis); day = day.AddDate(0, 0, 1) {
		proof, seen := observed[day]
		if !seen && c.closed(req, day) {
			continue
		}
		if day.After(req.End) {
			tailSplits = tailSplits && proof.split
			continue
		}
		if !seen {
			result.BarsComplete = false
			result.Gap("bars", day, day, "Tiingo supplied neither a price observation nor evidence of a closed session")
		}
		window.split = window.split && proof.split
		window.dividend = window.dividend && proof.dividend
	}
	return window, tailSplits
}

func (c *Client) closed(req feed.Request, day time.Time) bool {
	if calendar := c.options.TradingSession; calendar != nil {
		if trades, known := calendar(req, day); known {
			return !trades
		}
	}
	return day.Weekday() == time.Saturday || day.Weekday() == time.Sunday
}
