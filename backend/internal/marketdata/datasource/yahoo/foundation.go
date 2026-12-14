package yahoo

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
	"github.com/shopspring/decimal"
	"github.com/wnjoon/go-yfinance/pkg/models"
)

var _ feed.Source = (*Client)(nil)

type foundationChart struct {
	Meta struct {
		Symbol, Currency, ExchangeName, ExchangeTimezoneName, InstrumentType, ShortName, LongName, DataGranularity string
		FirstTradeDate, RegularMarketTime                                                                          int64
	}
	Timestamp  []int64
	Indicators struct {
		Quote    []struct{ Open, High, Low, Close, Volume []*decimal.Decimal }
		AdjClose []struct{ AdjClose []*decimal.Decimal }
	}
	Events struct {
		Splits map[string]struct {
			Date                   int64
			Numerator, Denominator *decimal.Decimal
			SplitRatio             string
		}
		Dividends map[string]struct {
			Date   int64
			Amount *decimal.Decimal
		}
	}
}

var yahooStock = regexp.MustCompile(`^[A-Z0-9]+(?:-[A-Z0-9]+)?$`)
var yahooHK = regexp.MustCompile(`^[0-9]{4}\.HK$`)

// LegacyHistory is the DailyBars projection of the authenticated chart response when requested.
// Its error is independent of the foundation's instrument and coverage checks.
type LegacyHistory struct {
	Bars    []Bar
	Skipped []time.Time
	Err     error
}

func (c *Client) Fetch(ctx context.Context, request feed.Request) (feed.Result, error) {
	result, _, err := c.fetch(ctx, request, false)
	return result, err
}

// FetchWithLegacy projects US legacy bars and foundation observations from one chart response. The legacy
// projection retains its original parser and is available even if the instrument does not qualify for the foundation.
func (c *Client) FetchWithLegacy(ctx context.Context, request feed.Request) (feed.Result, LegacyHistory, error) {
	return c.fetch(ctx, request, true)
}

func (c *Client) fetch(ctx context.Context, request feed.Request, legacy bool) (feed.Result, LegacyHistory, error) {
	var result feed.Result
	var old LegacyHistory
	now := c.foundationOptions.Clock()
	window := request
	if legacy && request.Market == "US" && yahooStock.MatchString(request.Symbol) {
		window.AssetType = "stock"
	}
	req, err := window.Window(now)
	if err != nil {
		old.Err = err
		return result, old, err
	}
	req.AssetType = request.AssetType
	loc, currency, _ := window.Identity()
	actualBasis := feed.Date(now.In(loc))
	if req.Basis.After(actualBasis) {
		err = feed.Invalid("Yahoo adjustment basis is in the future")
		old.Err = err
		return result, old, err
	}
	req.Basis, result.Basis = actualBasis, actualBasis
	supported := supportsYahoo(req)
	legacy = legacy && req.Market == "US"
	if !supported && !legacy {
		return result, old, feed.Invalid("unsupported Yahoo symbol for this market and asset type")
	}
	from, until := midnight(req.Start, loc), midnight(req.Basis.AddDate(0, 0, 1), loc)
	params := models.HistoryParams{Interval: "1d", Start: &from, End: &until}
	body, err := c.historyBody(ctx, req.Symbol, params, &result)
	if err != nil {
		old.Err = err
		return result, old, err
	}
	if legacy {
		old = projectLegacy(req, body)
	}
	if !supported {
		return result, old, feed.Invalid("unsupported Yahoo symbol for this market and asset type")
	}
	err = projectFoundation(req, &result, body, loc, currency)
	return result, old, err
}

func (c *Client) historyBody(ctx context.Context, symbol string, params models.HistoryParams, result *feed.Result) (string, error) {
	if c.foundation != nil {
		body, err := c.foundation.Get(ctx, result, chartURL+url.PathEscape(symbol), chartParams(params), nil, nil)
		return string(body), err
	}
	if live, ok := c.source.(*liveSource); ok {
		return live.historyBody(ctx, symbol, params, c.foundationOptions, result)
	}
	return "", feed.Invalid("Yahoo foundation transport is unavailable")
}

func projectLegacy(req feed.Request, body string) LegacyHistory {
	raw, err := parseChart(req.Symbol, body)
	if err != nil {
		return LegacyHistory{Err: fail("daily bars of "+req.Symbol, err)}
	}
	window := raw[:0]
	for _, bar := range raw {
		if d := feed.Date(bar.Date.In(newYork)); feed.InWindow(d, req.Start, req.End) {
			window = append(window, bar)
		}
	}
	bars, skipped, err := legacyDailyBars(req.Symbol, req.Start, req.End, window)
	return LegacyHistory{Bars: bars, Skipped: skipped, Err: err}
}

