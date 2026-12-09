package service

import (
	"cmp"
	"context"
	"path/filepath"

	"github.com/boreasward/Bearing/backend/internal/clients"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
)

// preflight runs under the lock and before anything is written: this process's database answers, research and
// portfolio are there, and every service that answers is on the same database. The agent and marketdata may be away:
// the session then fails, and the facts run works with what is stored.
func (d Deps) preflight(ctx context.Context, collect bool) error {
	if d.DB == nil {
		return &Unavailable{Reason: cmp.Or(d.DBMissing, "数据库不可达")}
	}
	own, err := db.Fingerprint(d.DB.WithContext(ctx))
	if err != nil {
		return &Unavailable{Reason: "数据库不可达"} // never the address
	}
	checked := []struct {
		name   string
		needed bool
	}{{"research", true}, {"portfolio", true}, {"agent", false}, {"marketdata", false}}
	for _, service := range checked {
		if service.name == "marketdata" && !collect {
			continue
		}
		address := d.Services[service.name]
		health, err := clients.Health(ctx, address)
		if err == nil && service.name == "agent" {
			switch {
			case health.RuntimeBase == nil:
				d.logf("preflight", "skipped", "agent: 没有报运行时目录")
			case !sameDir(*health.RuntimeBase, d.Base):
				return &RuntimeMismatch{Own: d.Base, Agent: *health.RuntimeBase}
			}
		}
		var theirs string
		if err == nil {
			theirs, err = clients.Fingerprint(ctx, address)
		}
		switch {
		case err != nil && ctx.Err() != nil:
			return ctx.Err()
		case err != nil && service.needed:
			d.logf("preflight", "failed", "%s: %v", service.name, err)
			return &Unavailable{Reason: service.name + " 服务不可达"}
		case err != nil:
			d.logf("preflight", "skipped", "%s: %v", service.name, err)
		case theirs != own:
			return &Mismatch{Service: service.name}
		}
	}
	return nil
}

// sameDir says whether two spellings name the same directory: the same once cleaned, or the same once links are
// resolved (both have to exist for that).
func sameDir(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if a == b {
		return true
	}
	resolvedA, errA := filepath.EvalSymlinks(a)
	resolvedB, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && resolvedA == resolvedB
}
