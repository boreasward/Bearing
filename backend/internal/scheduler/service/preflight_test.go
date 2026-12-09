package service_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	researchclient "github.com/boreasward/Bearing/backend/internal/clients/research"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/scheduler/service"
)

// longLines is research with a Discord summary of more than one message.
type longLines struct{ researchclient.Daily }

func (l longLines) RenderBrief(ctx context.Context, session basis.Date, cutoff time.Time,
	path string) (researchclient.RenderedBrief, error) {
	out, err := l.Daily.RenderBrief(ctx, session, cutoff, path)
	out.DiscordLines = []string{strings.Repeat("甲", 1500), strings.Repeat("乙", 1500)}
	return out, err
}

func TestPreflight(t *testing.T) {
	for _, name := range []string{"research", "portfolio"} {
		t.Run(name+" is not there", func(t *testing.T) {
			w := newWorld(t, friday)
			w.servers[name].Close()
			result, err := w.run()
			var unavailable *service.Unavailable
			if !errors.As(err, &unavailable) || err.Error() != "数据库不可用："+name+" 服务不可达" ||
				service.ExitCode(result, err) != 2 {
				t.Fatalf("%+v %v", result, err)
			}
			if len(w.steps()) != 0 || w.count("SELECT count(*) FROM v3_briefs") != 0 {
				t.Errorf("%v", w.events)
			}
		})
	}
	t.Run("agent is not there", func(t *testing.T) {
		w := newWorld(t, wednesday)
		w.model()
		w.servers["agent"].Close()
		// the agent is not required to start, but a session that needs it ends the run (R5-S1): exit code 1, the day
		// left as a draft, nothing pushed
		result, err := w.run()
		var unavailable *service.AgentUnavailable
		if !errors.As(err, &unavailable) || service.ExitCode(result, err) != 1 || len(w.sent) != 0 ||
			w.row(wednesday)["status"] != "draft" {
			t.Fatalf("%+v %v %v", result, err, w.row(wednesday))
		}
		if !strings.Contains(w.log.String(), "agent") {
			t.Errorf("%s", w.log.String())
		}
	})
	t.Run("marketdata is not there", func(t *testing.T) {
		w := newWorld(t, wednesday)
		w.servers["marketdata"].Close()
		result, err := w.run()
		if err != nil || result.Status != "draft" || !slices.Contains(w.events, "research facts/run") ||
			!strings.Contains(w.requests["facts/run"][0], `"collect":true`) {
			t.Fatalf("%+v %v", result, err)
		}
	})
	for _, name := range []string{"research", "portfolio", "agent", "marketdata"} {
		t.Run(name+" is on another database", func(t *testing.T) {
			w := newWorld(t, friday)
			w.prints[name] = strings.Repeat("0", 64)
			result, err := w.run()
			var mismatch *service.Mismatch
			if !errors.As(err, &mismatch) || mismatch.Service != name || service.ExitCode(result, err) != 2 ||
				err.Error() != "数据库不一致："+name+" 连的库与本进程不同" {
				t.Fatalf("%+v %v", result, err)
			}
			if len(w.steps()) != 0 || w.count("SELECT count(*) FROM v3_briefs") != 0 {
				t.Errorf("%v", w.events)
			}
		})
	}
}

// R5-S4 (review focus 3): two services that do not share the runtime directory do not share pi.lock either, so the
// run is refused before anything is written; a directory written another way, or through a link, is the same one.
func TestPreflightRuntimeBase(t *testing.T) {
	link := filepath.Join(t.TempDir(), "link")
	other := t.TempDir()
	cases := []struct {
		name   string
		agent  func(w *world) string // what the agent reports
		silent bool
		refuse bool
	}{
		{"the same directory", func(w *world) string { return w.base }, false, false},
		{"a trailing slash", func(w *world) string { return w.base + "/" }, false, false},
		{"a link to it", func(w *world) string {
			if err := os.Symlink(w.base, link); err != nil {
				t.Fatal(err)
			}
			return link
		}, false, false},
		{"another directory", func(*world) string { return other }, false, true},
		{"no field", func(*world) string { return "" }, true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t, friday)
			w.model()
			w.agentBase, w.agentSilent = c.agent(w), c.silent
			result, err := w.run()
			if !c.refuse {
				if err != nil || result.Status != "final" {
					t.Fatalf("%+v %v", result, err)
				}
				if c.silent && !strings.Contains(w.log.String(), "step=preflight status=skipped") {
					t.Errorf("a missing field is not logged:\n%s", w.log.String())
				}
				return
			}
			var mismatch *service.RuntimeMismatch
			if !errors.As(err, &mismatch) || service.ExitCode(result, err) != 1 || mismatch.Own != w.base ||
				mismatch.Agent != other || !strings.Contains(err.Error(), w.base) || !strings.Contains(err.Error(), other) {
				t.Fatalf("%+v %v", result, err)
			}
			if len(w.steps()) != 0 || w.count("SELECT count(*) FROM v3_briefs") != 0 {
				t.Errorf("something was done before the refusal: %v", w.events)
			}
		})
	}
	t.Run("the agent is not there", func(t *testing.T) {
		w := newWorld(t, wednesday) // no model: no session is asked of the agent
		w.servers["agent"].Close()
		if result, err := w.run(); err != nil || result.Status != "draft" {
			t.Fatalf("%+v %v", result, err)
		}
	})
}
