package main

import (
	"context"
	"os"
	"path/filepath"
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

// The collectors reach Yahoo, Nasdaq and the SEC through the proxy of the repository's .env, where Python reads it
// (load_dotenv); the LaunchAgent template carries none.
func TestProxyFromEnvFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "env")
	if err := os.WriteFile(file, []byte("HTTPS_PROXY=http://127.0.0.1:9\nNO_PROXY=a\nOTHER=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"HTTPS_PROXY", "NO_PROXY", "OTHER"} {
		t.Setenv(key, "") // restored afterwards
		os.Unsetenv(key)
	}
	t.Setenv("NO_PROXY", "kept")
	if err := adoptProxy(file); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("HTTPS_PROXY") != "http://127.0.0.1:9" || os.Getenv("NO_PROXY") != "kept" {
		t.Errorf("%q %q", os.Getenv("HTTPS_PROXY"), os.Getenv("NO_PROXY"))
	}
	if _, set := os.LookupEnv("OTHER"); set {
		t.Error("only the proxy variables are adopted")
	}
}
