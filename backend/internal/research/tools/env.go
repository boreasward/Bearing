// Package tools holds the research service's tools (toolsurface/{reads,watchlist,planning}.py): what the agent reads
// about the market and the watchlist, and the writes research owns. Everything is cut at the session and cutoff of the
// request. The agent checks the names, the argument names and types and the mode before it calls.
package tools

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/clients/marketdata"
	portfolioclient "github.com/boreasward/Bearing/backend/internal/clients/portfolio"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/identity"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/research/facts"
)

// Env is what a tool call is bound to, with the services it may ask.
type Env struct {
	Session  basis.Date
	CutoffAt time.Time
	Cfg      config.Assistant

	Mode         string
	Origin       string
	AgentSession string
	KnownRefs    []string

	Now        func() time.Time
	Portfolio  portfolioclient.Client
	Marketdata marketdata.Client
}

func (e Env) asOf() facts.AsOf {
	return facts.AsOf{Session: e.Session.Time(), Cutoff: e.CutoffAt, Config: e.Cfg}
}

// refused is `raise ValueError(message)`.
func refused(message string) error { return pyapi.New(message) }

func badArgument(message string) error { return refused("invalid_argument: " + message) }

// readOnly runs work in one read-only transaction (env.read).
func readOnly(ctx context.Context, db *gorm.DB, work func(tx *gorm.DB) (any, error)) (out any, err error) {
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) (err error) {
		out, err = work(tx)
		return err
	}, &sql.TxOptions{ReadOnly: true})
	return out, err
}

func stringArg(args pyapi.Object, name string) (string, bool) {
	value, ok := args.Decoded(name).(string)
	return value, ok
}

// tickerArg is normalize_ticker.
func tickerArg(args pyapi.Object, name string) (string, error) {
	text, _ := stringArg(args, name)
	ticker, ok := identity.Ticker(text)
	if !ok {
		return "", refused("invalid_ticker")
	}
	return ticker, nil
}

// intArg is _int_arg: an integer between lo and hi, fallback when the argument is not given.
func intArg(args pyapi.Object, name string, fallback, lo, hi int64) (int64, error) {
	if !args.Has(name) {
		return fallback, nil
	}
	value, ok := pyapi.Int(args.Raw(name))
	if !ok || !value.IsInt64() || value.Int64() < lo || value.Int64() > hi {
		return 0, badArgument(fmt.Sprintf("%s 必须是 %d–%d 之间的整数", name, lo, hi))
	}
	return value.Int64(), nil
}
