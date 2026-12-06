package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/yahoo"
)

// offline answers every request with a network failure.
type offline struct{}

func (offline) DailyBars(context.Context, string, time.Time, time.Time) ([]yahoo.Bar, []time.Time, error) {
	return nil, nil, fmt.Errorf("x: %w", yahoo.ErrNetwork)
}

func (offline) NextEarnings(context.Context, string, time.Time) (*time.Time, error) {
	return nil, fmt.Errorf("x: %w", yahoo.ErrNetwork)
}

func (offline) News(context.Context, string, int) ([]yahoo.NewsItem, error) {
	return nil, fmt.Errorf("x: %w", yahoo.ErrNetwork)
}

func TestYahooCompareFailsWhenAnyPartFails(t *testing.T) {
	var out bytes.Buffer
	err := runYahooCompare(context.Background(), offline{}, "../../../contracts/yahoo",
		"http://user:secret@127.0.0.1:1082", "", &out)
	if err == nil || !strings.Contains(err.Error(), "日线、财报日、资讯、异常") {
		t.Fatalf("err = %v", err)
	}
	text := out.String()
	for _, want := range []string{"结论：未通过", "| NVDA |", "代理：http://127.0.0.1:1082"} {
		if !strings.Contains(text, want) {
			t.Errorf("output lacks %q", want)
		}
	}
	if strings.Contains(text, "secret") {
		t.Error("the proxy password was printed")
	}
}

func TestYahooCompareWritesTheFullListOfDifferences(t *testing.T) {
	path := filepath.Join(t.TempDir(), "diffs.csv")
	var out bytes.Buffer
	if err := runYahooCompare(context.Background(), offline{}, "../../../contracts/yahoo", "", path, &out); err == nil {
		t.Fatal("an offline run passed")
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.HasPrefix(string(data), "section,ticker,date,field,python,go\n") ||
		!strings.Contains(string(data), "earnings,AAPL,,next_earnings,") {
		t.Fatalf("diffs = %.200s, %v", data, err)
	}
}

func TestYahooCompareNeedsTheReference(t *testing.T) {
	var out bytes.Buffer
	if err := runYahooCompare(context.Background(), offline{}, t.TempDir(), "", "", &out); err == nil || out.Len() != 0 {
		t.Fatalf("err = %v, stdout = %q", err, out.String())
	}
}

func TestYahooCompareDefaultsToTheRepositoryReference(t *testing.T) {
	command, _, err := newRootCommand().Find([]string{"yahoo-compare"})
	if err != nil || command.Name() != "yahoo-compare" || command.Flags().Lookup("contracts") == nil ||
		command.Flags().Lookup("diffs") == nil {
		t.Fatalf("command = %v, %v", command.Name(), err)
	}
}
