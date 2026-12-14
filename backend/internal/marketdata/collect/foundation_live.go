//go:build live

package collect

import (
	"context"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/security"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

// IndexRoute is limited to vendors with a mapping in the production seed.
func (cfg FoundationConfig) IndexRoute(id security.ID) []string {
	seed := cfg.index(id)
	if seed == nil {
		return nil
	}
	var route []string
	for _, v := range foundationRoutes(id, false) {
		if seed.VendorSymbols[v] != "" {
			route = append(route, v)
		}
	}
	return route
}

// ProbeIndex runs the collector's actual retry and fallback policy in memory.
// Independently fetched candidate pairs cannot establish a successful switch.
func (f Foundation) ProbeIndex(ctx context.Context, id security.ID, span security.Span, now time.Time) (string, bool, []httpx.Attempt, error) {
	seed := f.Config.index(id)
	if seed == nil {
		return "", false, nil, httpx.NewError("missing index seed", httpx.Parse)
	}
	result := f.history(ctx, profileFromSeed(id, seed, now), true, span, now)
	batch := result.value.batch
	switched := result.fallback.Tried && result.backup && result.err == nil && batch.BarsComplete && len(batch.Bars) > 0 && len(batch.Gaps) == 0
	return result.source, switched, result.attempts, result.err
}
