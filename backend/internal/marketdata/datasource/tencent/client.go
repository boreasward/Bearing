// Package tencent reads Tencent's daily quote series and China A-share event annotations.
package tencent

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

const rawChartURL = "https://web.ifzq.gtimg.cn/appstock/app/kline/kline"
const adjustedChartURL = "https://web.ifzq.gtimg.cn/appstock/app/fqkline/get"
const usChartURL = "https://web.ifzq.gtimg.cn/appstock/app/usfqkline/get"
const maxDays = 320

var symbol = regexp.MustCompile(`^(?:sh|sz|bj)[0-9]{6}$|^hk(?:[0-9]{5}|[A-Z]+)$|^us\.[A-Z]+$`)
var tencentHeaders = map[string]string{"Referer": "https://stockapp.finance.qq.com/"}
var _ feed.Source = (*Client)(nil)
var _ feed.Directory = (*Client)(nil)

type Client struct {
	options feed.Options
	http    *feed.Transport
}

func New(options feed.Options) *Client {
	return &Client{options: options, http: feed.NewTransport("tencent", true, options)}
}

type series struct {
	Day, Qfqday [][]json.RawMessage
	QT          map[string]json.RawMessage
}

func (c *Client) Lookup(ctx context.Context, req feed.Request) (feed.Metadata, error) {
	var result feed.Result
	if _, _, err := req.Identity(); err != nil {
		return result.Metadata, err
	}
	if !supports(req) {
		return result.Metadata, feed.Invalid("unsupported Tencent symbol for this market and asset type")
	}
	_, m, err := c.series(ctx, req, &result, "", "", "1", "")
	m.Attempts = result.Attempts
	return m, err
}

func supports(req feed.Request) bool {
	if !symbol.MatchString(req.Symbol) {
		return false
	}
	switch req.Market {
	case "US":
		return req.AssetType == "index" && strings.HasPrefix(req.Symbol, "us.")
	case "HK":
		return strings.HasPrefix(req.Symbol, "hk")
	case "CN":
		return strings.HasPrefix(req.Symbol, "sh") || strings.HasPrefix(req.Symbol, "sz") || strings.HasPrefix(req.Symbol, "bj")
	}
	return false
}

func (c *Client) series(ctx context.Context, req feed.Request, result *feed.Result, start, end, count, price string) (series, feed.Metadata, error) {
	address := rawChartURL
	if price == "qfq" {
		address = adjustedChartURL
	}
	// The general route embeds a quote for an unrelated US equity under this index's key.
	if req.Symbol == "us.NDX" {
		address, price = usChartURL, "qfq"
	}
	params := url.Values{"param": {strings.Join([]string{req.Symbol, "day", start, end, count, price}, ",")}}
	body, err := c.http.GetJSON(ctx, result, address, params, tencentHeaders, nil)
	if err != nil {
		return series{}, feed.Metadata{}, err
	}
	var reply struct {
		Code *int
		Data map[string]series
	}
	if err := json.Unmarshal(body, &reply); err != nil || reply.Code == nil || *reply.Code != 0 {
		return series{}, feed.Metadata{}, result.ResponseError("invalid Tencent chart response", httpx.Parse)
	}
	entry, ok := reply.Data[req.Symbol]
	if !ok {
		return series{}, feed.Metadata{}, result.ResponseError("Tencent returned no matching instrument", httpx.Empty)
	}
	var quote []string
	if err := json.Unmarshal(entry.QT[req.Symbol], &quote); err != nil {
		return series{}, feed.Metadata{}, result.ResponseError("Tencent did not confirm the requested instrument", httpx.Parse)
	}
	metadata, err := identity(req, quote)
	if err != nil {
		return series{}, feed.Metadata{}, result.ResponseError("Tencent chart identity does not match request", httpx.Parse)
	}
	return entry, metadata, nil
}

