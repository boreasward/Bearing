package facts

import (
	"encoding/json"
	"fmt"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
)

// observationsOf decodes stored financial facts.
func observationsOf(payloads []json.RawMessage) ([]indicators.Observation, error) {
	out := make([]indicators.Observation, len(payloads))
	for i, payload := range payloads {
		if err := json.Unmarshal(payload, &out[i]); err != nil {
			return nil, fmt.Errorf("financial observation: %w", err)
		}
	}
	return out, nil
}
