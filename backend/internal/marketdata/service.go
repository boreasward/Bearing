package marketdata

import (
	"context"
	"path/filepath"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/marketdata/collect"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/fred"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/nasdaq"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/sec"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/universe"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/yahoo"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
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

// NewService wires the real sources and database; the returned function releases them. Relative paths are taken from
// the repository root, where the Python service runs.
func NewService(cfg config.Config, assistant config.Assistant, credentials config.Credentials) (collect.Service, func(), error) {
	root, err := config.RepoRoot()
	if err != nil {
		return collect.Service{}, nil, err
	}
	under := func(path string) string {
		if path == "" || filepath.IsAbs(path) {
			return path
		}
		return filepath.Join(root, path)
	}
	market, err := yahoo.New(yahoo.Options{})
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
		return collect.Datasources{
			Bars: market, News: market, Calendar: market,
			StoredBars: collect.ReadStoredBars(transaction),
			Nasdaq:     &nasdaq.Client{},
			Universe:   loadUniverse,
			SEC: sec.New(sec.Options{EvidenceDir: filepath.Join(root, ".local/us-workbench/sec-evidence"),
				UserAgent: credentials.SECUserAgent}),
			SectorGroups: collect.SectorGroupsFrom(root),
			Texts: collect.TextSettings{Dir: under(assistant.FilingsDir),
				MonitorStateDir: under(assistant.SECMonitorStateDir), Known: collect.ReadFiledTexts(transaction)},
			FRED:  &fred.Client{APIKey: credentials.FREDAPIKey},
			Sleep: time.Sleep,
		}, nil
	}
	service := collect.Service{Datasources: sources, Deps: deps,
		Settings: collect.Settings{CollectWorkers: assistant.V3.CollectWorkers, SecWorkers: assistant.V3.SecWorkers}}
	return service, func() {
		market.Close()
		store.close()
	}, nil
}
