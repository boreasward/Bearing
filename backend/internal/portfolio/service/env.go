// Package service holds the portfolio service's business functions. They read through a transaction the caller opened
// and never open one themselves.
package service

import (
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/portfolio/repository"
)

// Env is what a page request is bound to (toolsurface.env as the pages build it): the trading session of the latest
// successful run, the data cutoff and the configuration read for this request.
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

// NewEnv binds a request to session: the configuration is read, the cutoff is now.
func (c Clock) NewEnv(session basis.Date) (Env, error) {
	cfg, err := c.Assistant()
	if err != nil {
		var fault *config.Fault
		if errors.As(err, &fault) {
			return Env{}, err // 500
		}
		return Env{}, pyapi.New(err.Error()) // load_config raises ValueError, which the routes answer as 400
	}
	return Env{Session: session, CutoffAt: c.Now().UTC(), Cfg: cfg}, nil
}

// WebEnv is deps.web_env: without a successful run the error is no_run (404).
func (c Clock) WebEnv(db *gorm.DB) (Env, error) {
	session, err := repository.LatestSession(db)
	if err != nil {
		return Env{}, err
	}
	if session == nil {
		return Env{}, pyapi.New("no_run")
	}
	return c.NewEnv(*session)
}
