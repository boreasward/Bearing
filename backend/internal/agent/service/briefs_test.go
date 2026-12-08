package service

import (
	"testing"

	"github.com/boreasward/Bearing/backend/internal/platform/golden"
)

func TestSplitBriefMatchesPython(t *testing.T) {
	for _, c := range golden.ContractCases(t, "brief", "brief.split.") {
		var markdown string
		c.Decode(t, &markdown)
		c.CheckExact(t, SplitBrief(markdown))
	}
}
