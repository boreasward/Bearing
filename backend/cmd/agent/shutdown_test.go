package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
)

// Review focus 1: what SIGINT and SIGTERM do (they cancel the context of run).
func TestShutdownKillsRunningPi(t *testing.T) {
	url, _ := dbtest.SchemaURL(t)
	conn, err := db.Open(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if pool, err := conn.DB(); err == nil {
			_ = pool.Close()
		}
	})
	root := contracttest.Root(t)
	if _, err := db.Migrate(conn, filepath.Join(root, "backend", "migrations"), false); err != nil {
		t.Fatal(err)
	}
	seed, err := os.ReadFile(filepath.Join(root, "backend", "testdata", "http", "seed.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Exec(string(seed)).Error; err != nil {
		t.Fatal(err)
	}
	if err := conn.Exec("UPDATE v3_chats SET runtime = 'pi'").Error; err != nil {
		t.Fatal(err)
	}

	scratch := t.TempDir()
	binary := filepath.Join(scratch, "pi")
	if out, err := exec.Command("go", "build", "-o", binary, "../../internal/agent/runtime/testdata/fakepi").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	record := filepath.Join(scratch, "record.json")
	marker := filepath.Join(scratch, "drained")
	fake, err := json.Marshal(map[string]any{"record": record, "hang": true, "drain": marker})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scratch, "fake.json"), fake, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("INVESTMENT_ASSISTANT_PI_BIN", binary)
	t.Setenv("INVESTMENT_ASSISTANT_PI_DIR", scratch)
	t.Setenv("INVESTMENT_ASSISTANT_RUNTIME_BASE", filepath.Join(scratch, "runtime"))

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	_ = listener.Close()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, config.Config{AgentAddr: addr, DatabaseURL: url,
			AssistantConfigPath: filepath.Join(scratch, "absent.json")})
	}()
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		for range 500 {
			if ok() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", what)
	}
	waitFor("the service", func() bool {
		response, err := client.Get("http://" + addr + "/internal/healthz")
		if err == nil {
			_ = response.Body.Close()
		}
		return err == nil
	})
	response, err := client.Post("http://"+addr+"/api/chats/00000000-0000-4000-8000-000000000001/messages",
		"application/json", strings.NewReader(`{"text": "hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var seen struct {
		Pid int `json:"pid"`
	}
	waitFor("pi", func() bool {
		data, err := os.ReadFile(record)
		return err == nil && json.Unmarshal(data, &seen) == nil
	})

	stopped := time.Now()
	stop()
	body, _ := io.ReadAll(response.Body)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the service did not stop")
	}
	if time.Since(stopped) > 5*time.Second {
		t.Errorf("stopping took %s", time.Since(stopped))
	}
	if !strings.Contains(string(body), "event: cancelled") {
		t.Errorf("stream %s", body)
	}
	waitFor("Pi to exit", func() bool { return syscall.Kill(seen.Pid, 0) == syscall.ESRCH })
	// what Pi started is not killed with it: it saw its input end and finished
	waitFor("the tool process to finish", func() bool { _, err := os.Stat(marker); return err == nil })
	var status string
	if err := conn.Raw("SELECT status FROM v3_chat_messages ORDER BY id DESC LIMIT 1").Scan(&status).Error; err != nil {
		t.Fatal(err)
	}
	if status != "cancelled" {
		t.Errorf("answer row %s", status)
	}
}

// A killed process cannot remove its env files; the service does when it next starts.
func TestSweepEnvFilesOnStart(t *testing.T) {
	url, _ := dbtest.SchemaURL(t)
	scratch := t.TempDir()
	t.Setenv("INVESTMENT_ASSISTANT_RUNTIME_BASE", filepath.Join(scratch, "runtime"))
	left := filepath.Join(scratch, "runtime", "chats", "abc", ".pi", "ia.env")
	write(t, left, "INVESTMENT_ASSISTANT_DATABASE_URL='x'\n")
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, config.Config{AgentAddr: freeAddress(t), DatabaseURL: url,
			AssistantConfigPath: filepath.Join(scratch, "absent.json")})
	}()
	await(t, "the leftover to go", 10*time.Second, func() bool {
		_, err := os.Stat(left)
		return os.IsNotExist(err)
	})
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
