package yahoo

// The headline filter and the calendar rule against contracts/golden/adapters, the answers of the Python adapters.

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/wnjoon/go-yfinance/pkg/client"
	"github.com/wnjoon/go-yfinance/pkg/models"

	"github.com/boreasward/Bearing/backend/internal/platform/golden"
)

func TestTimeoutsAreTheirOwnNetworkKind(t *testing.T) {
	slow := fail("news of X", client.WrapTimeoutError(errors.New("slow")))
	down := fail("news of X", client.WrapNetworkError(errors.New("down")))
	if !errors.Is(slow, ErrTimeout) || !errors.Is(slow, ErrNetwork) || errors.Is(down, ErrTimeout) {
		t.Errorf("slow %v, down %v", slow, down)
	}
}

func TestNewsMatchesPython(t *testing.T) {
	for _, c := range golden.Prefixed(t, golden.Load(t, "adapters/news"), "news.") {
		t.Run(c.Name, func(t *testing.T) {
			var in struct {
				Ticker string `json:"ticker"`
				Raw    []struct {
					Title   string   `json:"title"`
					Link    string   `json:"link"`
					Pub     string   `json:"publisher"`
					Time    int64    `json:"providerPublishTime"`
					Related []string `json:"relatedTickers"`
				} `json:"raw"`
			}
			c.Decode(t, &in)
			source := &fakeSource{}
			for _, r := range in.Raw {
				source.news = append(source.news, models.SearchNews{Title: r.Title, Link: r.Link, Publisher: r.Pub,
					PublishTime: r.Time, RelatedTickers: r.Related})
			}
			items, err := (&Client{source: source}).News(context.Background(), in.Ticker, 20)
			if err != nil {
				t.Fatal(err)
			}
			var want struct {
				Rows []struct {
					Title, URL, Publisher string
					PublishedAt           *time.Time `json:"published_at"`
				} `json:"rows"`
			}
			if err := json.Unmarshal(c.Output, &want); err != nil {
				t.Fatal(err)
			}
			if len(items) != len(want.Rows) {
				t.Fatalf("%d items, want %d: %+v", len(items), len(want.Rows), items)
			}
			for i, row := range want.Rows {
				got := items[i]
				var published time.Time
				if row.PublishedAt != nil {
					published = *row.PublishedAt
				}
				if got.Title != row.Title || got.URL != row.URL || got.Publisher != row.Publisher ||
					!got.PublishedAt.Equal(published) {
					t.Errorf("item %d: %+v, want %+v", i, got, row)
				}
			}
		})
	}
}

func TestCalendarMatchesPython(t *testing.T) {
	for _, c := range golden.Prefixed(t, golden.Load(t, "adapters/earnings"), "calendar.") {
		t.Run(c.Name, func(t *testing.T) {
			var in struct {
				Today string   `json:"today"`
				Dates []string `json:"dates"`
			}
			c.Decode(t, &in)
			source := &fakeSource{calendar: &models.Calendar{}}
			for _, text := range in.Dates {
				source.calendar.EarningsDate = append(source.calendar.EarningsDate, day(text).Add(12*time.Hour))
			}
			found, err := (&Client{source: source}).NextEarnings(context.Background(), "SNDK", day(in.Today))
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]any{"status": "unknown", "earnings_date": nil}
			if found != nil {
				got = map[string]any{"status": "known", "earnings_date": found.Format(time.DateOnly)}
			}
			c.Check(t, got)
		})
	}
}
