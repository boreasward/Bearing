package marketdata

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/security"
	"github.com/boreasward/Bearing/backend/internal/marketdata/collect"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/fred"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/nasdaq"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/sec"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/yahoo"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/marketdata/repository"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/universe"
)

// database connects on first use and keeps trying: the service starts, and answers its health check, without one.
type database struct {
	url  string
	mu   sync.Mutex
	conn *gorm.DB
}

func (d *database) open() (*gorm.DB, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.url == "" {
		return nil, &collect.UnavailableError{Reason: "未配置 INVESTMENT_ASSISTANT_DATABASE_URL"}
	}
	if d.conn == nil {
		conn, err := db.Open(d.url)
		if err != nil {
			return nil, &collect.UnavailableError{Reason: "数据库不可达"} // never the URL
		}
		d.conn = conn
	}
	return d.conn, nil
}

func (d *database) close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.conn != nil {
		if pool, err := d.conn.DB(); err == nil {
			_ = pool.Close()
		}
		d.conn = nil
	}
}

// Load reads the configuration and the credentials of one request.
type Load func() (config.Assistant, config.Credentials, error)

// NewService wires the real sources and database; the returned function releases them. load is asked at each request,
// so a changed configuration file or credential takes effect without a restart. The repository's own files are found
// from its root; configured directories are taken as written, a relative one from the working directory.
func NewService(cfg config.Config, load Load) (collect.Service, func(), error) {
	return newService(cfg, load, yahoo.Options{}, feed.Options{})
}

func newService(cfg config.Config, load Load, yahooOptions yahoo.Options, tiingoOptions feed.Options) (collect.Service, func(), error) {
	root, err := config.RepoRoot()
	if err != nil {
		return collect.Service{}, nil, err
	}
	market, err := yahoo.New(yahooOptions)
	if err != nil {
		return collect.Service{}, nil, err
	}
	store := &database{url: cfg.DatabaseURL}
	loadUniverse := func() (collect.UniverseRange, error) {
		found, err := universe.Load(filepath.Join(root, universe.DefaultPath))
		return collect.UniverseRange(found), err
	}
	deps := func() (collect.Deps, error) {
		conn, err := store.open()
		if err != nil {
			return collect.Deps{}, err
		}
		_, credentials, err := load()
		if err != nil {
			return collect.Deps{}, err
		}
		out := collect.NewDeps(conn)
		out.LoadUniverse, out.FREDAPIKey = loadUniverse, credentials.FREDAPIKey
		return out, nil
	}
	transaction := func(ctx context.Context, fn func(*gorm.DB) error) error {
		d, err := deps()
		if err != nil {
			return err
		}
		return d.Transaction(ctx, fn)
	}
	sources := func() (collect.Datasources, error) {
		assistant, credentials, err := load()
		if err != nil {
			return collect.Datasources{}, err
		}
		storedBars := collect.ReadStoredBars(transaction)
		legacy := collect.NewLegacyBars(market, collect.LegacyBarsOptions{
			SectorETFs: assistant.V3.SectorETFs, Calendar: legacyUSCalendar(root),
			Key: credentials.TiingoAPIKey, Tiingo: tiingoOptions, StoredBars: storedBars,
			ReadProfile: func(ctx context.Context, id security.ID) (*model.Profile, error) {
				conn, err := store.open()
				if err != nil {
					return nil, err
				}
				return repository.LoadProfile(conn.WithContext(ctx), id)
			},
		})
		return collect.Datasources{
			Bars: market, News: market, Calendar: market, LegacyBars: legacy,
			StoredBars: storedBars,
			Nasdaq:     &nasdaq.Client{},
			Universe:   loadUniverse,
			SEC: sec.New(sec.Options{EvidenceDir: filepath.Join(root, ".local/us-workbench/sec-evidence"),
				UserAgent: credentials.SECUserAgent}),
			SectorGroups: collect.SectorGroupsFrom(root),
			Texts: collect.TextSettings{Dir: assistant.FilingsDir, MonitorStateDir: assistant.SECMonitorStateDir,
				Known: collect.ReadFiledTexts(transaction)},
			FRED:  &fred.Client{APIKey: credentials.FREDAPIKey},
			Sleep: time.Sleep,
		}, nil
	}
	foundationSources := func(cfg collect.FoundationConfig) (collect.FoundationSources, error) {
		_, credentials, err := load()
		if err != nil {
			return collect.FoundationSources{}, err
		}
		return collect.NewFoundationSources(cfg, credentials)
	}
	service := collect.Service{Datasources: sources, Deps: deps, FoundationRoot: root, FoundationSources: foundationSources, ReadSettings: func() (collect.Settings, error) {
		assistant, _, err := load()
		return collect.Settings{CollectWorkers: assistant.V3.CollectWorkers, SecWorkers: assistant.V3.SecWorkers}, err
	}}
	return service, func() {
		market.Close()
		store.close()
	}, nil
}

func legacyUSCalendar(root string) security.Calendar {
	data, err := os.ReadFile(filepath.Join(root, "config", "calendars", "us.json"))
	if err == nil {
		calendar, err := security.ParseCalendarJSON(data)
		if err == nil && calendar.Market == security.MarketUS && len(calendar.Sources) > 0 {
			return calendar
		}
	}
	// Legacy collection can use the old Yahoo prices while the foundation records unverified calendar coverage.
	return security.Calendar{}
}
