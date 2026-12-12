package main

import (
	"context"
	"strings"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
)

const database = "postgresql://test@127.0.0.1:55433/workbench_test_p4"

func TestAgentAddrMustBeLoopback(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, addr := range []string{"0.0.0.0:8794", ":0", "192.0.2.1:8794"} {
		err := run(ctx, config.Config{AgentAddr: addr, DatabaseURL: database})
		if err == nil || !strings.Contains(err.Error(), "loopback") || !strings.Contains(err.Error(), "IA_AGENT_ADDR") {
			t.Errorf("%s: err = %v", addr, err)
		}
	}
}

func TestRunRefusesToStartWithoutADatabase(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := run(ctx, config.Config{AgentAddr: "127.0.0.1:0"})
	if err == nil || !strings.Contains(err.Error(), "INVESTMENT_ASSISTANT_DATABASE_URL") {
		t.Fatalf("err = %v", err)
	}
}

func TestPiVariablesAdoptsRuntimeAndProxyKeys(t *testing.T) {
	for _, key := range []string{
		"INVESTMENT_ASSISTANT_PI_BIN",
		"INVESTMENT_ASSISTANT_PI_DIR",
		"INVESTMENT_ASSISTANT_AGY_BIN",
		"INVESTMENT_ASSISTANT_AGY_HOME",
		"HTTPS_PROXY",
		"no_proxy",
	} {
		if !piVariables(key) {
			t.Errorf("expected piVariables(%q) = true", key)
		}
	}
	for _, key := range []string{"INVESTMENT_ASSISTANT_DATABASE_URL", "FRED_API_KEY", "SERVER_PWD"} {
		if piVariables(key) {
			t.Errorf("expected piVariables(%q) = false", key)
		}
	}
}
