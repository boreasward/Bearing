package sec

import (
	"context"
	"strings"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

var _ feed.Directory = (*Edgar)(nil)

// Lookup resolves a ticker through the shared SEC company directory. That directory supplies a name and
// ticker. Exchange, trading currency and asset type require evidence from another source.
func (e *Edgar) Lookup(ctx context.Context, req feed.Request) (feed.Metadata, error) {
	var result feed.Metadata
	if _, _, err := req.Identity(); err != nil {
		return result, err
	}
	if req.Market != "US" || req.AssetType != "stock" {
		return result, feed.Invalid("unsupported SEC market or asset type")
	}
	symbol := strings.ReplaceAll(strings.ToUpper(req.Symbol), ".", "-")
	var trace Trace
	ciks, names, err := e.loadCompanyTickers(ctx, &trace, false)
	for _, outcome := range trace.Outcomes {
		for _, attempt := range outcome.Attempts {
			attempt.Source, attempt.N = "sec", len(result.Attempts)+1
			result.Attempts = append(result.Attempts, attempt)
		}
	}
	if err != nil {
		if kind, _ := httpx.Classify(err); kind == httpx.Parse {
			return result, directoryError(result.Attempts, "invalid SEC ticker directory", kind)
		}
		return result, err
	}
	if ciks[symbol] <= 0 {
		return result, directoryError(result.Attempts, "SEC ticker not found", httpx.Empty)
	}
	result.Name, result.Symbol, result.Market = names[symbol], symbol, "US"
	return result, nil
}

func directoryError(attempts []httpx.Attempt, message string, kind httpx.Kind) error {
	result := feed.Result{Attempts: attempts}
	return result.ResponseError(message, kind)
}
