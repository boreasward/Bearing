package config

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

func TestFoundationCredentials(t *testing.T) {
	for _, key := range []string{"TIINGO_API_KEY", "IA_CN_SOURCE_PROXY"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	missing, err := LoadCredentials(filepath.Join(t.TempDir(), "absent.env"))
	if err != nil || missing.TiingoAPIKey != "" || missing.CNSourceProxy != "" {
		t.Fatal("optional credentials", err)
	}
	path := filepath.Join(t.TempDir(), "fixture.env")
	for _, key := range []string{"fixture-file-1", "fixture-file-2"} {
		if err := os.WriteFile(path, []byte("TIINGO_API_KEY="+key+"\nIA_CN_SOURCE_PROXY=http://fixture-proxy:3128\n"), 0600); err != nil {
			t.Fatal(err)
		}
		c, err := LoadCredentials(path)
		if err != nil || c.TiingoAPIKey != key || c.CNSourceProxy != "http://fixture-proxy:3128" {
			t.Fatal("hot reload", err)
		}
	}
	t.Setenv("TIINGO_API_KEY", "fixture-env")
	c, err := LoadCredentials(path)
	if err != nil || c.TiingoAPIKey != "fixture-env" {
		t.Fatal("environment override", err)
	}
	f := httpx.StatusError(403, "echo fixture-env fixture-file-1 fixture-file-2", "")
	_, err = httpx.Fetch(context.Background(), "fixture", func() (int, error) { return 0, f }, httpx.Once(), nil)
	if strings.Contains(err.Error(), "fixture-env") || strings.Contains(err.Error(), "fixture-file-") {
		t.Fatal("credential leaked")
	}
}

func TestFoundationProxySwitchIsNotSecret(t *testing.T) {
	for _, switchValue := range []string{"1", "0", "true", "false"} {
		t.Setenv("IA_CN_SOURCE_PROXY", switchValue)
		if _, err := LoadCredentials(filepath.Join(t.TempDir(), "absent.env")); err != nil {
			t.Fatal(err)
		}
	}
	const reason = "HTTP 501 2025-10-01 true false 000001"
	if got := httpx.SanitizeReason(reason); got != reason {
		t.Fatalf("ordinary reason was redacted: %q", got)
	}
}
