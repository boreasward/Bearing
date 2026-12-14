package yahoo

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
	"net/url"

	"github.com/wnjoon/go-yfinance/pkg/client"
	"github.com/wnjoon/go-yfinance/pkg/config"
	"github.com/wnjoon/go-yfinance/pkg/models"
	"github.com/wnjoon/go-yfinance/pkg/search"
)

// source is what this package needs from go-yfinance; tests put a fake behind it.
type source interface {
	History(symbol string, p models.HistoryParams) ([]models.Bar, error)
	Calendar(symbol string) (*models.Calendar, error)
	SearchNews(p models.SearchParams) ([]models.SearchNews, error)
}

// probeURL is the smallest search request: it needs no cookie or crumb, so only a real failure changes its status.
const probeURL = "https://query2.finance.yahoo.com/v1/finance/search?q=SPY&quotesCount=0&newsCount=0&listsCount=0"

// liveSource asks Yahoo over one shared HTTP client. Every authenticated request goes through the same getter, so the
// cookie and crumb are fetched once for the whole process. go-yfinance's Ticker is not used: each one authenticates
// for itself and writes its cookie onto the shared client, and it caches what it has answered.
type liveSource struct {
	client   *client.Client
	get      getter
	chartGet getter
	crumb    func() (string, error)
}

// newLiveSource sets up the one authentication of a Client.
func newLiveSource(shared *client.Client, authenticate func(*client.Client) getter) *liveSource {
	return &liveSource{client: shared, get: authenticate(shared)}
}

// explain probes Yahoo once when a failure is of no known kind.
func (s *liveSource) explain(err error) error {
	if err == nil || kindOf(err) != nil || s.client == nil {
		return err
	}
	response, probeErr := s.client.Get(probeURL, nil)
	return withProbe(err, response, probeErr)
}

func (s *liveSource) History(symbol string, p models.HistoryParams) ([]models.Bar, error) {
	response, err := chartResponse(s.get, symbol, p)
	if err == nil {
		err = statusError(response)
	}
	if err != nil {
		return nil, s.explain(fmt.Errorf("failed to fetch history: %w", err))
	}
	bars, err := parseChart(symbol, response.Body)
	return bars, s.explain(err)
}

// historyBody uses the shared cookie/crumb with one explicit chart attempt. The regular SDK getter may retry
// invisibly to the caller, so the combined history path issues the target GET directly after authentication.
func (s *liveSource) historyBody(ctx context.Context, symbol string, p models.HistoryParams, options feed.Options, result *feed.Result) (string, error) {
	var body string
	err := options.RunLimited(ctx, "yfinance", func() error {
		get := s.get
		if s.crumb != nil {
			crumb, err := s.crumb()
			if err != nil {
				return httpx.NewError("Yahoo chart authentication failed", yahooFailureKind(err))
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			get = func(address string, params url.Values) (*client.Response, error) {
				if crumb != "" {
					params.Set("crumb", crumb)
				}
				return s.chartGet(address, params)
			}
		}
		start := options.Clock()
		response, err := chartResponse(get, symbol, p)
		attempt := httpx.Attempt{N: len(result.Attempts) + 1, Source: "yfinance", ElapsedMS: int(max(0, options.Clock().Sub(start)).Round(time.Millisecond).Milliseconds())}
		if err != nil || response == nil || response.StatusCode <= 0 || strings.Contains(response.Body, transportFailure) {
			attempt.Kind = httpx.Network
			if err != nil {
				attempt.Kind = yahooFailureKind(err)
			}
			result.Attempts = append(result.Attempts, attempt)
			return httpx.NewError("Yahoo chart request failed", attempt.Kind)
		}
		attempt.Status = response.StatusCode
		if response.StatusCode != 200 {
			e := httpx.StatusError(response.StatusCode, fmt.Sprintf("Yahoo chart HTTP %d", response.StatusCode), "")
			attempt.Kind = e.Kind
			result.Attempts = append(result.Attempts, attempt)
			return e
		}
		result.Attempts = append(result.Attempts, attempt)
		body = response.Body
		return nil
	})
	return body, err
}

func yahooFailureKind(err error) httpx.Kind {
	switch kindOf(err) {
	case ErrRateLimited:
		return httpx.HTTP429
	case ErrTimeout:
		return httpx.Timeout
	case ErrNetwork:
		return httpx.Network
	case ErrEmpty:
		return httpx.Empty
	}
	kind, _ := httpx.Classify(err)
	return kind
}

func (s *liveSource) Calendar(symbol string) (*models.Calendar, error) {
	lang, region := config.Get().GetLocale()
	params := url.Values{}
	params.Set("modules", "calendarEvents")
	params.Set("corsDomain", "finance.yahoo.com")
	params.Set("formatted", "false")
	params.Set("lang", lang)
	params.Set("region", region)
	response, err := s.get(quoteSummaryURL+symbol, params)
	if err == nil {
		err = statusError(response)
	}
	if err != nil {
		return nil, s.explain(fmt.Errorf("failed to fetch calendar data: %w", err))
	}
	calendar, err := parseCalendar(response.Body)
	return calendar, s.explain(err)
}

func (s *liveSource) SearchNews(p models.SearchParams) ([]models.SearchNews, error) {
	query, err := search.New(search.WithClient(s.client))
	if err != nil {
		return nil, err
	}
	defer query.Close()
	result, err := query.SearchWithParams(p)
	if err != nil {
		return nil, s.explain(err)
	}
	return result.News, nil
}
