package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
)

// unset removes variables for the length of the test.
func unset(t *testing.T, names ...string) {
	t.Helper()
	for _, name := range names {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMCPFlags(t *testing.T) {
	unset(t, "INVESTMENT_ASSISTANT_DATABASE_URL")
	for _, args := range [][]string{
		{"--mode", "chat", "--agent-session", "a"},
		{"--session", "2026-11-04", "--agent-session", "a"},
		{"--session", "2026-11-04", "--mode", "chat"},
		{"--session", "2026-13-01", "--mode", "chat", "--agent-session", "a"},
		{"--session", "2026-11-04", "--mode", "x", "--agent-session", "a"},
		{"--session", "2026-11-04", "--mode", "chat", "--agent-session", "a", "--nope", "1"},
		{"--session", "2026-11-04", "--mode", "chat", "--agent-session", "a", "extra"},
	} {
		var errOut bytes.Buffer
		if code := runMCP(context.Background(), args, strings.NewReader(""), io.Discard, &errOut); code != 2 || errOut.Len() == 0 {
			t.Errorf("%v: exit %d, %q", args, code, errOut.String())
		}
	}
}

// Pi starts the process with no database variable: everything comes from --env-file, a value with $ in it as written,
// and the repository's .env is never read.
func TestMCPReadsOnlyTheEnvFile(t *testing.T) {
	scoped, _ := dbtest.SchemaURL(t)
	parsed, err := url.Parse(scoped)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	query.Set("application_name", "p$W0RD")
	parsed.RawQuery = query.Encode()
	address := strings.ReplaceAll(parsed.String(), "%24", "$")
	if !strings.Contains(address, "p$W0RD") {
		t.Fatalf("the address lost the dollar: %s", address)
	}
	unset(t, "INVESTMENT_ASSISTANT_DATABASE_URL", "INVESTMENT_ASSISTANT_CONFIG", "IA_PORTFOLIO_ADDR", "IA_RESEARCH_ADDR", "W0RD")

	// a repository whose .env would lead elsewhere
	fake := t.TempDir()
	for _, dir := range []string{"migrations", "backend"} {
		if err := os.Mkdir(filepath.Join(fake, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(fake, ".env"), []byte("INVESTMENT_ASSISTANT_DATABASE_URL='"+address+"'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	envFile := filepath.Join(t.TempDir(), "ia.env")
	if err := os.WriteFile(envFile, []byte("INVESTMENT_ASSISTANT_DATABASE_URL='"+address+"'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(fake); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(cwd) })

	args := []string{"--session", "2026-11-04", "--mode", "chat", "--agent-session", "env"}
	var errOut bytes.Buffer
	if code := runMCP(context.Background(), args, strings.NewReader(""), io.Discard, &errOut); code != 1 ||
		!strings.Contains(errOut.String(), "INVESTMENT_ASSISTANT_DATABASE_URL") {
		t.Errorf("without --env-file the .env of the repository must not be read: exit %d, %q", code, errOut.String())
	}

	in, send := io.Pipe()
	answers, out := io.Pipe()
	done := make(chan int, 1)
	errOut.Reset()
	go func() {
		code := runMCP(context.Background(), append(args, "--env-file", envFile), in, out, &errOut)
		_ = out.Close()
		done <- code
	}()
	if _, err := io.WriteString(send, `{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n"); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(answers).ReadString('\n')
	if err != nil || line != `{"jsonrpc": "2.0", "id": 1, "result": {}}`+"\n" {
		t.Fatalf("reply %q %v (%s)", line, err, errOut.String())
	}
	watcher, _ := dbtest.Schema(t)
	var connected int
	if err := watcher.Raw("SELECT count(*) FROM pg_stat_activity WHERE application_name = ?", "p$W0RD").Scan(&connected).Error; err != nil || connected == 0 {
		t.Errorf("no connection named p$W0RD: %d %v", connected, err)
	}
	_ = send.Close()
	if code := <-done; code != 0 {
		t.Errorf("exit %d: %s", code, errOut.String())
	}
}
