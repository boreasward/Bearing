// Package scripts_test checks the shell scripts of backend/scripts.
package scripts_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const realLooking = "postgresql://investment:secret@127.0.0.1:5432/investment_assistant"

// dev.sh starts services that write: it only takes a disposable database named in the process environment, and says so
// before anything is built or started.
func TestDevScriptGuards(t *testing.T) {
	script, err := os.ReadFile("dev.sh")
	if err != nil {
		t.Fatal(err)
	}
	// a copy in a repository of its own, whose .env names a real database, with a "go" that records being called
	root := t.TempDir()
	for _, dir := range []string{"backend/scripts", "tools", "migrations"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	built := filepath.Join(root, "built")
	for name, file := range map[string]struct {
		content string
		mode    os.FileMode
	}{
		"backend/scripts/dev.sh": {string(script), 0o700},
		".env":                   {"INVESTMENT_ASSISTANT_DATABASE_URL=postgresql://test@127.0.0.1:55433/p4_from_dotenv\n", 0o600},
		"tools/go":               {"#!/bin/sh\ntouch '" + built + "'\nexit 1\n", 0o700},
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(file.content), file.mode); err != nil {
			t.Fatal(err)
		}
	}
	run := func(url *string) (int, string) {
		command := exec.Command("bash", filepath.Join(root, "backend/scripts/dev.sh"))
		command.Env = []string{"PATH=" + filepath.Join(root, "tools") + ":/usr/bin:/bin", "HOME=" + root, "IA_DEV_DRY_RUN=1"}
		if url != nil {
			command.Env = append(command.Env, "INVESTMENT_ASSISTANT_DATABASE_URL="+*url)
		}
		var stderr strings.Builder
		command.Stderr = &stderr
		err := command.Run()
		if exit, ok := err.(*exec.ExitError); ok {
			return exit.ExitCode(), stderr.String()
		}
		if err != nil {
			t.Fatal(err)
		}
		return 0, stderr.String()
	}

	refused := map[string]*string{"not given": nil}
	for name, url := range map[string]string{
		"empty":                "",
		"port 5432":            realLooking,
		"default port":         "postgresql://test@127.0.0.1/p4_dev",
		"another host":         "postgresql://test@db.example:55433/p4_dev",
		"a second host":        "postgresql://test@127.0.0.1:55433,db.example:5432/p4_dev",
		"host in the query":    "postgresql://test@127.0.0.1:55433/p4_dev?host=db.example",
		"port in the query":    "postgresql://test@127.0.0.1:55433/p4_dev?sslmode=disable&port=5432",
		"local looking prefix": "postgresql://test@127.0.0.1:55433@db.example/p4_dev",
		"key value form":       "host=127.0.0.1 port=55433 dbname=p4_dev",
	} {
		refused[name] = &url
	}
	for name, url := range refused {
		code, stderr := run(url)
		if code == 0 || !strings.Contains(stderr, "55433") {
			t.Errorf("%s: exit %d, stderr %q", name, code, stderr)
		}
		if strings.Contains(stderr, "secret") {
			t.Errorf("%s: the password is in the message", name)
		}
	}

	for _, url := range []string{
		"postgresql://test@127.0.0.1:55433/p4_dev",
		"postgres://test:pw@localhost:55433/p4_dev?sslmode=disable",
	} {
		if code, stderr := run(&url); code != 0 {
			t.Errorf("%s: exit %d, stderr %q", url, code, stderr)
		}
	}
	if _, err := os.Stat(built); err == nil {
		t.Error("something was built: the checks must come first")
	}
}
