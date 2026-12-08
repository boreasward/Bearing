package view

import (
	"slices"

	"github.com/boreasward/Bearing/backend/internal/domain/signals"
)

// instructionKinds are the next-session actions that sell.
var instructionKinds = map[string]bool{"stop_hit_unresolved": true, "sell_next_open": true, "target_sell": true}

// buyRank is the position of a buy signal kind, -1 when it is not one.
func buyRank(kind string) int { return slices.Index(signals.BuyKinds, kind) }
