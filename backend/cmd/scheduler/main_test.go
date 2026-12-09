package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
)

const database = "postgresql://test@127.0.0.1:55433/workbench_test_p5"

func TestSchedulerRefusesNonLoopback(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, addr := range []string{"0.0.0.0:0", ":0", "192.0.2.1:8795"} {
		err := run(ctx, config.Config{SchedulerAddr: addr, DatabaseURL: database})
		if err == nil || !strings.Contains(err.Error(), "loopback") {
			t.Errorf("%s: err = %v", addr, err)
		}
	}
}

func TestRunRefusesToStartWithoutADatabase(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := run(ctx, config.Config{SchedulerAddr: "127.0.0.1:0"})
	if err == nil || !strings.Contains(err.Error(), "INVESTMENT_ASSISTANT_DATABASE_URL") {
		t.Fatalf("err = %v", err)
	}
}

func TestSchedulerDefaultAddressAndHealth(t *testing.T) {
	t.Setenv("IA_SCHEDULER_ADDR", "")
	cfg, err := config.Load(os.DevNull)
	if err != nil || cfg.SchedulerAddr != "127.0.0.1:8795" {
		t.Fatalf("%q %v", cfg.SchedulerAddr, err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_ = listener.Close()
	if os.Getenv("INVESTMENT_ASSISTANT_TEST_DATABASE_URL") == "" {
		t.Skip("INVESTMENT_ASSISTANT_TEST_DATABASE_URL not set")
	}
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() {
		ended <- run(ctx, config.Config{SchedulerAddr: address,
			DatabaseURL: os.Getenv("INVESTMENT_ASSISTANT_TEST_DATABASE_URL")})
	}()
	var body []byte
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if response, err := http.Get("http://" + address + "/internal/healthz"); err == nil {
			body, _ = io.ReadAll(response.Body)
			_ = response.Body.Close()
			break
		}
	}
	cancel()
	var health struct {
		Status      string
		RuntimeBase string `json:"runtime_base"`
	}
	if err := <-ended; err != nil || json.Unmarshal(body, &health) != nil || health.Status != "ok" ||
		!filepath.IsAbs(health.RuntimeBase) {
		t.Errorf("%q %v", body, err)
	}
}
