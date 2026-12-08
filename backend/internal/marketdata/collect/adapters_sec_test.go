package collect_test

// sec_filings, fundamentals and sector over canned HTTP answers, compared with the Python adapters' answers.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/pyjson"
	"github.com/boreasward/Bearing/backend/internal/marketdata/collect"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/sec"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

type answered struct {
	Status int    `json:"status"`
	Body   string `json:"body"`
}

type secInput struct {
	Ticker    string              `json:"ticker"`
	Start     string              `json:"start"`
	End       string              `json:"end"`
	Now       *time.Time          `json:"now"`
	UserAgent bool                `json:"user_agent"`
	Responses map[string]answered `json:"responses"`
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func secSources(t *testing.T, in secInput) collect.Datasources {
	t.Helper()
	agent := ""
	if in.UserAgent {
		agent = "fixture-agent @"
	}
	root, err := config.RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	return collect.Datasources{SectorGroups: collect.SectorGroupsFrom(root),
		SEC: sec.New(sec.Options{EvidenceDir: t.TempDir(), UserAgent: agent, Sleep: func(time.Duration) {},
			Throttle: time.Nanosecond,
			Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				found, ok := in.Responses[r.URL.String()]
				if !ok {
					found = answered{404, "not found"}
				}
				return &http.Response{StatusCode: found.Status, Header: http.Header{},
					Body: io.NopCloser(strings.NewReader(found.Body))}, nil
			})})}
}

func secFetch(t *testing.T, family string, in secInput) (collect.Output, error) {
	t.Helper()
	end := session
	if in.End != "" {
		end = date(in.End)
	}
	start := end.AddDate(0, 0, -420)
	if in.Start != "" {
		start = date(in.Start)
	}
	a := find(t, secSources(t, in), family)
	return a.Sources[0].Fetch(context.Background(), collect.Request{Target: in.Ticker, Session: end, Start: start,
		End: end, Now: now})
}

// secFailure is the error as the exporter writes it.
func secFailure(err error) map[string]any {
	out := failureJSON(err)
	out["target"], out["attempts"] = nil, nil
	var failure *httpx.Error
	if errors.As(err, &failure) {
		if failure.Target != "" {
			out["target"] = failure.Target
		}
		if len(failure.Attempts) > 0 {
			out["attempts"] = len(failure.Attempts)
		}
	}
	return out
}

func attemptsOf(out collect.Output) any {
	if out.Inner == nil {
		return nil
	}
	return len(out.Inner.Attempts)
}

func utc(t *time.Time) any {
	if t == nil {
		return nil
	}
	return pyjson.Isoformat(t.UTC())
}

func TestSECFilingsMatchPython(t *testing.T) {
	for _, c := range golden.Load(t, "adapters/sec_filings") {
		t.Run(c.Name, func(t *testing.T) {
			var in secInput
			c.Decode(t, &in)
			out, err := secFetch(t, "sec_filings", in)
			if err != nil {
				c.Check(t, secFailure(err))
				return
			}
			metas := []map[string]any{}
			var listings []collect.FilingListing
			var dropped int
			var latest any
			newest := ""
			for _, f := range out.Rows.([]sec.Filing) {
				metas = append(metas, map[string]any{"ticker": f.Ticker, "form": f.Form, "filing_date": f.FilingDate,
					"accession_number": f.AccessionNumber, "primary_document": f.PrimaryDocument,
					"edgar_url": f.EdgarURL, "index_url": f.IndexURL, "accepted_at": utc(f.AcceptedAt), "items": f.Items})
				if f.AcceptedAt != nil && f.AcceptedAt.After(*in.Now) {
					dropped++
					continue
				}
				newest = max(newest, f.FilingDate)
				listings = append(listings, collect.FilingListing{Ticker: f.Ticker, Form: f.Form, EdgarURL: f.EdgarURL,
					Items: f.Items, AcceptedAt: f.AcceptedAt})
			}
			if newest != "" {
				latest = newest
			}
			news := []map[string]any{}
			for _, item := range collect.FilingNews(listings) {
				news = append(news, map[string]any{"source": item.Source, "title": item.Title, "url": item.URL,
					"publisher": item.Publisher, "published_at": utc(item.PublishedAt), "tickers": item.Tickers})
			}
			c.Check(t, map[string]any{"metas": metas, "attempts": attemptsOf(out), "dropped": dropped, "news": news,
				"latest": latest})
		})
	}
}

