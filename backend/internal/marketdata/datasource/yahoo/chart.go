package yahoo

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/wnjoon/go-yfinance/pkg/client"
	"github.com/wnjoon/go-yfinance/pkg/models"
)

// The chart answer is read here rather than through ticker.History: go-yfinance fills a null adjclose with the
// close (pkg/ticker/history.go, chartBarAt), so the day the live collector skips would be stored. Reading the
// answer also keeps yfinance's rule for which rows exist at all.

const chartURL = "https://query2.finance.yahoo.com/v8/finance/chart/"

// getter is a GET with Yahoo's cookie and crumb; tests answer it from a file.
type getter func(rawURL string, params url.Values) (*client.Response, error)

// chartParams are the query parameters go-yfinance sends for a dated range.
func chartParams(p models.HistoryParams) url.Values {
	params := url.Values{}
	params.Set("period1", strconv.FormatInt(p.Start.Unix(), 10))
	params.Set("period2", strconv.FormatInt(p.End.Unix(), 10))
	params.Set("interval", p.Interval)
	params.Set("includePrePost", "false")
	params.Set("events", "div,splits,capitalGains")
	return params
}

// chartResponse is the HTTP boundary for both daily history projections.
func chartResponse(get getter, symbol string, p models.HistoryParams) (*client.Response, error) {
	return get(chartURL+url.PathEscape(symbol), chartParams(p))
}

// statusError turns an HTTP failure into go-yfinance's error values, as its Ticker does.
func statusError(response *client.Response) error {
	switch {
	case response.StatusCode == 429:
		return client.WrapRateLimitError()
	case response.StatusCode >= 400:
		return client.HTTPStatusToError(response.StatusCode, response.Body)
	}
	return nil
}

// parseChart reads a daily chart answer like yfinance does. A null price is 0 here, which price() refuses. The
// adjusted close is the close only when the answer has no adjclose series at all; a null inside the series stays
// missing. A row is dropped only when it holds nothing: no price, volume, dividend, split or capital gain.
func parseChart(symbol, body string) ([]models.Bar, error) {
	var answer models.ChartResponse
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		return nil, client.WrapInvalidResponseError(err)
	}
	if answer.Chart.Error != nil {
		return nil, client.NewChartAPIError(symbol, answer.Chart.Error.Code, answer.Chart.Error.Description)
	}
	if len(answer.Chart.Result) == 0 {
		return nil, client.WrapNotFoundError(symbol)
	}
	result := answer.Chart.Result[0]
	if len(result.Timestamp) == 0 {
		return nil, nil
	}
	if len(result.Indicators.Quote) == 0 {
		return nil, fmt.Errorf("no quote data in response")
	}
	quote := result.Indicators.Quote[0]
	adjusted := quote.Close
	if len(result.Indicators.AdjClose) > 0 {
		adjusted = result.Indicators.AdjClose[0].AdjClose
	}
	splits, dividends, gains := events(result.Events)

	bars := make([]models.Bar, 0, len(result.Timestamp))
	for i, stamp := range result.Timestamp {
		at := time.Unix(stamp, 0).UTC()
		day := tradingDay(at)
		bar := models.Bar{
			Date: at, Open: value(quote.Open, i), High: value(quote.High, i), Low: value(quote.Low, i),
			Close: value(quote.Close, i), AdjClose: value(adjusted, i),
			Splits: splits[day], Dividends: dividends[day], CapitalGains: gains[day],
		}
		if i < len(quote.Volume) && quote.Volume[i] != nil {
			bar.Volume = *quote.Volume[i]
		}
		bars = append(bars, bar)
	}
	return distinctDays(bars), nil
}

func value(series []*float64, i int) float64 {
	if i < len(series) && series[i] != nil {
		return *series[i]
	}
	return 0
}

func tradingDay(at time.Time) string { return at.In(newYork).Format(time.DateOnly) }

func events(in *models.ChartEvents) (splits, dividends, gains map[string]float64) {
	splits, dividends, gains = map[string]float64{}, map[string]float64{}, map[string]float64{}
	if in == nil {
		return
	}
	for _, s := range in.Splits {
		if s.Denominator != 0 {
			splits[tradingDay(time.Unix(s.Date, 0))] = s.Numerator / s.Denominator
		}
	}
	for _, d := range in.Dividends {
		dividends[tradingDay(time.Unix(d.Date, 0))] = d.Amount
	}
	for _, g := range in.CapitalGains {
		gains[tradingDay(time.Unix(g.Date, 0))] = g.Amount
	}
	return
}

// distinctDays keeps one row per trading day. While the market is open Yahoo repeats today as a last row, and that
// last row wins; any other repeat keeps the first. Rows holding nothing are dropped.
func distinctDays(bars []models.Bar) []models.Bar {
	if n := len(bars); n > 1 && tradingDay(bars[n-1].Date) == tradingDay(bars[n-2].Date) {
		bars = append(bars[:n-2], bars[n-1])
	}
	seen := map[string]bool{}
	kept := bars[:0]
	for _, bar := range bars {
		day := tradingDay(bar.Date)
		if seen[day] {
			continue
		}
		seen[day] = true
		if bar.Open == 0 && bar.High == 0 && bar.Low == 0 && bar.Close == 0 && bar.AdjClose == 0 &&
			bar.Volume == 0 && bar.Dividends == 0 && bar.Splits == 0 && bar.CapitalGains == 0 {
			continue
		}
		kept = append(kept, bar)
	}
	return kept
}