func identity(req feed.Request, quote []string) (feed.Metadata, error) {
	loc, currency, _ := req.Identity()
	prefix, code := req.Symbol[:2], req.Symbol[2:]
	var typeField, currencyField int
	var venue, marketID string
	switch prefix {
	case "sh", "sz", "bj":
		typeField, currencyField = 61, 82
		venue, marketID = map[string]string{"sh": "SSE", "sz": "SZSE", "bj": "BSE"}[prefix], map[string]string{"sh": "1", "sz": "51", "bj": "62"}[prefix]
	case "hk":
		typeField, currencyField, venue, marketID = 63, 75, "HKEX", "100"
	case "us":
		typeField, currencyField, marketID = 56, 35, "200"
	}
	if len(quote) <= max(typeField, currencyField) || quote[0] != marketID || quote[2] != code {
		return feed.Metadata{}, feed.Invalid("wrong Tencent quote identity")
	}
	if req.Market == "HK" && req.AssetType == "stock" {
		currency = quote[currencyField]
		if currency != "CNY" && currency != "HKD" && currency != "USD" {
			return feed.Metadata{}, feed.Invalid("unrecognized Tencent counter currency")
		}
	}
	asset := ""
	quoteType := quote[typeField]
	if quoteType == "ZS" {
		asset = "index"
	} else if quoteType == "GP" || strings.HasPrefix(quoteType, "GP-A") {
		asset = "stock"
	}
	if asset != req.AssetType || quote[currencyField] != currency {
		return feed.Metadata{}, feed.Invalid("wrong Tencent instrument type or currency")
	}
	return feed.Metadata{Symbol: req.Symbol, Name: quote[1], NameLanguage: "zh", Market: req.Market, AssetType: asset,
		Exchange: venue, Zone: loc.String(), Currency: currency}, nil
}

func (c *Client) Fetch(ctx context.Context, request feed.Request) (feed.Result, error) {
	var result feed.Result
	req, err := request.Window(c.options.Clock())
	if err != nil {
		return result, err
	}
	if !supports(req) {
		return result, feed.Invalid("unsupported Tencent symbol for this market and asset type")
	}
	result.Basis = req.Basis
	result.BarsComplete = true
	seenActions := make(map[time.Time]bool)
	for pageStart := req.Start; !pageStart.After(req.End); {
		pageEnd := chunkEnd(pageStart, req.End)
		entry, meta, err := c.series(ctx, req, &result, pageStart.Format(time.DateOnly), pageEnd.Format(time.DateOnly), "320", "")
		if err != nil {
			result.BarsComplete = false
			return result, err
		}
		if result.Metadata.Symbol != "" && result.Metadata.Currency != meta.Currency {
			result.BarsComplete = false
			return result, result.ResponseError("Tencent counter currency changed between pages", httpx.Parse)
		}
		result.Metadata = meta
		if len(entry.Day) == 0 {
			result.BarsComplete = false
			reason := "Tencent returned an empty raw history page"
			if len(entry.Qfqday) > 0 {
				reason = "Tencent only returned an adjusted price series"
			}
			result.Gap("bars", pageStart, pageEnd, reason)
		}
		if err := rawBars(req, &result, entry, pageStart, pageEnd); err != nil {
			result.BarsComplete = false
			return result, err
		}
		if req.Market == "CN" && req.AssetType == "stock" {
			addAnnotations(req, &result, entry.Day, pageStart, pageEnd, seenActions)
		}
		pageStart = pageEnd.AddDate(0, 0, 1)
	}
	if len(result.Bars) == 0 {
		result.BarsComplete = false
		return result, result.ResponseError("Tencent returned no raw daily prices", httpx.Empty)
	}
	if req.AssetType == "index" {
		result.ActionsComplete, result.SplitChainComplete = true, true
		return result, nil
	}
	if req.Market == "CN" {
		c.annotations(ctx, req, &result, seenActions)
	}
	// Price annotations are not an exhaustive corporate action directory. A missing annotation is inconclusive.
	result.Gap("actions", req.Start, req.Basis, "Tencent does not establish complete action coverage")
	return result, nil
}

func chunkEnd(start, end time.Time) time.Time {
	if chunk := start.AddDate(0, 0, maxDays-1); chunk.Before(end) {
		return chunk
	}
	return end
}

