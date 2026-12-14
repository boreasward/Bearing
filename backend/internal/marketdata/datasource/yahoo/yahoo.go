// Package yahoo reads Yahoo Finance through go-yfinance and shapes the answers exactly like the Python adapters
// (investment_assistant/data/adapters: bars.py, earnings.py, news.py). It is the only package allowed to import
// go-yfinance; internal/archtest enforces that.
package yahoo

import (
	"context"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // the New York trading day must not depend on the machine's zone files

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
	"github.com/shopspring/decimal"
	"github.com/wnjoon/go-yfinance/pkg/client"
	"github.com/wnjoon/go-yfinance/pkg/models"
)

const (
	places         = 6
	defaultTimeout = 30 // seconds
)

var (
	newYork = mustLocation("America/New_York")
	noSplit = decimal.New(1, 0)
)

// Bar is one daily bar. Date is the New York trading day, written as 00:00 UTC of that day. Open, High, Low and
// Close are split-adjusted only; AdjClose also reflects dividends. SplitFactor is 1 on days without a split.
type Bar struct {
	Date                             time.Time
	Open, High, Low, Close, AdjClose decimal.Decimal
	Volume                           int64
	SplitFactor                      decimal.Decimal
}

// NewsItem is one headline. PublishedAt is UTC and zero when Yahoo gave no time.
type NewsItem struct {
	Title, URL, Publisher string
	PublishedAt           time.Time
	RelatedTickers        []string
}

// Options configure a Client. An empty Proxy means HTTPS_PROXY / https_proxy.
type Options struct {
	Proxy          string
	TimeoutSeconds int
	Foundation     feed.Options
}

// Client fetches from Yahoo. The go-yfinance methods use the library's shared authentication.
type Client struct {
	source            source
	close             func()
	foundationOptions feed.Options
	foundation        *feed.Transport
}

// New builds a client over one shared go-yfinance HTTP client. Nothing is sent until the first request.
func New(opts Options) (*Client, error) {
	timeout := opts.TimeoutSeconds
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	shared, err := client.New(client.WithProxy(ProxyURL(opts)), client.WithTimeout(timeout))
	if err != nil {
		return nil, fmt.Errorf("yahoo client: %w", err)
	}
	auth := client.NewAuthManager(shared)
	live := newLiveSource(shared, func(*client.Client) getter { return auth.GetWithCrumb })
	live.crumb, live.chartGet = auth.GetCrumb, shared.Get
	var foundation *feed.Transport
	if opts.Foundation.Client != nil || opts.Foundation.BaseURL != "" {
		foundation = feed.NewTransport("yfinance", false, opts.Foundation)
	}
	return &Client{source: live, close: shared.Close, foundationOptions: opts.Foundation, foundation: foundation}, nil
}

// ProxyURL is the proxy a Client built from opts goes through; empty means none.
func ProxyURL(opts Options) string {
	for _, candidate := range []string{opts.Proxy, os.Getenv("HTTPS_PROXY"), os.Getenv("https_proxy")} {
		if value := strings.TrimSpace(candidate); value != "" {
			return value
		}
	}
	return ""
}

// Close releases the shared HTTP client.
func (c *Client) Close() {
	if c.close != nil {
		c.close()
	}
}

// DailyBars returns the bars of [start, end], both days included, and the days Yahoo answered with an incomplete
// row. An incomplete row is skipped, never filled from its neighbours. Only the calendar date of start and end
// counts.
func (c *Client) DailyBars(ctx context.Context, ticker string, start, end time.Time) ([]Bar, []time.Time, error) {
	symbol, err := prepare(ctx, ticker)
	if err != nil {
		return nil, nil, err
	}
	// Python yfinance turns the dates into midnight of the exchange's zone and takes the end as exclusive.
	from, until := midnight(start, newYork), midnight(end.AddDate(0, 0, 1), newYork)
	raw, err := c.source.History(symbol, models.HistoryParams{
		Interval: "1d", Start: &from, End: &until, AutoAdjust: false, Actions: true, Repair: false,
	})
	if err != nil {
		return nil, nil, fail("daily bars of "+symbol, err)
	}
	return legacyDailyBars(symbol, start, end, raw)
}

