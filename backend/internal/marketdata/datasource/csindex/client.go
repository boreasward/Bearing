// Package csindex reads the CSI index performance history for verified index codes.
package csindex

import (
	"context"
	"encoding/json"
	"net/url"
	"time"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
	"github.com/shopspring/decimal"
)

const historyURL = "https://www.csindex.com.cn/csindex-home/perf/index-perf"

var _ feed.Source = (*Client)(nil)

type Client struct {
	options feed.Options
	http    *feed.Transport
}

func New(options feed.Options) *Client {
	return &Client{options: options, http: feed.NewTransport("csindex", true, options)}
}

func known(symbol string) bool {
	switch symbol {
	case "000001", "000300", "000688", "000905":
		return true
	}
	return false
}

type observation struct {
	IndexCode, IndexNameCn, TradeDate                string
	Open, High, Low, Close, TradingVol, TradingValue *decimal.Decimal
}

func (c *Client) Fetch(ctx context.Context, request feed.Request) (feed.Result, error) {
	var result feed.Result
	req, err := request.Window(c.options.Clock())
	if err != nil {
		return result, err
	}
	if req.Market != "CN" || req.AssetType != "index" || !known(req.Symbol) {
		return result, feed.Invalid("unsupported CSIndex instrument")
	}
	result.Basis = req.Basis
	result.Metadata = feed.Metadata{Symbol: req.Symbol, Market: req.Market, AssetType: req.AssetType, Zone: req.Zone, Currency: "CNY"}
	result.BarsComplete = true
	// Use bounded windows so a vendor row cap cannot remove part of a long query.
	for from := req.Start; !from.After(req.End); {
		to := from.AddDate(0, 0, 89)
		if to.After(req.End) {
			to = req.End
		}
		if err := c.page(ctx, req, &result, from, to); err != nil {
			result.BarsComplete = false
			return result, err
		}
		from = to.AddDate(0, 0, 1)
	}
	if len(result.Bars) == 0 {
		result.BarsComplete = false
		return result, result.ResponseError("CSIndex returned no prices in the requested window", httpx.Empty)
	}
	result.ActionsComplete, result.SplitChainComplete = true, true
	return result, nil
}

func (c *Client) page(ctx context.Context, req feed.Request, result *feed.Result, from, to time.Time) error {
	const compactDate = "20060102"
	params := url.Values{"indexCode": {req.Symbol}, "startDate": {from.Format(compactDate)}, "endDate": {to.Format(compactDate)}}
	body, err := c.http.GetJSON(ctx, result, historyURL, params, map[string]string{"Referer": "https://www.csindex.com.cn/"}, nil)
	if err != nil {
		return err
	}
	var response struct {
		Code    string
		Success *bool
		Data    []observation
	}
	if err := json.Unmarshal(body, &response); err != nil || response.Code != "200" || response.Success != nil && !*response.Success {
		return result.ResponseError("invalid CSIndex history response", httpx.Parse)
	}
	if len(response.Data) == 0 {
		result.BarsComplete = false
		result.Gap("bars", from, to, "CSIndex returned an empty history page")
		return nil
	}
	var last time.Time
	for _, row := range response.Data {
		day := feed.DateField(row.TradeDate)
		if row.IndexCode != req.Symbol || day.IsZero() || !day.After(last) || !feed.InWindow(day, from, to) {
			return result.ResponseError("CSIndex identity or date sequence does not match request", httpx.Parse)
		}
		last = day
		bar := feed.Bar{Date: day, Open: row.Open, High: row.High, Low: row.Low, Close: row.Close, Volume: row.TradingVol,
			Turnover: row.TradingValue, VolumeUnit: feed.Shares, TurnoverUnit: feed.HundredMillion, Currency: "CNY", PriceBasis: feed.Raw}
		if !bar.HasPrices() {
			result.BarsComplete = false
			result.Gap("bars", day, day, "CSIndex price fields are incomplete")
			continue
		}
		result.Metadata.Name = row.IndexNameCn
		result.Bars = append(result.Bars, bar)
	}
	return nil
}
