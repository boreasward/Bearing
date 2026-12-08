package handler_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"gorm.io/gorm"

	portfolioclient "github.com/boreasward/Bearing/backend/internal/clients/portfolio"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
	"github.com/boreasward/Bearing/backend/internal/portfolio"
	"github.com/boreasward/Bearing/backend/internal/research"
)

func same(t *testing.T, name string, want json.RawMessage, response *httptest.ResponseRecorder) {
	t.Helper()
	if response.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", name, response.Code, response.Body.String())
	}
	diffs, err := golden.Compare(want, response.Body.Bytes())
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	for i, diff := range diffs {
		if i == 10 {
			t.Errorf("%s: %d differences in total", name, len(diffs))
			break
		}
		t.Errorf("%s: %s", name, diff)
	}
}

// contracts/scenarios/watchlist.live_checkup.json: only one stock has a stored check-up for the session, so the others
// are computed here and must read as Python's pages do.
func TestWatchlistComputesCheckupWithoutStoredRow(t *testing.T) {
	c := golden.Named(t, golden.LoadContract(t, "scenarios"), "watchlist.live_checkup")
	var in struct {
		Cutoff time.Time           `json:"cutoff"`
		Tables map[string][]string `json:"tables"`
	}
	c.Decode(t, &in)
	var want struct {
		Overview json.RawMessage            `json:"overview"`
		Details  map[string]json.RawMessage `json:"details"`
	}
	if err := json.Unmarshal(c.Output, &want); err != nil {
		t.Fatal(err)
	}
	conn := dbtest.Migrated(t)
	dbtest.LoadRows(t, conn, in.Tables)
	f := startAt(t, conn, func() time.Time { return in.Cutoff })

	same(t, "overview", want.Overview, f.get("/api/watchlist"))
	if len(want.Details) < 10 {
		t.Fatalf("only %d detail pages in the scenario", len(want.Details))
	}
	for ticker, detail := range want.Details {
		same(t, ticker, detail, f.get("/api/watchlist/"+ticker))
	}
	var stored int64
	if err := conn.Raw("SELECT count(*) FROM v3_checkups").Scan(&stored).Error; err != nil || stored != 1 {
		t.Errorf("a computed check-up was stored: %d rows, %v", stored, err)
	}
}

// The same on the page snapshots' data: without MSFT's stored row both pages still answer, with no Python anywhere.
func TestWatchlistAnswersWithoutPython(t *testing.T) {
	conn := contracttest.SeededDB(t)
	if err := conn.Exec(`DELETE FROM v3_checkups WHERE ticker = 'MSFT'`).Error; err != nil {
		t.Fatal(err)
	}
	f := startAt(t, conn, clock)
	for _, target := range []string{"/api/watchlist", "/api/watchlist/msft"} {
		if got := f.get(target); got.Code != http.StatusOK {
			t.Errorf("%s: %d %s", target, got.Code, got.Body.String())
		}
	}
}

// startAt wires research to a real portfolio service at the clock now.
func startAt(t *testing.T, conn *gorm.DB, now func() time.Time) *fixture {
	t.Helper()
	other := httptest.NewServer(portfolio.New(portfolio.Deps{DB: conn, Now: now, Assistant: assistant}))
	t.Cleanup(other.Close)
	return &fixture{handler: research.New(research.Deps{
		DB: conn, Now: now, Assistant: assistant, Portfolio: portfolioclient.New(other.URL, nil),
	})}
}
