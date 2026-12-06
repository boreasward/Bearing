package main

import (
	"context"
	"strings"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
)

func TestRunRefusesNonLoopbackAddress(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, addr := range []string{"0.0.0.0:0", ":0", "192.0.2.1:8791"} {
		err := run(ctx, config.Config{MarketdataAddr: addr})
		if err == nil || !strings.Contains(err.Error(), "loopback") {
			t.Errorf("%s: err = %v", addr, err)
		}
	}
}