func legacyDailyBars(symbol string, start, end time.Time, raw []models.Bar) ([]Bar, []time.Time, error) {
	if len(raw) == 0 {
		return nil, nil, fmt.Errorf("daily bars of %s %s..%s: %w", symbol,
			start.Format(time.DateOnly), end.Format(time.DateOnly), ErrEmpty)
	}
	bars := make([]Bar, 0, len(raw))
	var skipped []time.Time
	for _, r := range raw {
		date := midnight(r.Date.In(newYork), time.UTC)
		open, okOpen := price(r.Open)
		high, okHigh := price(r.High)
		low, okLow := price(r.Low)
		closing, okClose := price(r.Close)
		adjusted, okAdjusted := price(r.AdjClose)
		if !(okOpen && okHigh && okLow && okClose && okAdjusted) {
			skipped = append(skipped, date)
			continue
		}
		// go-yfinance reports a missing volume as 0, so unlike a missing price it cannot be told apart.
		bars = append(bars, Bar{
			Date: date, Open: open, High: high, Low: low, Close: closing, AdjClose: adjusted,
			Volume: r.Volume, SplitFactor: splitFactor(r.Splits),
		})
	}
	return bars, skipped, nil
}

// NextEarnings returns the earliest announced earnings date that is not before today, or nil when there is none.
// The date is read in the machine's time zone, as Python's datetime.fromtimestamp does.
func (c *Client) NextEarnings(ctx context.Context, ticker string, today time.Time) (*time.Time, error) {
	symbol, err := prepare(ctx, ticker)
	if err != nil {
		return nil, err
	}
	calendar, err := c.source.Calendar(symbol)
	if err != nil {
		return nil, fail("earnings calendar of "+symbol, err)
	}
	if calendar == nil {
		return nil, nil
	}
	floor := midnight(today, time.UTC)
	var upcoming []time.Time
	for _, moment := range calendar.EarningsDate {
		if date := midnight(moment.Local(), time.UTC); !date.Before(floor) {
			upcoming = append(upcoming, date)
		}
	}
	if len(upcoming) == 0 {
		return nil, nil
	}
	earliest := slices.MinFunc(upcoming, time.Time.Compare)
	return &earliest, nil
}

// News returns up to count headlines of the search endpoint, filtered like Python's normalize_yfinance: items
// whose relatedTickers omit the ticker, or without a title or an http(s) link, are dropped.
func (c *Client) News(ctx context.Context, ticker string, count int) ([]NewsItem, error) {
	symbol, err := prepare(ctx, ticker)
	if err != nil {
		return nil, err
	}
	raw, err := c.source.SearchNews(models.SearchParams{
		Query: symbol, NewsCount: count, MaxResults: 0, EnableFuzzyQuery: false,
	})
	if err != nil {
		return nil, fail("news of "+symbol, err)
	}
	items := make([]NewsItem, 0, len(raw))
	for _, r := range raw {
		if r.RelatedTickers != nil && !slices.Contains(r.RelatedTickers, symbol) {
			continue
		}
		title := strings.TrimSpace(r.Title)
		if title == "" || !(strings.HasPrefix(r.Link, "http://") || strings.HasPrefix(r.Link, "https://")) {
			continue
		}
		item := NewsItem{Title: title, URL: r.Link, Publisher: r.Publisher, RelatedTickers: r.RelatedTickers}
		if r.PublishTime > 0 {
			item.PublishedAt = time.Unix(r.PublishTime, 0).UTC()
		}
		items = append(items, item)
	}
	return items, nil
}

func prepare(ctx context.Context, ticker string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	symbol := strings.ToUpper(strings.TrimSpace(ticker))
	if symbol == "" {
		return "", fmt.Errorf("empty ticker: %w", ErrEmpty)
	}
	return symbol, nil
}

// price converts like Python's Decimal(str(value)).quantize(Decimal("0.000001")): shortest decimal text of the
// float, rounded half to even. Missing (0 or NaN) and non-positive prices are not usable.
func price(value float64) (decimal.Decimal, bool) {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return decimal.Decimal{}, false
	}
	rounded := decimal.NewFromFloat(value).RoundBank(places)
	return rounded, rounded.IsPositive()
}

func splitFactor(value float64) decimal.Decimal {
	if factor, ok := price(value); ok {
		return factor
	}
	return noSplit
}

// midnight is 00:00 of t's calendar date in the given zone.
func midnight(t time.Time, zone *time.Location) time.Time {
	year, month, day := t.Date()
	return time.Date(year, month, day, 0, 0, 0, 0, zone)
}

func mustLocation(name string) *time.Location {
	zone, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return zone
}