func TestFundamentalsMatchPython(t *testing.T) {
	for _, c := range golden.Load(t, "adapters/fundamentals") {
		t.Run(c.Name, func(t *testing.T) {
			var in secInput
			c.Decode(t, &in)
			out, err := secFetch(t, "fundamentals", in)
			if err != nil {
				c.Check(t, secFailure(err))
				return
			}
			rows := []map[string]any{}
			for _, row := range out.Rows.([]model.Observation) {
				if path, _ := row.Payload["snapshot_path"].(string); !strings.HasSuffix(path, ".raw") {
					t.Errorf("snapshot path: %v", row.Payload["snapshot_path"])
				}
				delete(row.Payload, "snapshot_path")
				if conflicts, ok := row.Payload["conflicts"].([]any); ok {
					for _, candidate := range conflicts {
						delete(candidate.(map[string]any), "snapshot_path")
					}
				}
				payload, err := pyjson.Dumps(row.Payload)
				if err != nil {
					t.Fatal(err)
				}
				rows = append(rows, map[string]any{"natural_key": row.NaturalKey, "disclosed_at": row.DisclosedAt,
					"source_url": row.SourceURL, "source_hash": row.SourceHash, "payload": payload})
			}
			c.Check(t, map[string]any{"attempts": attemptsOf(out), "rows": rows})
		})
	}
}

func TestSectorMatchesPython(t *testing.T) {
	for _, c := range golden.Load(t, "adapters/sector") {
		t.Run(c.Name, func(t *testing.T) {
			var in secInput
			c.Decode(t, &in)
			out, err := secFetch(t, "sector", in)
			if err != nil {
				c.Check(t, secFailure(err))
				return
			}
			row := out.Rows.(model.Sector)
			c.Check(t, map[string]any{"attempts": attemptsOf(out),
				"row": map[string]any{"sic": row.SIC, "sic_description": row.SICDescription, "group": row.Group}})
		})
	}
}

func TestSectorOverridesWin(t *testing.T) {
	override, group := "特例", "电子"
	groups := map[string]*string{"36": &group}
	overrides := map[string]*string{"SNDK": &override, "MU": nil}
	for _, c := range []struct {
		ticker, sic string
		want        *string
	}{{"SNDK", "3672", &override}, {"MU", "3672", nil}, {"AMD", "3672", &group}, {"AMD", "", nil}} {
		var sic *string
		if c.sic != "" {
			sic = &c.sic
		}
		if got := collect.ClassifySector(sic, c.ticker, groups, overrides); got != c.want {
			t.Errorf("%s: %v", c.ticker, got)
		}
	}
}

// The three stores against a disposable schema.
func TestSECAdaptersStore(t *testing.T) {
	conn := disposable(t)
	deps := collect.NewDeps(conn)
	deps.Sleep = func(time.Duration) {}
	cases := golden.Load(t, "adapters/sec_filings")
	var filings, facts, industry secInput
	golden.Named(t, cases, "sec_filings.recent_and_archive").Decode(t, &filings)
	golden.Named(t, golden.Load(t, "adapters/fundamentals"), "fundamentals.facts_and_conflicts").Decode(t, &facts)
	golden.Named(t, golden.Load(t, "adapters/sector"), "sector.semiconductors").Decode(t, &industry)
	if err := conn.Exec("INSERT INTO filings (ticker, form, filing_date, accession_number, primary_document, " +
		"file_path, downloaded_at, created_at) VALUES ('SNDK', '10-Q', '2026-11-05', '0000002000-26-000003', " +
		"'doc3.htm', 'x', now(), now())").Error; err != nil {
		t.Fatal(err)
	}
	record := func(family string, in secInput, at time.Time) string {
		t.Helper()
		tally := run(t, find(t, secSources(t, in), family), []string{"SNDK"}, func(o *collect.RunOptions) {
			o.Deps, o.Now, o.Session = deps, at, date("2026-11-20")
		})
		r := tally.RecordFor("SNDK")
		encoded, err := json.Marshal([]any{r.OK, r.Rows, r.Latest, r.Reason})
		if err != nil {
			t.Fatal(err)
		}
		return string(encoded)
	}
	cutoff := *filings.Now
	for _, c := range []struct {
		family string
		in     secInput
		want   string
	}{
		// one 8-K news item and one filing whose acceptance was filled
		{"sec_filings", filings, `[true,2,"2026-11-19",null]`},
		{"sec_filings", filings, `[true,0,"2026-11-19",null]`},
		{"fundamentals", facts, `[true,6,"2026-11-09T00:00:00+00:00",null]`},
		{"fundamentals", facts, `[true,0,"2026-11-09T00:00:00+00:00",null]`},
		{"sector", industry, `[true,1,"2026-11-20T23:30:00+00:00",null]`},
	} {
		if got := record(c.family, c.in, cutoff); got != c.want {
			t.Errorf("%s: %s, want %s", c.family, got, c.want)
		}
	}
	if got := record("sector", industry, cutoff.Add(24*time.Hour)); got != `[true,0,"2026-11-20T23:30:00+00:00",null]` {
		t.Errorf("unchanged sector: %s", got)
	}
}
