package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
)

// otherDatabase is a second database of the disposable cluster, migrated, dropped when the test ends.
func otherDatabase(t *testing.T) (string, *gorm.DB) {
	t.Helper()
	const name = "p5_other"
	admin, _ := dbtest.Schema(t)
	drop := "DROP DATABASE IF EXISTS " + name + " WITH (FORCE)"
	for _, statement := range []string{drop, "CREATE DATABASE " + name} {
		if err := admin.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		if err := admin.Exec(drop).Error; err != nil {
			t.Errorf("drop %s: %v", name, err)
		}
	})
	parsed, err := url.Parse(os.Getenv(dbtest.URLEnv))
	if err != nil {
		t.Fatal(err)
	}
	parsed.Path = "/" + name
	conn, err := db.Open(parsed.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if pool, err := conn.DB(); err == nil {
			_ = pool.Close()
		}
	})
	if _, err := db.Migrate(conn, filepath.Join(contracttest.Root(t), "backend", "migrations"), false); err != nil {
		t.Fatal(err)
	}
	return parsed.String(), conn
}

func build(t *testing.T, out, pkg string) string {
	t.Helper()
	command := exec.Command("go", "build", "-o", out, pkg)
	command.Dir = filepath.Join(contracttest.Root(t), "backend")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("build %s: %v\n%s", pkg, err, output)
	}
	return out
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A chat turn's tools read and write the database the agent service was started with, whatever the repository's .env
// says (AC-52). The Pi here is a stand-in that starts the tool server of .pi/mcp.json and calls one tool.
func TestSessionUsesAgentDatabase(t *testing.T) {
	scoped, _ := dbtest.SchemaURL(t)
	conn, err := db.Open(scoped)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if pool, err := conn.DB(); err == nil {
			_ = pool.Close()
		}
	})
	if _, err := db.Migrate(conn, filepath.Join(contracttest.Root(t), "backend", "migrations"), false); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		string(repoFile(t, "backend", "testdata", "mcp", "seed.sql")),
		"INSERT INTO v3_settings (key, value) VALUES ('runtime', 'pi'), ('provider', 'p'), ('model', 'm') " +
			"ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value",
	} {
		if err := conn.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	otherURL, other := otherDatabase(t)

	// a repository whose .env names the other database
	work := t.TempDir()
	repo := filepath.Join(work, "repo")
	for _, dir := range []string{"backend/migrations"} {
		if err := os.MkdirAll(filepath.Join(repo, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"playbook.md", "instructions.md"} {
		write(t, filepath.Join(repo, "agent", name), string(repoFile(t, "agent", name)))
	}
	write(t, filepath.Join(repo, ".env"), "INVESTMENT_ASSISTANT_DATABASE_URL='"+otherURL+"'\n")

	binary := build(t, filepath.Join(work, "agent"), "./cmd/agent")
	pi := build(t, filepath.Join(work, "pi"), "./internal/agent/runtime/testdata/fakepi")
	piDir, recorded := filepath.Join(work, "pi-home"), filepath.Join(work, "record.json")
	config, err := json.Marshal(map[string]any{"record": recorded,
		"call": map[string]any{"name": "save_summary", "arguments": map[string]any{"text": "同一个库"}}})
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(piDir, "fake.json"), string(config))

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_ = listener.Close()
	service := exec.Command(binary)
	service.Dir, service.Stderr, service.Stdout = repo, os.Stderr, os.Stderr
	service.Env = []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + work, "TMPDIR=" + work,
		"INVESTMENT_ASSISTANT_DATABASE_URL=" + scoped, "INVESTMENT_ASSISTANT_CONFIG=" + filepath.Join(work, "none.json"),
		"INVESTMENT_ASSISTANT_PI_BIN=" + pi, "INVESTMENT_ASSISTANT_PI_DIR=" + piDir,
		"INVESTMENT_ASSISTANT_RUNTIME_BASE=" + filepath.Join(work, "runtime"),
		"IA_AGENT_ADDR=" + address, "IA_PORTFOLIO_ADDR=127.0.0.1:1", "IA_RESEARCH_ADDR=127.0.0.1:1",
		"IA_MARKETDATA_ADDR=127.0.0.1:1",
	}
	if err := service.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = service.Process.Signal(os.Interrupt)
		_ = service.Wait()
	})

	client := &http.Client{Timeout: 30 * time.Second}
	post := func(path, body string) string {
		t.Helper()
		response, err := client.Post("http://"+address+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		answer, err := io.ReadAll(response.Body)
		if err != nil || response.StatusCode != http.StatusOK {
			t.Fatalf("POST %s: %d %s %v", path, response.StatusCode, answer, err)
		}
		return string(answer)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if response, err := client.Get("http://" + address + "/internal/healthz"); err == nil {
			_ = response.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the agent service did not start")
		}
	}
	var chat struct {
		ChatID string `json:"chat_id"`
	}
	if err := json.Unmarshal([]byte(post("/api/chats", `{}`)), &chat); err != nil || chat.ChatID == "" {
		t.Fatal("no chat", err)
	}
	events := post("/api/chats/"+chat.ChatID+"/messages", `{"text":"总结一下"}`)

	var record struct {
		ToolReply string `json:"tool_reply"`
	}
	data, err := os.ReadFile(recorded)
	if err != nil {
		t.Fatalf("the stand-in did not run: %v\n%s", err, events)
	}
	if err := json.Unmarshal(data, &record); err != nil || !strings.Contains(record.ToolReply, `\"ref\": \"call:1\"`) ||
		!strings.Contains(record.ToolReply, `"isError": false`) {
		t.Fatalf("tool reply %q %v", record.ToolReply, err)
	}
	count := func(conn *gorm.DB, query string) (n int) {
		t.Helper()
		if err := conn.Raw(query).Scan(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}
	const calls = "SELECT count(*) FROM v3_tool_calls WHERE tool = 'save_summary'"
	const briefs = "SELECT count(*) FROM v3_briefs WHERE summary = '同一个库'"
	if count(conn, calls) != 1 || count(conn, briefs) != 1 {
		t.Errorf("the service's database: %d calls, %d briefs", count(conn, calls), count(conn, briefs))
	}
	if n := count(other, "SELECT (SELECT count(*) FROM v3_tool_calls) + (SELECT count(*) FROM v3_briefs)"); n != 0 {
		t.Errorf("the database of .env got %d rows", n)
	}
}