func projectFoundation(req feed.Request, result *feed.Result, body string, loc *time.Location, currency string) error {
	var answer struct {
		Chart *struct {
			Result json.RawMessage
			Error  *struct{ Code string }
		}
	}
	if err := json.Unmarshal([]byte(body), &answer); err != nil || answer.Chart == nil || answer.Chart.Result == nil {
		return result.ResponseError("invalid Yahoo chart", httpx.Parse)
	}
	if problem := answer.Chart.Error; problem != nil {
		if problem.Code == "Not Found" && string(answer.Chart.Result) == "null" {
			return result.ResponseError("Yahoo returned no chart", httpx.Empty)
		}
		return result.ResponseError("unexpected Yahoo chart error", httpx.Parse)
	}
	var charts []foundationChart
	if err := json.Unmarshal(answer.Chart.Result, &charts); err != nil || charts == nil || len(charts) > 1 {
		return result.ResponseError("invalid Yahoo chart result", httpx.Parse)
	}
	if len(charts) == 0 {
		return result.ResponseError("Yahoo returned no chart", httpx.Empty)
	}
	chart := charts[0]
	meta := chart.Meta
	kind := map[string]string{"EQUITY": "stock", "INDEX": "index"}[meta.InstrumentType]
	if req.Market == "HK" && kind == "stock" && (meta.Currency == "CNY" || meta.Currency == "USD") {
		currency = meta.Currency
	}
	if req.Market == "HK" && req.Symbol == "HSTECH.HK" && kind == "index" && meta.Currency == "" {
		// Yahoo omits the quote currency for this verified HKD benchmark.
		meta.Currency = currency
	}
	if meta.Symbol != req.Symbol || kind != req.AssetType || meta.ExchangeTimezoneName != req.Zone || meta.Currency != currency ||
		meta.DataGranularity != "" && meta.DataGranularity != "1d" {
		return result.ResponseError("Yahoo chart identity does not match request", httpx.Parse)
	}
	name := meta.LongName
	if name == "" {
		name = meta.ShortName
	}
	result.Metadata = feed.Metadata{Symbol: req.Symbol, Market: req.Market, AssetType: kind, Name: name, NameLanguage: "en",
		Exchange: meta.ExchangeName, Zone: req.Zone, Currency: meta.Currency}
	chartDay := func(stamp int64) time.Time { return feed.Date(time.Unix(stamp, 0).In(loc)) }
	if meta.FirstTradeDate > 0 {
		result.Metadata.FirstTrade = chartDay(meta.FirstTradeDate)
	}
	if meta.RegularMarketTime > 0 {
		result.Metadata.LastTrade = chartDay(meta.RegularMarketTime)
	}
	if chart.Timestamp == nil {
		return result.ResponseError("missing Yahoo chart timestamps", httpx.Parse)
	}
	if len(chart.Timestamp) == 0 {
		return result.ResponseError("Yahoo chart has no timestamps", httpx.Empty)
	}
	if len(chart.Indicators.Quote) != 1 || len(chart.Indicators.AdjClose) > 1 {
		return result.ResponseError("invalid Yahoo chart price series", httpx.Parse)
	}
	result.BarsComplete = true
	quote := chart.Indicators.Quote[0]
	var last time.Time
	for i, stamp := range chart.Timestamp {
		day := chartDay(stamp)
		if stamp <= 0 || day.Before(last) {
			return result.ResponseError("invalid Yahoo chart timestamp sequence", httpx.Parse)
		}
		duplicate := last.Equal(day)
		last = day
		if !feed.InWindow(day, req.Start, req.End) {
			continue
		}
		bar := feed.Bar{Date: day, Open: at(quote.Open, i), High: at(quote.High, i), Low: at(quote.Low, i), Close: at(quote.Close, i),
			Volume: at(quote.Volume, i), VolumeUnit: feed.Shares, Currency: currency, PriceBasis: feed.SplitAdjusted}
		if kind == "index" {
			bar.PriceBasis = feed.Raw
		}
		if len(chart.Indicators.AdjClose) == 1 {
			bar.AdjClose = at(chart.Indicators.AdjClose[0].AdjClose, i)
		}
		if !bar.HasPrices() {
			result.BarsComplete = false
			result.Gap("bars", day, day, "Yahoo chart OHLC is incomplete")
			continue
		}
		if req.Market == "HK" && kind == "stock" && flatZeroVolume(bar) {
			// Yahoo can return a single indicative price with zero volume on a traded HK session.
			result.BarsComplete = false
			result.Gaps = append(result.Gaps, feed.Gap{Start: day, End: day, Kind: "bars", ObservedBar: &bar,
				Reason: "Yahoo Hong Kong flat OHLC with zero volume does not establish a traded close"})
			continue
		}
		if duplicate && len(result.Bars) > 0 && result.Bars[len(result.Bars)-1].Date.Equal(day) {
			result.Bars[len(result.Bars)-1] = bar
		} else {
			result.Bars = append(result.Bars, bar)
		}
	}
	completeThroughBasis := !result.Metadata.LastTrade.IsZero() && !last.Before(result.Metadata.LastTrade) && !last.After(req.Basis)
	if !result.Metadata.LastTrade.IsZero() && feed.InWindow(result.Metadata.LastTrade, req.Start, req.End) && last.Before(result.Metadata.LastTrade) {
		result.BarsComplete = false
		result.Gap("bars", last.AddDate(0, 0, 1), req.End, "Yahoo chart ends before its last reported trading day")
	}
	chart.collectEvents(req, result, chartDay, completeThroughBasis)
	if len(result.Bars) == 0 {
		result.BarsComplete = false
		return result.ResponseError("Yahoo chart has no prices in requested window", httpx.Empty)
	}
	return nil
}

