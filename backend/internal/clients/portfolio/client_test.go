package portfolio_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/clients"
	client "github.com/boreasward/Bearing/backend/internal/clients/portfolio"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/platform/toolapi"
	"github.com/boreasward/Bearing/backend/internal/portfolio"
)

// session is the trading day of the seed's latest run.
func session(t *testing.T) basis.Date {
	t.Helper()
	var d basis.Date
	if err := d.UnmarshalJSON([]byte(`"2026-11-04"`)); err != nil {
		t.Fatal(err)
	}
	return d
}

func serve(t *testing.T) client.Client {
	t.Helper()
	server := httptest.NewServer(portfolio.New(portfolio.Deps{
		DB:        contracttest.SeededDB(t),
		Now:       func() time.Time { return contracttest.SeedNow },
		Assistant: func() (config.Assistant, error) { return config.DefaultAssistant(), nil },
	}))
	t.Cleanup(server.Close)
	return client.New(server.URL, nil)
}

func TestPlanContext(t *testing.T) {
	got, err := serve(t).PlanContext(context.Background(), session(t), contracttest.SeedNow)
	if err != nil {
		t.Fatal(err)
	}
	// plans_by_status(("pending","open")): newest first
	var tickers []string
	for _, p := range got.Plans {
		tickers = append(tickers, p.Ticker+":"+p.Status)
	}
	if len(got.Plans) != 3 || got.Plans[0].Thesis == "" || got.Plans[0].ID == 0 {
		t.Fatalf("plans = %v", tickers)
	}
	action := got.Actions["AAA"]
	if len(got.Actions) != 2 || action.Kind != "stop_order" || action.Text != "未确认止损单" || action.Stop == nil ||
		*action.Stop != "36.00" || action.Reason != nil || action.SellQuantity != nil || action.StaleQuantity {
		t.Fatalf("actions = %+v", got.Actions)
	}
}

func TestPlanCardIsTheListItem(t *testing.T) {
	c := serve(t)
	card, err := c.PlanCard(context.Background(), 1, session(t), contracttest.SeedNow)
	if err != nil {
		t.Fatal(err)
	}
	var want struct {
		Plans []json.RawMessage `json:"plans"`
	}
	if err := json.Unmarshal(contracttest.Snapshot(t, "GET_plans.json").Body, &want); err != nil {
		t.Fatal(err)
	}
	if err := contracttest.Equivalent(want.Plans[1], card); err != nil {
		t.Fatal(err)
	}
	_, err = c.PlanCard(context.Background(), 999999, session(t), contracttest.SeedNow)
	var answered *clients.StatusError
	if !errors.As(err, &answered) || answered.Status != http.StatusNotFound ||
		contracttest.Equivalent([]byte(`{"error":"unknown_plan"}`), answered.Body) != nil {
		t.Fatalf("err = %v", err)
	}
}

func TestPlanRow(t *testing.T) {
	c := serve(t)
	got, err := c.Plan(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != 1 || got.Ticker != "AAA" || got.Status != "open" || got.Session.String() == "0001-01-01" {
		t.Fatalf("plan = %+v", got)
	}
	if _, err := c.Plan(context.Background(), 999999); !notFound(err) {
		t.Fatalf("err = %v", err)
	}
}

func TestUnreachableAndFailingServices(t *testing.T) {
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer failing.Close()
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	for _, url := range []string{failing.URL, closed.URL} {
		_, err := client.New(url, nil).Plan(context.Background(), 1)
		if err == nil || notFound(err) {
			t.Errorf("%s: err = %v", url, err)
		}
	}
}

func notFound(err error) bool {
	var answered *clients.StatusError
	return errors.As(err, &answered) && answered.Status == http.StatusNotFound
}

func TestTool(t *testing.T) {
	got, err := serve(t).Tool(context.Background(), "get_plans", toolapi.Request{
		Ctx: toolapi.Ctx{Session: "2026-11-04", CutoffAt: "2026-11-05T03:30:00Z", Mode: "chat", Origin: "chat", AgentSession: "a"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var data struct {
		Plans []struct {
			Ticker string `json:"ticker"`
		} `json:"plans"`
	}
	if err := json.Unmarshal(got.Data, &data); err != nil || len(data.Plans) != 3 || got.Error != "" {
		t.Fatalf("get_plans = %s %q (%v)", got.Data, got.Error, err)
	}
	if _, err := serve(t).Tool(context.Background(), "nope", toolapi.Request{}); !errors.Is(err, toolapi.ErrUnavailable) {
		t.Fatalf("unknown tool: %v", err)
	}
}
