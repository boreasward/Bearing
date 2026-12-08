package handler_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gorm.io/gorm"

	researchclient "github.com/boreasward/Bearing/backend/internal/clients/research"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/portfolio"
)

// research is a research service that records the sessions it is asked about.
type research struct {
	researchclient.Client // the today page asks only for the signals
	asked                 []string
	err                   error
}

func (r *research) SignalsToday(_ context.Context, session basis.Date) (json.RawMessage, error) {
	r.asked = append(r.asked, session.String())
	return json.RawMessage(`[{"ticker":"A"},{"ticker":"B"}]`), r.err
}

func today(t *testing.T, conn *gorm.DB, other *research) *httptest.ResponseRecorder {
	t.Helper()
	engine := portfolio.New(portfolio.Deps{
		DB: conn, Now: func() time.Time { return contracttest.SeedNow },
		Assistant: func() (config.Assistant, error) { return config.DefaultAssistant(), nil }, Research: other,
	})
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/today", nil))
	return recorder
}

func TestTodayCountsTheSignalsOfTheSession(t *testing.T) {
	other := &research{}
	recorder := today(t, contracttest.SeededDB(t), other)
	var body struct {
		Signals []any          `json:"signals"`
		Counts  map[string]int `json:"counts"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err, recorder.Body.String())
	}
	if recorder.Code != http.StatusOK || len(body.Signals) != 2 || body.Counts["signals"] != 2 ||
		len(other.asked) != 1 || other.asked[0] != "2026-11-04" {
		t.Fatalf("%d %s asked %v", recorder.Code, recorder.Body.String(), other.asked)
	}
}

// Without a run the page still opens: no session, nothing to do, and research is not asked.
func TestTodayWithoutARunDoesNotAskResearch(t *testing.T) {
	other := &research{err: errors.New("down")}
	recorder := today(t, contracttest.EmptyDB(t), other)
	if recorder.Code != http.StatusOK || len(other.asked) != 0 {
		t.Fatalf("%d %s asked %v", recorder.Code, recorder.Body.String(), other.asked)
	}
}

func TestTodayWithResearchDownIsA502(t *testing.T) {
	recorder := today(t, contracttest.SeededDB(t), &research{err: errors.New("down")})
	if recorder.Code != http.StatusBadGateway || recorder.Body.String() != "{\n  \"error\": \"upstream_unavailable\"\n}" {
		t.Fatalf("%d %q", recorder.Code, recorder.Body.String())
	}
}

// cutoff_at is the clock of the process (datetime.now(UTC) in Python), not a value of the database: it stays +00:00
// when the session of the connection is in another zone, with a run and without one.
func TestTodayCutoffIsUTCOnAnyDatabaseZone(t *testing.T) {
	conn := contracttest.SeededDBIn(t, "Asia/Shanghai")
	want := basis.Isoformat(contracttest.SeedNow.UTC())
	check := func(name string, session any) {
		t.Helper()
		recorder := today(t, conn, &research{})
		var body map[string]any
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatal(err, recorder.Body.String())
		}
		if body["session"] != session || body["cutoff_at"] != want {
			t.Errorf("%s: session %v cutoff_at %v, want %v %s", name, body["session"], body["cutoff_at"], session, want)
		}
	}
	check("with a run", "2026-11-04")
	if err := conn.Exec("TRUNCATE v3_runs CASCADE").Error; err != nil {
		t.Fatal(err)
	}
	check("without a run", nil)
}

// get_today swallows the ValueError of web_env and reads the configuration a second time with no handler of its own, so
// what load_config refuses reaches app.py's: the whole message as the error, no detail. With a run and without one.
func TestTodayAnswersARefusedConfigurationWhole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	if err := os.WriteFile(path, []byte("{oops"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, conn := range map[string]*gorm.DB{"with a run": contracttest.SeededDB(t), "without a run": contracttest.EmptyDB(t)} {
		engine := portfolio.New(portfolio.Deps{
			DB: conn, Now: func() time.Time { return contracttest.SeedNow },
			Assistant: func() (config.Assistant, error) { return config.LoadAssistant(path) }, Research: &research{},
		})
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/today", nil))
		want := "{\n  \"error\": \"Expecting property name enclosed in double quotes: line 1 column 2 (char 1)\"\n}"
		if recorder.Code != http.StatusBadRequest || recorder.Body.String() != want {
			t.Errorf("%s: %d %s", name, recorder.Code, recorder.Body.String())
		}
	}
}
