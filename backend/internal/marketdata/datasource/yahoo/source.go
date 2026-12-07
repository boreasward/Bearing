package yahoo

import (
	"fmt"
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
	client *client.Client
	get    getter
}

// newLiveSource sets up the one authentication of a Client.
func newLiveSource(shared *client.Client, authenticate func(*client.Client) getter) *liveSource {
	return &liveSource{client: shared, get: authenticate(shared)}
}

// crumbGetter is go-yfinance's crumb-authenticated GET.
func crumbGetter(shared *client.Client) getter { return client.NewAuthManager(shared).GetWithCrumb }

// explain probes Yahoo once when a failure is of no known kind.
func (s *liveSource) explain(err error) error {
	if err == nil || kindOf(err) != nil || s.client == nil {
		return err
	}
	response, probeErr := s.client.Get(probeURL, nil)
	return withProbe(err, response, probeErr)
}

func (s *liveSource) History(symbol string, p models.HistoryParams) ([]models.Bar, error) {
	response, err := s.get(chartURL+symbol, chartParams(p))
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
