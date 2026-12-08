package collect

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/marketdata/repository"
)

// UnavailableError: the database or its schema is not ready (HTTP 503). Never shown as an empty result.
type UnavailableError struct{ Reason string }

func (e *UnavailableError) Error() string { return e.Reason }

// workbenchTables must exist before anything is collected (core/schema.py).
var workbenchTables = []string{"price_bars", "news_items", "news_item_tickers", "filings", "earnings_dates",
	"watchlist_items", "macro_observations"}

// Deps is what the orchestration needs from outside. NewDeps fills the database steps.
type Deps struct {
	// Transaction runs fn in one transaction: committed when it returns nil.
	Transaction func(context.Context, func(*gorm.DB) error) error
	// Ready reports whether the schema is there.
	Ready func(context.Context) error
	// Lock takes the families' session locks in order and returns what releases them.
	Lock func(context.Context, []string) (func(), error)
	// WriteRuns appends every fetch run in one transaction and returns them with their ids.
	WriteRuns    func(context.Context, []model.FetchRun) ([]model.FetchRun, error)
	LoadUniverse func() (UniverseRange, error)
	FREDAPIKey   string
	Sleep        func(time.Duration)
	Clock        func() time.Time // wall time of data_fetch_runs
}

// NewDeps is the database side of Deps over conn.
func NewDeps(conn *gorm.DB) Deps {
	transaction := func(ctx context.Context, fn func(*gorm.DB) error) error {
		err := conn.WithContext(ctx).Transaction(fn)
		if err != nil && unreachable(conn) {
			return &UnavailableError{Reason: "数据库不可达"}
		}
		return err
	}
	return Deps{
		Transaction: transaction,
		Ready: func(ctx context.Context) error {
			var missing []string
			for _, table := range workbenchTables {
				var found bool
				if err := conn.WithContext(ctx).Raw("SELECT to_regclass(?) IS NOT NULL", table).Scan(&found).Error; err != nil {
					return &UnavailableError{Reason: "数据库不可达"}
				}
				if !found {
					missing = append(missing, table)
				}
			}
			if len(missing) > 0 {
				return &UnavailableError{Reason: "工作台数据表未就绪（需执行迁移 002、011、016、017、018）：" +
					strings.Join(missing, ", ")}
			}
			return nil
		},
		Lock: func(ctx context.Context, families []string) (func(), error) { return lockFamilies(ctx, conn, families) },
		WriteRuns: func(ctx context.Context, rows []model.FetchRun) ([]model.FetchRun, error) {
			written := make([]model.FetchRun, 0, len(rows))
			err := transaction(ctx, func(tx *gorm.DB) error {
				for _, row := range rows {
					stored, err := repository.InsertFetchRun(tx, row)
					if err != nil {
						return err
					}
					written = append(written, stored)
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
			return written, nil
		},
		Sleep: time.Sleep,
		Clock: func() time.Time { return time.Now().UTC() },
	}
}

func unreachable(conn *gorm.DB) bool {
	pool, err := conn.DB()
	if err != nil {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return pool.PingContext(ctx) != nil
}

// lockKey is the session-lock key of a data family, the same one Python takes, so the two never collect a family at
// the same time.
func lockKey(family string) string { return "data_family:" + family }

// lockFamilies holds every family's session lock on one dedicated connection, taken in the given order and released in
// reverse. A blocked acquire waits. A session that cannot be proved clean is closed so its locks die with it, never
// returned to the pool still holding one.
func lockFamilies(ctx context.Context, conn *gorm.DB, families []string) (func(), error) {
	pool, err := conn.DB()
	if err != nil {
		return nil, &UnavailableError{Reason: "数据库不可达"}
	}
	session, err := pool.Conn(ctx)
	if err != nil {
		return nil, &UnavailableError{Reason: "数据库不可达"}
	}
	for _, family := range families {
		if _, err := session.ExecContext(ctx, "SELECT pg_advisory_lock(hashtext($1))", lockKey(family)); err != nil {
			discard(session) // earlier locks may be held and the session may be unusable
			return nil, err
		}
	}
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		for i := len(families) - 1; i >= 0; i-- {
			var released bool
			err := session.QueryRowContext(ctx, "SELECT pg_advisory_unlock(hashtext($1))", lockKey(families[i])).
				Scan(&released)
			if err != nil || !released {
				discard(session)
				return
			}
		}
		_ = session.Close() // back to the pool
	}, nil
}

// discard closes the physical connection instead of returning it to the pool.
func discard(session *sql.Conn) {
	_ = session.Raw(func(any) error { return driver.ErrBadConn })
	_ = session.Close()
}
