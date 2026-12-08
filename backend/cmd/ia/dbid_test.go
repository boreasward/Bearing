package main

import (
	"context"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/agent"
	"github.com/boreasward/Bearing/backend/internal/clients"
	"github.com/boreasward/Bearing/backend/internal/marketdata"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/portfolio"
	"github.com/boreasward/Bearing/backend/internal/research"
)

// The daily job asks every service which database it is on before it writes anything (AC-27).
func TestDBIDRoutes(t *testing.T) {
	conn := contracttest.EmptyDB(t)
	want, err := db.Fingerprint(conn)
	if err != nil {
		t.Fatal(err)
	}
	services := map[string]*httptest.Server{
		"research":   httptest.NewServer(research.New(research.Deps{DB: conn})),
		"portfolio":  httptest.NewServer(portfolio.New(portfolio.Deps{DB: conn})),
		"agent":      httptest.NewServer(agent.New(agent.Deps{DB: conn})),
		"marketdata": httptest.NewServer(marketdata.New(config.Config{DatabaseURL: os.Getenv("INVESTMENT_ASSISTANT_TEST_DATABASE_URL")}, nil)),
	}
	for name, server := range services {
		defer server.Close()
		if err := clients.Healthy(context.Background(), server.URL); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		got, err := clients.Fingerprint(context.Background(), server.URL)
		if err != nil || got != want {
			t.Errorf("%s: %q %v, want %q", name, got, err, want)
		}
	}
	gone := httptest.NewServer(nil)
	gone.Close()
	if clients.Healthy(context.Background(), gone.URL) == nil {
		t.Error("a service that is not there is healthy")
	}
}
