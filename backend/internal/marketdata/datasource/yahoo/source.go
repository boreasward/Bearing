package yahoo

import (
	"fmt"

	"github.com/wnjoon/go-yfinance/pkg/client"
	"github.com/wnjoon/go-yfinance/pkg/models"
	"github.com/wnjoon/go-yfinance/pkg/search"
	"github.com/wnjoon/go-yfinance/pkg/ticker"
)

// source is what this package needs from go-yfinance; tests put a fake behind it.
type source interface {
	History(symbol string, p models.HistoryParams) ([]models.Bar, error)
	Calendar(symbol string) (*models.Calendar, error)
	SearchNews(p models.SearchParams) ([]models.SearchNews, error)
}

// probeURL is the smallest search request: it needs no cookie or crumb, so only a real failure changes its status.
const probeURL = "https://query2.finance.yahoo.com/v1/finance/search?q=SPY&quotesCount=0&newsCount=0&listsCount=0"

// liveSource asks Yahoo over one shared HTTP client; tickers and searches are made per request.
type liveSource struct {
	client *client.Client
	get    getter // set by tests; nil means the crumb-authenticated GET of client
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
	get := s.get
	if get == nil {
		get = client.NewAuthManager(s.client).GetWithCrumb
	}
	response, err := get(chartURL+symbol, chartParams(p))
	if err == nil {
		err = statusError(response)
	}
	if err != nil {
		return nil, s.explain(fmt.Errorf("failed to fetch history: %w", err))
	}
	bars, err := parseChart(symbol, response.Body)
	return bars, s.explain(err)
}

func (s *liveSource) Calendar(symbol string) (*models.Calendar, error) {
	t, err := ticker.New(symbol, ticker.WithClient(s.client))
	if err != nil {
		return nil, err
	}
	defer t.Close()
	calendar, err := t.Calendar()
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
