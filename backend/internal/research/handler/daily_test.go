package handler_test

// The endpoints the daily job calls, through the client it calls them with.

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/clients"
	researchclient "github.com/boreasward/Bearing/backend/internal/clients/research"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
	"github.com/boreasward/Bearing/backend/internal/platform/universe"
	"github.com/boreasward/Bearing/backend/internal/research"
	"github.com/boreasward/Bearing/backend/internal/research/facts"
	"github.com/boreasward/Bearing/backend/internal/research/repository"
)

func dailyClient(t *testing.T, deps research.Deps) researchclient.Daily {
	t.Helper()
	server := httptest.NewServer(research.New(deps))
	t.Cleanup(server.Close)
	return researchclient.NewDaily(server.URL, nil)
}

// section is one "## " part of a brief.
func section(text, title string) string {
	_, rest, found := strings.Cut(text, "## "+title+"\n")
	if !found {
		return ""
	}
	part, _, _ := strings.Cut(rest, "\n\n")
	return part
}

func TestFactsRunEndpoint(t *testing.T) {
	now := contracttest.SeedNow
	job := func(dir string, cfg config.Assistant) facts.Job {
		return facts.Job{Config: cfg, BriefsDir: dir,
			UniversePath: filepath.Join(contracttest.Root(t), universe.DefaultPath),
			Clock:        func() time.Time { return now }}
	}
	// the data of the facts job's own Python cases: what ia facts run writes for them
	for _, name := range []string{"job.full_day", "job.benchmark_missing"} {
		t.Run(name, func(t *testing.T) {
			c := golden.ContractOne(t, "scenarios", name)
			var in struct {
				Calls []struct {
					Now     time.Time           `json:"now"`
					Trigger string              `json:"trigger"`
					Config  json.RawMessage     `json:"config"`
					Tables  map[string][]string `json:"tables"`
				} `json:"calls"`
			}
			c.Decode(t, &in)
			var out struct {
				Calls []struct {
					Draft  string                  `json:"draft"`
					Result struct{ Status string } `json:"result"`
				} `json:"calls"`
			}
			if err := json.Unmarshal(c.Output, &out); err != nil {
				t.Fatal(err)
			}
			call, want := in.Calls[0], out.Calls[0]
			conn, dir := dbtest.Migrated(t), t.TempDir()
			dbtest.LoadRows(t, conn, call.Tables)
			path := filepath.Join(t.TempDir(), "assistant.json")
			if err := os.WriteFile(path, call.Config, 0o600); err != nil {
				t.Fatal(err)
			}
			load := func() (config.Assistant, error) { return config.LoadAssistant(path) }
			cfg, err := load()
			if err != nil {
				t.Fatal(err)
			}
			client := dailyClient(t, research.Deps{DB: conn, Assistant: load,
				Facts: func() (facts.Job, error) { return job(dir, cfg), nil }})
			got, err := client.FactsRun(context.Background(),
				researchclient.FactsRunRequest{Now: call.Now, Trigger: call.Trigger})
			if err != nil {
				t.Fatal(err)
			}
			written, err := os.ReadFile(got.DraftPath)
			if err != nil {
				t.Fatal(err)
			}
			if got.Status != want.Result.Status || got.RunID == "" || filepath.Dir(got.DraftPath) != dir ||
				got.DraftMD != string(written) {
				t.Errorf("%+v", got)
			}
			if got.DraftMD != want.Draft {
				t.Errorf("draft:\n%s\nwant:\n%s", got.DraftMD, want.Draft)
			}
			var answered map[string]json.RawMessage
			if err := json.Unmarshal(got.Raw, &answered); err != nil || !slices.Equal(slices.Sorted(maps.Keys(answered)),
				[]string{"checkups", "draft_md", "draft_path", "error", "review", "run_id", "session", "signals", "status"}) {
				t.Errorf("the keys of ia facts run and draft_md: %s %v", got.Raw, err)
			}
			var stored struct{ Trigger, DraftMD string }
			if err := conn.Raw("SELECT trigger, draft_md FROM v3_runs WHERE run_id = ?", got.RunID).Scan(&stored).Error; err != nil ||
				stored.Trigger != call.Trigger || stored.DraftMD != got.DraftMD {
				t.Errorf("%+v %v", stored, err)
			}
			if got.Status != "ok" {
				return
			}
			// what the run stored is read back whole by the final brief
			var day basis.Date
			if err := day.UnmarshalJSON([]byte(`"` + got.Session + `"`)); err != nil {
				t.Fatal(err)
			}
			final, err := client.RenderBrief(context.Background(), day, call.Now, "/b/x.md")
			if err != nil {
				t.Fatal(err)
			}
			for _, title := range []string{"市场环境", "关注名单一览"} {
				if part := section(got.DraftMD, title); part == "" || section(final.Markdown, title) != part {
					t.Errorf("%s: %q in the draft, %q in the final brief", title, part, section(final.Markdown, title))
				}
			}
		})
	}

	conn, dir := contracttest.SeededDB(t), t.TempDir()
	client := dailyClient(t, research.Deps{DB: conn,
		Facts: func() (facts.Job, error) { return job(dir, config.DefaultAssistant()), nil }})
	var err error

	// a trigger the job does not know, and a database that cannot be used
	_, err = client.FactsRun(context.Background(), researchclient.FactsRunRequest{Now: now, Trigger: "other"})
	var status *clients.StatusError
	if !errors.As(err, &status) || status.Status != http.StatusBadRequest {
		t.Errorf("%v", err)
	}
	broken := contracttest.EmptyDB(t)
	pool, err := broken.DB()
	if err != nil {
		t.Fatal(err)
	}
	_ = pool.Close()
	client = dailyClient(t, research.Deps{DB: broken, Facts: func() (facts.Job, error) { return job(dir, config.DefaultAssistant()), nil }})
	_, err = client.FactsRun(context.Background(), researchclient.FactsRunRequest{Now: now, Trigger: "scheduled"})
	if !errors.As(err, &status) || status.Status != http.StatusServiceUnavailable {
		t.Fatalf("%v", err)
	}
	var body struct{ Error, Detail string }
	if err := json.Unmarshal(status.Body, &body); err != nil || body.Error != "database_unavailable" || body.Detail == "" {
		t.Errorf("%s %v", status.Body, err)
	}
}

