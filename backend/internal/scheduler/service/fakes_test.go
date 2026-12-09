package service_test

// The daily job against stand-ins for the other services: each one records what it was asked, checks the lock is
// held, and does to the database what the real one would.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	agentclient "github.com/boreasward/Bearing/backend/internal/clients/agent"
	portfolioclient "github.com/boreasward/Bearing/backend/internal/clients/portfolio"
	researchclient "github.com/boreasward/Bearing/backend/internal/clients/research"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
	"github.com/boreasward/Bearing/backend/internal/platform/runlock"
	"github.com/boreasward/Bearing/backend/internal/scheduler/notify"
	"github.com/boreasward/Bearing/backend/internal/scheduler/service"
)

// wednesday is a mid-week session, friday the last of its week.
const (
	wednesday = "2026-11-04"
	friday    = "2026-11-06"
)

type world struct {
	t        *testing.T
	conn     *gorm.DB
	base     string
	briefs   string
	log      bytes.Buffer
	mu       sync.Mutex
	events   []string
	requests map[string][]string // path → bodies

	session     string
	factsError  string // makes the facts run an error run with this reason
	holdings    bool
	factsAnswer int // a status other than 200 for facts/run
	renderFails bool
	prints      map[string]string // service → fingerprint; empty means the database's own
	agent       func(w http.ResponseWriter, r *http.Request)
	// factsHangs makes the facts run (and so research) never answer; closeCalls counts close-unprocessed
	factsHangs bool
	closeCalls int
	// sendDelay holds the n-th message of a run (1-based) for that long, whatever the context says
	sendDelay func(n int) time.Duration
	sends     int
	// agentBase is the runtime directory the agent reports in its health answer (omitted when agentSilent)
	agentBase   string
	agentSilent bool
	sendFails   func(text string) bool
	sent        []notify.Message
	servers     map[string]*httptest.Server
}

func newWorld(t *testing.T, session string) *world {
	t.Helper()
	w := &world{t: t, conn: dbtest.Migrated(t), base: t.TempDir(), briefs: filepath.Join(t.TempDir(), "briefs"),
		session: session, prints: map[string]string{}, requests: map[string][]string{}, servers: map[string]*httptest.Server{}}
	w.agent = w.answerSession(map[string]any{"attempts": 1, "complete": true,
		"usage": map[string]int{"input": 4, "output": 5, "total": 9}, "elapsed_seconds": 30.6, "error": nil,
		"agenda": map[string]any{"complete": true, "summary_pending": false}})
	w.agentBase = w.base
	for _, name := range []string{"research", "portfolio", "agent", "marketdata"} {
		server := httptest.NewServer(w.service(name))
		t.Cleanup(server.Close)
		w.servers[name] = server
	}
	return w
}

func (w *world) record(event string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.events = append(w.events, event)
}

