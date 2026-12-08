package service_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/agent/runtime"
	"github.com/boreasward/Bearing/backend/internal/agent/service"
)

// leftovers are the files under base that hold the database address.
func leftovers(t *testing.T, base string) (found []string) {
	t.Helper()
	err := filepath.Walk(base, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(data), "55433/unused") {
			found = append(found, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// AC-4: however an attempt ends, the file with the database address is gone with it; it was there while Pi ran.
func TestMCPEnvFileRemovedAfterBriefAttempt(t *testing.T) {
	for name, end := range map[string]func(cancel context.CancelFunc, out chan<- runtime.Event) error{
		"success": func(_ context.CancelFunc, out chan<- runtime.Event) error {
			out <- runtime.Event{Kind: "done"}
			return nil
		},
		"failure": func(context.CancelFunc, chan<- runtime.Event) error { return errors.New("boom") },
		"cancel": func(cancel context.CancelFunc, out chan<- runtime.Event) error {
			cancel()
			out <- runtime.Event{Kind: "cancelled"}
			return nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBriefs(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			b.deps.Budget = 600_000_000 // one attempt
			seen := 0
			b.deps.Runtime = attempt(func(_ context.Context, in runtime.RunInput, out chan<- runtime.Event) error {
				if _, err := os.Stat(filepath.Join(in.Workdir, ".pi", "ia.env")); err == nil {
					seen++
				}
				return end(cancel, out)
			})
			if _, err := service.RunBriefSession(ctx, b.deps, briefDay); err != nil {
				t.Fatal(err)
			}
			if seen == 0 {
				t.Error("the attempt had no env file")
			}
			if found := leftovers(t, b.deps.Base); len(found) != 0 {
				t.Errorf("left behind: %v", found)
			}
		})
	}
}
