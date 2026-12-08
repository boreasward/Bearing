package service_test

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/scheduler/service"
)

func TestSetupFromConfiguration(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "assistant.json")
	if err := os.WriteFile(path, []byte(`{"v3": {"briefs_dir": "`+dir+`/run/briefs"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{AssistantConfigPath: path, ResearchAddr: "127.0.0.1:1", PortfolioAddr: "127.0.0.1:2",
		AgentAddr: "127.0.0.1:3", MarketdataAddr: "127.0.0.1:4"}
	deps, err := service.Setup(cfg, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if deps.Base != filepath.Join(dir, "run") || deps.BriefsDir != filepath.Join(dir, "run", "briefs") ||
		deps.Services["research"] != "http://127.0.0.1:1" || deps.Services["portfolio"] != "http://127.0.0.1:2" ||
		deps.Services["agent"] != "http://127.0.0.1:3" || deps.Services["marketdata"] != "http://127.0.0.1:4" ||
		deps.Research == nil || deps.Portfolio == nil || deps.Agent == nil || deps.Notify == nil {
		t.Errorf("%+v", deps)
	}
}

// The environment hooks of the tests and the comparison exist only in a binary built for them.
func TestDefaultBuildIgnoresTheTestHooks(t *testing.T) {
	if service.TestHooks {
		t.Skip("built with -tags fakescript")
	}
	t.Setenv("IA_DAILY_NOW", "2026-11-05T03:30:00Z")
	t.Setenv("IA_NOTIFY_SINK", filepath.Join(t.TempDir(), "sink"))
	var log strings.Builder
	if _, ok, err := service.NowOverride(&log); ok || err != nil {
		t.Error(ok, err)
	}
	if _, ok := service.SinkOverride(&log); ok {
		t.Error("a sink in the default build")
	}
	if !strings.Contains(log.String(), "默认构建忽略 IA_DAILY_NOW") || !strings.Contains(log.String(), "默认构建忽略 IA_NOTIFY_SINK") {
		t.Errorf("%q", log.String())
	}
}

func TestTaggedBuildTakesTheHooks(t *testing.T) {
	if !service.TestHooks {
		t.Skip("needs -tags fakescript")
	}
	t.Setenv("IA_DAILY_NOW", "2026-11-05T11:30:00+08:00")
	t.Setenv("IA_NOTIFY_SINK", filepath.Join(t.TempDir(), "sink"))
	now, ok, err := service.NowOverride(io.Discard)
	if !ok || err != nil || now.UTC().Hour() != 3 {
		t.Error(now, ok, err)
	}
	if _, ok := service.SinkOverride(io.Discard); !ok {
		t.Error("no sink")
	}
	t.Setenv("IA_DAILY_NOW", "yesterday")
	if _, _, err := service.NowOverride(io.Discard); err == nil {
		t.Error("an unreadable moment is accepted")
	}
}