func rawBars(req feed.Request, result *feed.Result, entry series, from, to time.Time) error {
	var quote []string
	_ = json.Unmarshal(entry.QT[req.Symbol], &quote) // validated by series
	volumeUnit := feed.Shares
	if req.Market == "CN" && req.AssetType == "stock" && quote[61] != "GP-A-KCB" {
		volumeUnit = feed.Lots
	}
	if req.AssetType == "index" {
		switch req.Market {
		case "CN":
			volumeUnit = feed.Lots
		case "HK":
			// Hong Kong index day[5] is the turnover in HKD, not the number of shares.
			volumeUnit = ""
		}
	}
	var last time.Time
	for _, row := range entry.Day {
		if len(row) < 6 {
			return result.ResponseError("invalid Tencent raw price row", httpx.Parse)
		}
		day := feed.DateField(field(row[0]))
		if day.IsZero() || !day.After(last) || day.After(to) {
			return result.ResponseError("unexpected date sequence in Tencent raw prices", httpx.Parse)
		}
		last = day
		if day.Before(from) {
			if req.Symbol != "us.NDX" {
				return result.ResponseError("unexpected date sequence in Tencent raw prices", httpx.Parse)
			}
			continue // US-specific index history can return dates before the requested start.
		}
		quantity := feed.Decimal(field(row[5]))
		bar := feed.Bar{Date: day, Open: feed.Decimal(field(row[1])), Close: feed.Decimal(field(row[2])),
			High: feed.Decimal(field(row[3])), Low: feed.Decimal(field(row[4])), PriceBasis: feed.Raw,
			Currency: result.Metadata.Currency, VolumeUnit: volumeUnit, Volume: quantity}
		if req.Market == "HK" && req.AssetType == "index" {
			bar.Volume, bar.Turnover, bar.TurnoverUnit = nil, quantity, feed.CurrencyUnits
		}
		if !bar.HasPrices() {
			result.BarsComplete = false
			result.Gap("bars", day, day, "Tencent raw quote OHLC is incomplete")
			continue
		}
		result.Bars = append(result.Bars, bar)
	}
	return nil
}

func field(raw json.RawMessage) string {
	var value string
	_ = json.Unmarshal(raw, &value)
	return value
}

func (c *Client) annotations(ctx context.Context, req feed.Request, result *feed.Result, seen map[time.Time]bool) {
	for from := req.Start; !from.After(req.Basis); {
		to := chunkEnd(from, req.Basis)
		rawFrom := from
		entry, _, err := c.series(ctx, req, result, from.Format(time.DateOnly), to.Format(time.DateOnly), "320", "qfq")
		if err != nil && to.After(req.End) && ctx.Err() == nil {
			// The raw route also embeds some actions; avoid refetching in-window prices on this fallback.
			if !rawFrom.After(req.End) {
				rawFrom = req.End.AddDate(0, 0, 1)
			}
			entry, _, err = c.series(ctx, req, result, rawFrom.Format(time.DateOnly), to.Format(time.DateOnly), "320", "")
		}
		if err == nil {
			rows := entry.Qfqday
			if len(rows) == 0 {
				rows = entry.Day
			}
			addAnnotations(req, result, rows, rawFrom, to, seen)
		}
		from = to.AddDate(0, 0, 1)
	}
}

func addAnnotations(req feed.Request, result *feed.Result, rows [][]json.RawMessage, from, to time.Time, seen map[time.Time]bool) {
	for _, row := range rows {
		if len(row) < 7 {
			continue
		}
		var observation struct{ CQR, FH_SH, FHcontent string }
		if err := json.Unmarshal(row[6], &observation); err != nil {
			continue
		}
		day := feed.DateField(observation.CQR)
		if seen[day] || !feed.InWindow(day, from, to) || !day.Equal(feed.DateField(field(row[0]))) {
			continue
		}
		if action, ok := annotation(day, observation.FH_SH, observation.FHcontent); ok {
			result.AddAction(req, action)
			seen[day] = true
		}
	}
}

var extraShares = regexp.MustCompile(`(?:送|转|轉)([0-9]+(?:\.[0-9]+)?)股`)

func annotation(day time.Time, cash, note string) (feed.Action, bool) {
	action := feed.Action{Date: day, PriceBasis: feed.Raw, RawNote: note}
	// The China feed describes distribution plans per ten pre-event shares.
	if n := feed.Decimal(cash); n != nil && n.IsPositive() && strings.HasPrefix(note, "10") {
		payout := n.Shift(-1)
		action.CashDividend, action.DividendCurrency = &payout, "CNY"
	}
	if strings.HasPrefix(note, "10") {
		shares := decimal.Zero
		for _, match := range extraShares.FindAllStringSubmatch(note, -1) {
			shares = shares.Add(*feed.Decimal(match[1]))
		}
		if shares.IsPositive() {
			factor := decimal.NewFromInt(1).Add(shares.Shift(-1))
			action.SplitFactor = &factor
		}
	}
	return action, action.CashDividend != nil || action.SplitFactor != nil
}