func flatZeroVolume(bar feed.Bar) bool {
	return bar.Volume != nil && bar.Volume.IsZero() &&
		bar.Close.Equal(*bar.Open) && bar.Close.Equal(*bar.High) && bar.Close.Equal(*bar.Low)
}

func supportsYahoo(req feed.Request) bool {
	if req.AssetType == "index" {
		return req.Market == "US" && strings.HasPrefix(req.Symbol, "^") ||
			req.Market == "HK" && (strings.HasPrefix(req.Symbol, "^") || req.Symbol == "HSTECH.HK") || req.Market == "CN"
	}
	return req.AssetType == "stock" && (req.Market == "US" && yahooStock.MatchString(req.Symbol) || req.Market == "HK" && yahooHK.MatchString(req.Symbol))
}

func at(series []*decimal.Decimal, index int) *decimal.Decimal {
	if index < len(series) {
		return series[index]
	}
	return nil
}

func (chart foundationChart) collectEvents(req feed.Request, result *feed.Result, day func(int64) time.Time, throughBasis bool) {
	if req.AssetType == "index" {
		result.ActionsComplete, result.SplitChainComplete = true, true
		return
	}
	splitOK, dividendOK := true, true
	var actions []feed.Action
	for _, event := range chart.Events.Splits {
		if event.Date <= 0 || event.Numerator == nil || event.Denominator == nil || !event.Numerator.IsPositive() || !event.Denominator.IsPositive() {
			splitOK = false
			continue
		}
		factor := event.Numerator.DivRound(*event.Denominator, 16)
		actions = append(actions, feed.Action{Date: day(event.Date), SplitFactor: &factor, RawNote: event.SplitRatio, PriceBasis: feed.Raw})
	}
	for _, event := range chart.Events.Dividends {
		if event.Date <= 0 || event.Amount == nil || event.Amount.IsNegative() {
			dividendOK = false
			continue
		}
		actions = append(actions, feed.Action{Date: day(event.Date), CashDividend: event.Amount, DividendCurrency: result.Metadata.Currency, PriceBasis: feed.SplitAdjusted})
	}
	slices.SortFunc(actions, func(a, b feed.Action) int {
		if byDate := a.Date.Compare(b.Date); byDate != 0 {
			return byDate
		}
		if a.SplitFactor != nil && b.SplitFactor == nil {
			return -1
		}
		if a.SplitFactor == nil && b.SplitFactor != nil {
			return 1
		}
		return 0
	})
	splitDays := make(map[time.Time]bool)
	for _, event := range actions {
		if event.SplitFactor != nil && feed.InWindow(event.Date, req.Start, req.Basis) {
			if splitDays[event.Date] {
				splitOK = false
				continue
			}
			splitDays[event.Date] = true
		}
		result.AddAction(req, event)
	}
	result.SplitChainComplete = throughBasis && splitOK
	result.SplitsComplete = result.SplitChainComplete
	result.DividendsComplete = throughBasis && dividendOK
	// The Chart feed exposes splits and dividends. Coverage of HK rights issues must come from a separate event source.
	result.ActionsComplete = result.SplitsComplete && result.DividendsComplete && req.Market == "US"
	if !result.SplitChainComplete {
		result.Gap("splits", req.Start, req.Basis, "Yahoo chart did not establish the split chain through basis")
	}
	if !result.ActionsComplete {
		result.Gap("actions", req.Start, req.End, "Yahoo chart has incomplete event coverage")
	}
}
