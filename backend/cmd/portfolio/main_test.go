package main

import (
	"context"
	"strings"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
)

const database = "postgresql://test@127.0.0.1:55433/workbench_test_p12"

func TestRunRefusesNonLoopbackAddress(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, addr := range []string{"0.0.0.0:0", ":0", "192.0.2.1:8793"} {
		err := run(ctx, config.Config{PortfolioAddr: addr, DatabaseURL: database})
		if err == nil || !strings.Contains(err.Error(), "loopback") {
			t.Errorf("%s: err = %v", addr, err)
		}
	}
}

func TestRunRefusesToStartWithoutADatabase(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := run(ctx, config.Config{PortfolioAddr: "127.0.0.1:0"})
	if err == nil || !strings.Contains(err.Error(), "INVESTMENT_ASSISTANT_DATABASE_URL") {
		t.Fatalf("err = %v", err)
	}
}
