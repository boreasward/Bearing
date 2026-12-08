// Package view builds what the research pages show, from its own queries: the tables are written by the daily job, which
// is still Python. Functions read through a transaction the caller opened.
package view

import (
	"encoding/json"
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
)

// Env is what a page request is bound to: the trading session of the latest successful run, the data cutoff and the
// configuration read for this request.
type Env struct {
	Session  basis.Date
	CutoffAt time.Time
	Cfg      config.Assistant
}

// Clock and configuration of the process.
type Clock struct {
	Now       func() time.Time
	Assistant func() (config.Assistant, error)
}

// Config reads the configuration of one request; a bad file is a 400, as load_config's ValueError is, and one that
// cannot be read at all is a 500.
func (c Clock) Config() (config.Assistant, error) {
	cfg, err := c.Assistant()
	if err != nil {
		var fault *config.Fault
		if errors.As(err, &fault) {
			return config.Assistant{}, err
		}
		return config.Assistant{}, pyapi.New(err.Error())
	}
	return cfg, nil
}

// WebEnv is deps.web_env: without a successful run the error is no_run (404).
func (c Clock) WebEnv(db *gorm.DB) (Env, error) {
	run, err := LatestOKRun(db)
	if err != nil {
		return Env{}, err
	}
	cfg, err := c.Config()
	if err != nil {
		return Env{}, err
	}
	return Env{Session: run.Session, CutoffAt: c.Now().UTC(), Cfg: cfg}, nil
}

// Run is the part of a daily run the pages read.
type Run struct {
	RunID   string
	Session basis.Date
	Market  json.RawMessage
}

// LatestOKRun is facts_repo.latest_ok_run; there being none is no_run.
func LatestOKRun(tx *gorm.DB) (Run, error) {
	var rows []Run
	err := tx.Raw("SELECT run_id, session, market FROM v3_runs WHERE status = 'ok' ORDER BY created_at DESC, id DESC LIMIT 1").
		Scan(&rows).Error
	if err != nil {
		return Run{}, err
	}
	if len(rows) == 0 {
		return Run{}, pyapi.New("no_run")
	}
	return rows[0], nil
}
