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

func (c *Client) headers(req feed.Request) (map[string]string, error) {
	if _, _, err := req.Identity(); err != nil {
		return nil, err
	}
	if req.Market != "US" || req.AssetType != "stock" || !symbolPattern.MatchString(req.Symbol) {
		return nil, feed.Invalid("unsupported Tiingo symbol for this market and asset type")
	}
	credentials, err := c.options.Load()
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(credentials.TiingoAPIKey) == "" {
		return nil, httpx.NewError("TIINGO_API_KEY is not configured", httpx.Other)
	}
	return map[string]string{"Authorization": "Token " + credentials.TiingoAPIKey}, nil
}

func (c *Client) Lookup(ctx context.Context, req feed.Request) (feed.Metadata, error) {
	var result feed.Result
	headers, err := c.headers(req)
	if err == nil {
		result.Metadata, err = c.lookup(ctx, req, headers, &result)
	}
	result.Metadata.Attempts = result.Attempts
	return result.Metadata, err
}

func (c *Client) lookup(ctx context.Context, req feed.Request, headers map[string]string, result *feed.Result) (feed.Metadata, error) {
	body, err := c.http.GetJSON(ctx, result, dailyURL+req.Symbol, nil, headers, c.quota.Gate(req.Symbol))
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
	headers, err := c.headers(req)
	if err != nil {
		return result, err
	}
	result.Metadata, err = c.lookup(ctx, req, headers, &result)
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
	body, err := c.http.GetJSON(ctx, &result, dailyURL+req.Symbol+"/prices", params, headers, c.quota.Gate(req.Symbol))
	if err != nil {
		return result, err
	}
	var rows []observation
	if err := json.Unmarshal(body, &rows); err != nil {
		return result, result.ResponseError("invalid Tiingo prices", httpx.Parse)
	}
	result.BarsComplete = true
	splitOK, dividendOK := true, true
	var last time.Time
	for _, row := range rows {
		day := feed.DateField(row.Date)
		if day.IsZero() || !day.After(last) || !feed.InWindow(day, req.Start, req.Basis) {
			result.BarsComplete = false
			return result, result.ResponseError("unexpected date sequence in Tiingo prices", httpx.Parse)
		}
		last = day
		bar := feed.Bar{Date: day, Open: row.Open, High: row.High, Low: row.Low, Close: row.Close, AdjClose: row.AdjClose,
			Volume: row.Volume, VolumeUnit: feed.Shares, Currency: result.Metadata.Currency, PriceBasis: feed.Raw}
		if !day.After(req.End) {
			if bar.HasPrices() {
				result.Bars = append(result.Bars, bar)
			} else {
				result.BarsComplete = false
				result.Gap("bars", day, day, "Tiingo price fields are incomplete")
			}
		}
		action := feed.Action{Date: day, PriceBasis: feed.Raw}
		if row.SplitFactor == nil || !row.SplitFactor.IsPositive() {
			splitOK = false
		} else if !row.SplitFactor.Equal(decimal.NewFromInt(1)) {
			action.SplitFactor = row.SplitFactor
		}
		if row.DivCash == nil || row.DivCash.IsNegative() {
			dividendOK = false
		} else if row.DivCash.IsPositive() {
			action.CashDividend, action.DividendCurrency = row.DivCash, result.Metadata.Currency
		}
		if action.SplitFactor != nil || action.CashDividend != nil {
			result.AddAction(req, action)
		}
	}
	lastPublished := result.Metadata.LastTrade
	coversTail := !lastPublished.IsZero() && !lastPublished.After(req.Basis) && last.Equal(lastPublished)
	if feed.InWindow(lastPublished, req.Start, req.End) && last.Before(lastPublished) {
		result.BarsComplete = false
		result.Gap("bars", last, req.End, "Tiingo prices end before the reported coverage date")
	}
	result.SplitChainComplete = coversTail && splitOK
	result.SplitsComplete, result.DividendsComplete = result.SplitChainComplete, coversTail && dividendOK
	result.ActionsComplete = result.SplitsComplete && result.DividendsComplete
	if !result.SplitChainComplete {
		result.Gap("splits", req.Start, req.Basis, "Tiingo prices did not establish the split chain through basis")
	}
	if !result.ActionsComplete {
		result.Gap("actions", req.Start, req.End, "Tiingo events are incomplete")
	}
	if len(result.Bars) == 0 {
		result.BarsComplete = false
		return result, result.ResponseError("Tiingo returned no prices in requested window", httpx.Empty)
	}
	return result, nil
}
