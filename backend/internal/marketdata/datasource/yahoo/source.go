package yahoo

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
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

// historyBody shares the SDK's authentication and issues one explicit Chart GET. The SDK calls do not
// accept a context, so the worker retains its limiter slot until they exit. Only the caller records evidence
// in result, including a status-0 attempt when cancellation interrupts an in-flight GET.
func (s *liveSource) historyBody(ctx context.Context, symbol string, p models.HistoryParams, options feed.Options, result *feed.Result) (string, error) {
	type chartReply struct {
		body    string
		attempt httpx.Attempt
		err     error
	}
	var flight struct {
		sync.Mutex
		began *time.Time
	}
	done := make(chan chartReply, 1)
	go func() {
		var reply chartReply
		reply.err = options.RunLimited(ctx, "yfinance", func() error {
			get, err := s.authenticatedChartGetter()
			if err != nil {
				return err
			}
			start := options.Clock()
			flight.Lock()
			if err := ctx.Err(); err != nil {
				flight.Unlock()
				return err
			}
			flight.began = &start
			flight.Unlock()

			response, getErr := chartResponse(get, symbol, p)
			reply.body, reply.attempt, err = chartOutcome(response, getErr)
			reply.attempt.ElapsedMS = chartElapsedMS(start, options.Clock())
			return err
		})
		done <- reply
	}()

	record := func(attempt httpx.Attempt) {
		attempt.N, attempt.Source = len(result.Attempts)+1, "yfinance"
		result.Attempts = append(result.Attempts, attempt)
	}
	select {
	case reply := <-done:
		if ctx.Err() == nil {
			if reply.attempt.Status != 0 || reply.attempt.Kind != "" {
				record(reply.attempt)
			}
			return reply.body, reply.err
		}
	case <-ctx.Done():
	}
	err := ctx.Err()
	flight.Lock()
	began := flight.began
	flight.Unlock()
	if began != nil {
		kind, _ := httpx.Classify(err)
		record(httpx.Attempt{Kind: kind, ElapsedMS: chartElapsedMS(*began, options.Clock())})
	}
	return "", err
}

func (s *liveSource) authenticatedChartGetter() (getter, error) {
	if s.crumb == nil {
		return s.get, nil
	}
	crumb, err := s.crumb()
	if err != nil {
		return nil, httpx.NewError("Yahoo chart authentication failed", yahooFailureKind(err))
	}
	return func(address string, params url.Values) (*client.Response, error) {
		if crumb != "" {
			params.Set("crumb", crumb)
		}
		return s.chartGet(address, params)
	}, nil
}

func chartOutcome(response *client.Response, err error) (string, httpx.Attempt, error) {
	if err != nil || response == nil || response.StatusCode <= 0 || strings.Contains(response.Body, transportFailure) {
		kind := httpx.Network
		if err != nil {
			kind = yahooFailureKind(err)
		}
		return "", httpx.Attempt{Kind: kind}, httpx.NewError("Yahoo chart request failed", kind)
	}
	attempt := httpx.Attempt{Status: response.StatusCode}
	if response.StatusCode != 200 {
		failure := httpx.StatusError(response.StatusCode, fmt.Sprintf("Yahoo chart HTTP %d", response.StatusCode), "")
		attempt.Kind = failure.Kind
		return "", attempt, failure
	}
	return response.Body, attempt, nil
}

func chartElapsedMS(start, end time.Time) int {
	return int(max(0, end.Sub(start)).Round(time.Millisecond).Milliseconds())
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
