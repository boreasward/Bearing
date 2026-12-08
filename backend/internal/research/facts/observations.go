package facts

import (
	"encoding/json"
	"log/slog"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
)

// observationsOf decodes stored financial facts. A row that cannot be read is left out, as financial_series leaves
// out one with a bad value or date: the others still count.
func observationsOf(payloads []json.RawMessage) []indicators.Observation {
	out := make([]indicators.Observation, 0, len(payloads))
	for _, payload := range payloads {
		var found indicators.Observation
		if err := json.Unmarshal(payload, &found); err != nil {
			slog.Warn("a stored financial observation was left out", "error", err)
			continue
		}
		out = append(out, found)
	}
	return out
}