func (w *world) answerSession(result map[string]any) func(http.ResponseWriter, *http.Request) {
	return func(rw http.ResponseWriter, _ *http.Request) { reply(rw, http.StatusOK, result) }
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func (w *world) service(name string) http.HandlerFunc {
	return func(rw http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		path := strings.TrimPrefix(r.URL.Path, "/internal/")
		w.record(name + " " + path)
		w.mu.Lock()
		w.requests[path] = append(w.requests[path], string(body))
		w.mu.Unlock()
		if kind, held := runlock.Holder(w.base); !held || kind != "brief" {
			w.t.Errorf("%s %s: pi.lock is not held as brief (%q %v)", name, path, kind, held)
		}
		switch path {
		case "healthz":
			answer := map[string]any{"status": "ok"}
			if name == "agent" && !w.agentSilent {
				answer["runtime_base"] = w.agentBase
			}
			reply(rw, 200, answer)
		case "dbid":
			print := w.prints[name]
			if print == "" {
				var err error
				if print, err = db.Fingerprint(w.conn); err != nil {
					w.t.Error(err)
				}
			}
			reply(rw, 200, map[string]any{"fingerprint": print})
		case "facts/run":
			if w.factsHangs {
				<-r.Context().Done()
				return
			}
			w.facts(rw)
		case "brief/render":
			if w.renderFails {
				reply(rw, 500, map[string]any{"error": "internal"})
				return
			}
			var in struct {
				Session   string `json:"session"`
				BriefPath string `json:"brief_path"`
			}
			_ = json.Unmarshal(body, &in)
			row := w.row(in.Session)
			reply(rw, 200, map[string]any{"markdown": fmt.Sprintf("# 终稿 %s（%s）\n", in.Session, row["status"]),
				"discord_lines": []string{"今日操作", "简报文件：" + in.BriefPath}})
		case "signals/close-unprocessed":
			w.mu.Lock()
			w.closeCalls++
			w.mu.Unlock()
			reply(rw, 200, map[string]any{"closed": 0})
		case "tools/get_agenda":
			reply(rw, 200, map[string]any{"data": map[string]any{"complete": false, "summary_pending": true}})
		case "weekly":
			reply(rw, 200, map[string]any{"markdown": "# 周报 " + w.session + "\n"})
		case "brief/run":
			if row := w.row(w.session); row["status"] != "draft" {
				w.t.Errorf("the session starts with the brief row %v", row)
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			w.agent(rw, r)
		default:
			rw.WriteHeader(404)
		}
	}
}

func (w *world) facts(rw http.ResponseWriter) {
	if w.factsAnswer != 0 {
		reply(rw, w.factsAnswer, map[string]any{"error": "database_unavailable", "detail": "数据库不可达"})
		return
	}
	var count int64
	w.conn.Raw("SELECT count(*) FROM v3_runs").Scan(&count)
	runID := fmt.Sprintf("v3-run-%d", count+1)
	status, draft, message := "ok", "# 草稿 "+w.session+"\n", any(nil)
	if w.factsError != "" {
		status, message = "error", w.factsError
		lead := "今天没有简报："
		if w.holdings {
			lead = "今天无法检查止损："
		}
		draft = "# 简报 · " + w.session + "\n\n" + lead + w.factsError + "\n\n数据截至 " + w.session + " 收盘。\n"
	}
	if err := w.conn.Exec("INSERT INTO v3_runs (run_id, session, trigger, status, error, draft_md, started_at, "+
		"finished_at) VALUES (?, ?, 'scheduled', ?, ?, ?, now(), now())", runID, w.session, status, message, draft).Error; err != nil {
		w.t.Error(err)
	}
	reply(rw, 200, map[string]any{"session": w.session, "status": status, "run_id": runID, "error": message,
		"draft_path": filepath.Join(w.briefs, w.session+".draft.md"), "draft_md": draft,
		"review": map[string]any{"catch_up": 3}})
}

// row is the session's brief row as text, nil columns as "".
func (w *world) row(session string) map[string]string {
	w.t.Helper()
	var text string
	if err := w.conn.Raw("SELECT to_jsonb(b)::text FROM v3_briefs b WHERE session = ?", session).Row().Scan(&text); err != nil {
		return nil
	}
	var values map[string]any
	if err := json.Unmarshal([]byte(text), &values); err != nil {
		w.t.Fatal(err)
	}
	out := map[string]string{}
	for key, value := range values {
		switch v := value.(type) {
		case nil:
			out[key] = ""
		case string:
			out[key] = v
		default:
			encoded, _ := json.Marshal(v)
			out[key] = string(encoded)
		}
	}
	return out
}

func (w *world) Send(_ context.Context, channel notify.Channel, payload map[string]any) error {
	text, _ := payload["content"].(string)
	w.record("send " + string(channel))
	if kind, held := runlock.Holder(w.base); !held || kind != "brief" {
		w.t.Errorf("push: pi.lock is not held (%q %v)", kind, held)
	}
	w.mu.Lock()
	w.sends++
	n := w.sends
	w.mu.Unlock()
	if w.sendDelay != nil {
		time.Sleep(w.sendDelay(n))
	}
	if w.sendFails != nil && w.sendFails(text) {
		return fmt.Errorf("HTTP 500")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.sent = append(w.sent, notify.Message{Channel: channel, Content: text})
	return nil
}

func (w *world) deps() service.Deps {
	return service.Deps{
		DB: w.conn, Base: w.base, BriefsDir: w.briefs, Config: config.DefaultAssistant(),
		Research:  researchclient.NewDaily(w.servers["research"].URL, nil),
		Portfolio: portfolioclient.NewDaily(w.servers["portfolio"].URL, nil),
		Agent:     agentclient.New(w.servers["agent"].URL, nil),
		Services: map[string]string{"research": w.servers["research"].URL, "portfolio": w.servers["portfolio"].URL,
			"agent": w.servers["agent"].URL, "marketdata": w.servers["marketdata"].URL},
		Notify: w, Log: &w.log,
	}
}

func (w *world) model() {
	w.t.Helper()
	for key, value := range map[string]string{"runtime": "fake", "provider": "prov-a", "model": "model-a1"} {
		if err := w.conn.Exec("INSERT INTO v3_settings (key, value) VALUES (?, ?)", key, value).Error; err != nil {
			w.t.Fatal(err)
		}
	}
}

var runAt = time.Date(2026, 11, 7, 3, 30, 0, 0, time.UTC)

func (w *world) run(change ...func(*service.Deps, *service.Options)) (service.RunResult, error) {
	w.t.Helper()
	deps, options := w.deps(), service.Options{Now: runAt, Collect: true}
	for _, apply := range change {
		apply(&deps, &options)
	}
	w.mu.Lock()
	w.events, w.requests, w.sent, w.sends, w.closeCalls = nil, map[string][]string{}, nil, 0, 0
	w.mu.Unlock()
	w.log.Reset()
	return service.RunDaily(context.Background(), deps, options)
}

// steps are the events that are not health checks.
func (w *world) steps() []string {
	out := []string{}
	for _, event := range w.events {
		if !strings.HasSuffix(event, " healthz") && !strings.HasSuffix(event, " dbid") {
			out = append(out, event)
		}
	}
	return out
}

func (w *world) count(query string) int {
	w.t.Helper()
	var n int
	if err := w.conn.Raw(query).Row().Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}
