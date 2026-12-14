package collect

// What the internal API does (facts/collect.py's two entry points and facts/backtest_data.py's two upstream steps).

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/sec"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/marketdata/repository"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

// InvalidError is a request that names something that does not exist (HTTP 400).
type InvalidError struct{ Reason string }

func (e *InvalidError) Error() string { return e.Reason }

// Service assembles one request's collector.
type Service struct {
	// Datasources builds the sources of one request.
	Datasources func() (Datasources, error)
	// Deps gives the database side; an *UnavailableError when there is no database.
	Deps     func() (Deps, error)
	Settings Settings
	// ReadSettings, when set, gives the Settings of each request instead.
	ReadSettings func() (Settings, error)
	// Adapters is Registry unless a test replaces it.
	Adapters          func(Datasources) []Adapter
	FoundationRoot    string
	FoundationSources func(FoundationConfig) (FoundationSources, error)
}

func (s Service) adapters(ds Datasources) []Adapter {
	if s.Adapters != nil {
		return s.Adapters(ds)
	}
	return Registry(ds)
}

// Collect runs the families for one scope.
func (s Service) Collect(ctx context.Context, run Run, scope string, families []string, facts TargetFacts,
	explicit []string) ([]model.FetchRun, WriteStatus, error) {
	deps, err := s.Deps()
	if err != nil {
		return nil, WriteStatus{}, err
	}
	ds, err := s.Datasources()
	if err != nil {
		return nil, WriteStatus{}, err
	}
	settings := s.Settings
	if s.ReadSettings != nil {
		if settings, err = s.ReadSettings(); err != nil {
			return nil, WriteStatus{}, err
		}
	}
	c := Collector{Adapters: s.adapters(ds), Deps: deps, Settings: settings}
	for _, family := range families {
		if _, err := c.adapter(family); err != nil {
			return nil, WriteStatus{}, &InvalidError{Reason: err.Error()}
		}
	}
	switch scope {
	case "daily":
		return c.CollectFamilies(ctx, run, families, facts)
	case "screen_new_members":
		return c.CollectExtra(ctx, run, explicit, families)
	}
	return nil, WriteStatus{}, &InvalidError{Reason: "未知采集范围：" + scope}
}

// BacktestBars is one stock's whole history under the fetch policy; nothing is stored.
func (s Service) BacktestBars(ctx context.Context, ticker string, start, end time.Time) (BarRows, error) {
	ds, err := s.Datasources()
	if err != nil {
		return BarRows{}, err
	}
	ticker = strings.ToUpper(ticker)
	if ds.LegacyBars != nil {
		rows, err := ds.LegacyBars.Fetch(ctx, Request{Target: ticker, Start: start, End: end}, true)
		var failure *httpx.Error
		if errors.As(err, &failure) {
			copy := *failure
			copy.Target, copy.Attempts, copy.TotalMS = ticker, rows.Attempts, &rows.ElapsedMS
			err = &copy
		}
		return rows, err
	}
	fetched, err := httpx.Fetch(ctx, ticker, func() (BarRows, error) {
		return history(ctx, ds.Bars, ticker, start, end)
	}, httpx.Default(), ds.Sleep)
	if err != nil {
		return BarRows{}, err
	}
	if len(fetched.Value.Rows) == 0 {
		return BarRows{}, fmt.Errorf("no usable bars for %s", ticker)
	}
	return fetched.Value, nil
}

// Sectors is the outcome of classifying the unclassified stocks.
type Sectors struct {
	Added  []string
	Groups map[string]string
	Failed map[string]string
}

// BacktestSectors asks SEC for the stocks with no classification row and appends one row each; one failure leaves
// that stock unclassified and the others go on.
func (s Service) BacktestSectors(ctx context.Context, tickers []string, now time.Time) (Sectors, error) {
	out := Sectors{Added: []string{}, Groups: map[string]string{}, Failed: map[string]string{}}
	deps, err := s.Deps()
	if err != nil {
		return out, err
	}
	var wanted []string
	for _, ticker := range tickers {
		if ticker = strings.ToUpper(ticker); !slices.Contains(wanted, ticker) {
			wanted = append(wanted, ticker)
		}
	}
	var known map[string]model.Sector
	err = deps.Transaction(ctx, func(tx *gorm.DB) error {
		known, err = repository.LatestSectors(tx, wanted, now)
		return err
	})
	if err != nil {
		return out, err
	}
	ds, err := s.Datasources() // one source for the run: the SEC ticker table is read once
	if err != nil {
		return out, err
	}
	groups, overrides, err := ds.SectorGroups()
	if err != nil {
		return out, err
	}
	for _, ticker := range wanted {
		if _, classified := known[ticker]; classified {
			continue
		}
		var trace sec.Trace
		answer, err := ds.SEC.SIC(ctx, &trace, ticker)
		var group *string
		if err == nil {
			group = ClassifySector(answer.Code, ticker, groups, overrides)
			err = deps.Transaction(ctx, func(tx *gorm.DB) error {
				_, err := repository.InsertSector(tx, model.Sector{Ticker: ticker, SIC: answer.Code,
					SICDescription: answer.Description, Group: group, Source: "sec", FetchedAt: now})
				return err
			})
		}
		var unavailable *UnavailableError
		if errors.As(err, &unavailable) {
			return out, err
		}
		if err != nil {
			out.Failed[ticker] = httpx.SanitizeReason(err.Error())
			continue
		}
		out.Added = append(out.Added, ticker)
		if group != nil {
			out.Groups[ticker] = *group
		}
	}
	return out, nil
}
