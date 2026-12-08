package handler_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/agent/runtime"
)

// AC-4: a chat turn's env file lives only as long as the turn, however it ends.
func TestMCPEnvFileRemovedAfterTurn(t *testing.T) {
	for name, end := range map[string]func(out chan<- runtime.Event) error{
		"success":   func(out chan<- runtime.Event) error { out <- runtime.Event{Kind: "done"}; return nil },
		"failure":   func(chan<- runtime.Event) error { return errors.New("boom") },
		"cancelled": func(out chan<- runtime.Event) error { out <- runtime.Event{Kind: "cancelled"}; return nil },
	} {
		t.Run(name, func(t *testing.T) {
			seen := ""
			h := newHarness(t, using(scripted(func(_ context.Context, in runtime.RunInput, out chan<- runtime.Event) error {
				path := filepath.Join(in.Workdir, ".pi", "ia.env")
				if _, err := os.Stat(path); err == nil {
					seen = path
				}
				return end(out)
			})))
			h.say("在吗")
			if seen == "" {
				t.Fatal("the turn had no env file")
			}
			if _, err := os.Stat(seen); !os.IsNotExist(err) {
				t.Errorf("%s stays after the turn", seen)
			}
		})
	}
}
