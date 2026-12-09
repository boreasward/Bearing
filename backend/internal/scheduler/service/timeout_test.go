package service_test

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	researchclient "github.com/boreasward/Bearing/backend/internal/clients/research"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/runlock"
	"github.com/boreasward/Bearing/backend/internal/scheduler/service"
)

// threeParts is research with a Discord summary that goes out as three messages.
type threeParts struct{ researchclient.Daily }

func (l threeParts) RenderBrief(ctx context.Context, session basis.Date, cutoff time.Time,
	path string) (researchclient.RenderedBrief, error) {
	out, err := l.Daily.RenderBrief(ctx, session, cutoff, path)
	out.DiscordLines = []string{strings.Repeat("甲", 1500), strings.Repeat("乙", 1500), strings.Repeat("丙", 1500)}
	return out, err
}

func withTimeout(d time.Duration) func(*service.Deps, *service.Options) {
	return func(_ *service.Deps, o *service.Options) { o.Timeout = d }
}

func waitLockFree(t *testing.T, base string) {
	t.Helper()
	release, err := runlock.Acquire(base, "chat")
	if err != nil {
		t.Fatalf("pi.lock is still held after the run: %v", err)
	}
	release()
}

// R5-S2 (AC-15): the whole run has a time limit. Research never answers: the run ends with exit code 1 inside the
// limit, pi.lock is let go, and nothing of the day was written or pushed.
func TestRunDailyTimeout(t *testing.T) {
	w := newWorld(t, friday)
	w.model()
	w.factsHangs = true
	started := time.Now()
	result, err := w.run(withTimeout(300 * time.Millisecond))
	if took := time.Since(started); took > time.Second {
		t.Errorf("the run took %v", took)
	}
	if err == nil || service.ExitCode(result, err) != 1 || !errors.Is(err, context.DeadlineExceeded) ||
		!strings.Contains(err.Error(), "总时限") {
		t.Fatalf("%+v %v", result, err)
	}
	waitLockFree(t, w.base)
	if w.count("SELECT count(*) FROM v3_briefs") != 0 || len(w.sent) != 0 {
		t.Errorf("something was written or pushed: %v", w.sent)
	}
}

// The session runs out of the limit: the agent is told to stop (its caller goes away), the signals still open are
// closed as when a run is interrupted, the brief stays a draft and nothing is pushed.
func TestTimeoutDuringSession(t *testing.T) {
	w := newWorld(t, wednesday)
	w.model()
	w.agent = func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	result, err := w.run(withTimeout(500 * time.Millisecond))
	if err == nil || service.ExitCode(result, err) != 1 || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("%+v %v", result, err)
	}
	row := w.row(wednesday)
	if row["status"] != "draft" || row["pushed_final_at"] != "" || len(w.sent) != 0 || w.closeCalls != 1 {
		t.Errorf("%v sent %v close-unprocessed %d", row, w.sent, w.closeCalls)
	}
	if slices.Contains(w.events, "research brief/render") {
		t.Errorf("the brief was rendered: %v", w.events)
	}
	waitLockFree(t, w.base)
}

// The limit runs out while the brief is being sent in three parts (review focus 2): the message is not cut in two, it
// goes out whole and is recorded as pushed; the weekly report that would follow is not started; running again does not
// send the brief twice.
func TestTimeoutDuringPushFinishesMessage(t *testing.T) {
	w := newWorld(t, friday)
	w.model()
	w.sendDelay = func(n int) time.Duration {
		if n == 2 {
			return 2 * time.Second
		}
		return 0
	}
	change := func(d *service.Deps, o *service.Options) {
		d.Research = threeParts{d.Research}
		o.Timeout = 1500 * time.Millisecond
	}
	result, err := w.run(change)
	if err == nil || service.ExitCode(result, err) != 1 || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("%+v %v", result, err)
	}
	row := w.row(friday)
	if len(w.sent) != 3 || row["pushed_final_at"] == "" {
		t.Fatalf("the brief was cut: %d parts, pushed_final_at %q", len(w.sent), row["pushed_final_at"])
	}
	if slices.Contains(w.events, "portfolio weekly") || row["pushed_weekly_at"] != "" {
		t.Errorf("the weekly report was started after the limit: %v", w.events)
	}
	waitLockFree(t, w.base)

	w.sendDelay = nil
	result, err = w.run(func(d *service.Deps, _ *service.Options) { d.Research = threeParts{d.Research} })
	if err != nil || result.Pushed || !result.WeeklyPushed || len(w.sent) != 1 {
		t.Errorf("again: %+v %v %d messages", result, err, len(w.sent))
	}
}

func TestDefaultTimeout(t *testing.T) {
	cfg := config.DefaultAssistant()
	cfg.V3.BriefBudgetMinutes = 20
	if got := service.DefaultTimeout(cfg); got != 80*time.Minute {
		t.Errorf("a budget of 20 minutes: %v", got)
	}
	cfg.V3.BriefBudgetMinutes = 60
	if got := service.DefaultTimeout(cfg); got != 120*time.Minute {
		t.Errorf("a budget of 60 minutes: %v", got)
	}
}

func TestTimeoutFromEnv(t *testing.T) {
	get := func(value string) func(string) string {
		return func(key string) string {
			if key != "IA_DAILY_TIMEOUT" {
				t.Errorf("asked for %s", key)
			}
			return value
		}
	}
	for value, want := range map[string]time.Duration{"": 0, "90m": 90 * time.Minute, "1h30m": 90 * time.Minute, "300ms": 300 * time.Millisecond} {
		if got, err := service.TimeoutFromEnv(get(value)); err != nil || got != want {
			t.Errorf("%q: %v %v", value, got, err)
		}
	}
	for _, value := range []string{"abc", "0s", "-1m", "90"} {
		if _, err := service.TimeoutFromEnv(get(value)); err == nil || !strings.Contains(err.Error(), "IA_DAILY_TIMEOUT") {
			t.Errorf("%q: %v", value, err)
		}
	}
}
