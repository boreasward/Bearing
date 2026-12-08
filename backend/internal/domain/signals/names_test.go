package signals_test

import (
	"slices"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/domain/signals"
)

// The one list of signal kinds and names: buy kinds first, as the pages and the weekly summary order them.
func TestKindsAndNames(t *testing.T) {
	var got []string
	for _, kind := range signals.Kinds() {
		got = append(got, kind+"="+signals.NameOf(kind))
	}
	want := []string{"pullback_end=回调结束", "range_breakout=整理突破", "oversold_base=超跌企稳", "trend_break=趋势破坏", "weakening=形态走弱"}
	if !slices.Equal(got, want) {
		t.Errorf("got %v", got)
	}
	if name := signals.NameOf("unknown_kind"); name != "unknown_kind" {
		t.Errorf("an unknown kind is named %q", name)
	}
}
