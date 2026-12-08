package service_test

import (
	"context"
	"errors"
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
		result, err := w.run()
		if err != nil || result.Status != "final" || !result.Pushed ||
			!strings.HasPrefix(w.row(wednesday)["error"], "agent 服务不可达：") {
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