// The final brief of a stored run is Python's render_brief(view, final=True): the cases of the view scenarios.
func TestBriefRenderEndpoint(t *testing.T) {
	for _, c := range golden.ContractCases(t, "scenarios", "view.") {
		t.Run(c.Name, func(t *testing.T) {
			var in struct {
				Calls []struct {
					Session basis.Date          `json:"session"`
					Cutoff  time.Time           `json:"cutoff"`
					Config  json.RawMessage     `json:"config"`
					Run     facts.RunFacts      `json:"run"`
					Tables  map[string][]string `json:"tables"`
				} `json:"calls"`
			}
			c.Decode(t, &in)
			var out struct {
				Calls []struct{ Final string } `json:"calls"`
			}
			if err := json.Unmarshal(c.Output, &out); err != nil {
				t.Fatal(err)
			}
			call := in.Calls[0]
			if call.Run.Checkups == nil {
				t.Skip("a view of check-ups that are not given")
			}
			conn := dbtest.Migrated(t)
			dbtest.LoadRows(t, conn, call.Tables)
			storeRun(t, conn, call.Session, call.Run)
			path := filepath.Join(t.TempDir(), "assistant.json")
			if err := os.WriteFile(path, call.Config, 0o600); err != nil {
				t.Fatal(err)
			}
			client := dailyClient(t, research.Deps{DB: conn,
				Assistant: func() (config.Assistant, error) { return config.LoadAssistant(path) }})
			got, err := client.RenderBrief(context.Background(), call.Session, call.Cutoff, "/b/x.md")
			if err != nil {
				t.Fatal(err)
			}
			if got.Markdown != out.Calls[0].Final {
				t.Errorf("got:\n%s\nwant:\n%s", got.Markdown, out.Calls[0].Final)
			}
			if len(got.DiscordLines) == 0 || got.DiscordLines[len(got.DiscordLines)-1] != "简报文件：/b/x.md" {
				t.Errorf("%q", got.DiscordLines)
			}
		})
	}
}

// storeRun is the run the facts job would have written for these facts.
func storeRun(t *testing.T, conn *gorm.DB, session basis.Date, run facts.RunFacts) {
	t.Helper()
	market, err := json.Marshal(run.Market)
	if err != nil {
		t.Fatal(err)
	}
	coverage, err := json.Marshal(run.Coverage)
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Exec("INSERT INTO v3_runs (run_id, session, trigger, status, market, factors, coverage, holdings, "+
		"draft_md, started_at, finished_at, created_at) VALUES ('stored', ?, 'scheduled', 'ok', ?::jsonb, '{}', ?::jsonb, "+
		"'[]', '', now(), now(), now() + interval '1 hour')", session, string(market), string(coverage)).Error; err != nil {
		t.Fatal(err)
	}
	rows := []repository.NewCheckup{}
	for _, row := range run.Checkups {
		rows = append(rows, repository.NewCheckup{Session: session.Time(), Ticker: row.Ticker, Role: row.Role,
			Status: row.Status, Trend: row.Trend, Body: row})
	}
	if _, err := repository.InsertCheckups(conn, "stored", rows); err != nil {
		t.Fatal(err)
	}
}

func TestCloseUnprocessed(t *testing.T) {
	conn := contracttest.EmptyDB(t)
	if err := conn.Exec("INSERT INTO v3_signals (ticker, session, kind, close, outcome) VALUES " +
		"('AAA', '2026-11-04', 'pullback_end', 1, NULL), ('BBB', '2026-11-04', 'range_breakout', 1, 'vetoed'), " +
		"('CCC', '2026-11-04', 'trend_break', 1, NULL), ('DDD', '2026-11-03', 'oversold_base', 1, NULL), " +
		"('EEE', '2026-11-04', 'oversold_base', 1, NULL)").Error; err != nil {
		t.Fatal(err)
	}
	var day basis.Date
	if err := day.UnmarshalJSON([]byte(`"2026-11-04"`)); err != nil {
		t.Fatal(err)
	}
	client := dailyClient(t, research.Deps{DB: conn})
	closed, err := client.CloseUnprocessed(context.Background(), day)
	if err != nil || closed != 2 {
		t.Fatalf("%d %v", closed, err)
	}
	var outcomes string
	if err := conn.Raw("SELECT string_agg(ticker || '=' || COALESCE(outcome, '-'), ' ' ORDER BY ticker) FROM v3_signals").
		Row().Scan(&outcomes); err != nil {
		t.Fatal(err)
	}
	if outcomes != "AAA=unprocessed BBB=vetoed CCC=- DDD=- EEE=unprocessed" {
		t.Errorf("%s", outcomes)
	}
}
