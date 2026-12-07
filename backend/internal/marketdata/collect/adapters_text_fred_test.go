package collect_test

// sec_text and fred over canned HTTP answers, compared with the Python adapters' answers.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/marketdata/collect"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/fred"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/sec"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
)

type textAnswer struct {
	Status  int    `json:"status"`
	Body    string `json:"body"`
	Timeout bool   `json:"timeout"`
}

type archived struct {
	Ticker          string            `json:"ticker"`
	AccessionNumber string            `json:"accession_number"`
	Form            string            `json:"form"`
	Path            string            `json:"path"`
	Attachments     []string          `json:"attachments"`
	DocumentURLs    map[string]string `json:"document_urls"`
}

type textInput struct {
	Ticker    string                         `json:"ticker"`
	Session   string                         `json:"session"`
	Now       time.Time                      `json:"now"`
	UserAgent bool                           `json:"user_agent"`
	Calls     int                            `json:"calls"`
	Responses map[string]textAnswer          `json:"responses"`
	Files     map[string]string              `json:"files"`
	Indexed   map[string]string              `json:"indexed"`
	Prior     map[string][]map[string]string `json:"prior"`
	Monitor   map[string]archived            `json:"monitor"`
}

type timedOut struct{}

func (timedOut) Error() string   { return "read timed out" }
func (timedOut) Timeout() bool   { return true }
func (timedOut) Temporary() bool { return true }

// textRun is the case's directory tree and the sources over it.
type textRun struct {
	root, state, evidence string
	requested             int
	asked                 func(*http.Request) // told of every request, when set
}

func newTextRun(t *testing.T, in textInput) *textRun {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &textRun{root: filepath.Join(base, "filings"), evidence: filepath.Join(base, "evidence")}
	save := func(path, content string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for relative, content := range in.Files {
		save(filepath.Join(r.root, relative), content)
	}
	if in.Monitor != nil {
		r.state = filepath.Join(base, "monitor")
		records := map[string]any{}
		for key, meta := range in.Monitor {
			meta.Path = filepath.Join(r.root, meta.Path)
			urls := map[string]string{}
			for i, p := range meta.Attachments {
				meta.Attachments[i] = filepath.Join(r.root, p)
				urls[meta.Attachments[i]] = meta.DocumentURLs[p]
			}
			meta.DocumentURLs = urls
			records[key] = map[string]any{"meta": meta}
		}
		content, err := json.Marshal(map[string]any{"version": 1, "files": records})
		if err != nil {
			t.Fatal(err)
		}
		save(filepath.Join(r.state, "state.json"), string(content))
	}
	return r
}

func (r *textRun) sources(t *testing.T, in textInput) collect.Datasources {
	t.Helper()
	agent := ""
	if in.UserAgent {
		agent = "fixture-agent @"
	}
	transport := roundTrip(func(request *http.Request) (*http.Response, error) {
		r.requested++
		if r.asked != nil {
			r.asked(request)
		}
		found, ok := in.Responses[request.URL.String()]
		if !ok {
			found = textAnswer{Status: 404, Body: "not found"}
		}
		if found.Timeout {
			return nil, timedOut{}
		}
		return &http.Response{StatusCode: found.Status, Header: http.Header{},
			Body: io.NopCloser(strings.NewReader(found.Body))}, nil
	})
	return collect.Datasources{
		SEC: sec.New(sec.Options{EvidenceDir: r.evidence, UserAgent: agent, Sleep: func(time.Duration) {},
			Throttle: time.Nanosecond, Transport: transport}),
		Texts: collect.TextSettings{Dir: r.root, MonitorStateDir: r.state,
			Known: func(context.Context, string) (map[string]string, map[string][]any, error) {
				indexed, prior := map[string]string{}, map[string][]any{}
				for accession, path := range in.Indexed {
					indexed[accession] = filepath.Join(r.root, path)
				}
				for accession, items := range in.Prior {
					for _, item := range items {
						prior[accession] = append(prior[accession], map[string]any{"url": item["url"],
							"sha256": item["sha256"], "path": filepath.Join(r.root, item["path"])})
					}
				}
				return indexed, prior, nil
			}},
	}
}

func (r *textRun) short(path string) string {
	return strings.TrimPrefix(path, r.root+string(filepath.Separator))
}

func (r *textRun) rows(filings []collect.TextFiling) []map[string]any {
	out := []map[string]any{}
	for _, f := range filings {
		attachments := []string{}
		for _, p := range f.Attachments {
			attachments = append(attachments, r.short(p))
		}
		urls := map[string]string{}
		for p, u := range f.DocumentURLs {
			urls[r.short(p)] = u
		}
		out = append(out, map[string]any{"ticker": f.Ticker, "form": f.Form, "filing_date": f.FilingDate,
			"accession_number": f.AccessionNumber, "primary_document": f.PrimaryDocument, "edgar_url": f.EdgarURL,
			"accepted_at": utc(f.AcceptedAt), "items": f.Items, "path": r.short(f.Path), "attachments": attachments,
			"document_urls": urls, "downloaded": f.Downloaded, "downloaded_documents": f.DownloadedDocuments})
	}
	return out
}

func TestSECTextMatchesPython(t *testing.T) {
	for _, c := range golden.Load(t, "adapters/sec_text") {
		t.Run(c.Name, func(t *testing.T) {
			var in textInput
			c.Decode(t, &in)
			r := newTextRun(t, in)
			calls := []map[string]any{}
			end := date(in.Session)
			for range in.Calls {
				before := r.requested
				out, err := find(t, r.sources(t, in), "sec_text").Sources[0].Fetch(context.Background(), collect.Request{
					Target: in.Ticker, Session: end, Start: end.AddDate(0, 0, -420), End: end, Now: in.Now})
				outcome := map[string]any{}
				if err != nil {
					outcome = secFailure(err)
				} else {
					outcome["attempts"], outcome["rows"] = attemptsOf(out), r.rows(out.Rows.([]collect.TextFiling))
				}
				outcome["requested"] = r.requested - before
				calls = append(calls, outcome)
			}
			saved := []string{}
			err := filepath.WalkDir(r.root, func(path string, entry fs.DirEntry, err error) error {
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				if err == nil && entry.IsDir() && entry.Name() == ".budgets" {
					return fs.SkipDir
				}
				if err == nil && !entry.IsDir() {
					saved = append(saved, r.short(path))
				}
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			slices.Sort(saved)
			var budget any
			if content, err := os.ReadFile(filepath.Join(r.root, ".budgets", in.Ticker+"-"+in.Session+".json")); err == nil {
				budget = string(content)
			}
			c.Check(t, map[string]any{"calls": calls, "saved": saved, "budget": budget})
		})
	}
}

// The texts, their filing rows and the analysed observation against a disposable schema.
func TestSECTextStores(t *testing.T) {
	conn := disposable(t)
	deps := collect.NewDeps(conn)
	deps.Sleep = func(time.Duration) {}
	var in textInput
	golden.Named(t, golden.Load(t, "adapters/sec_text"), "sec_text.selects_downloads_and_reuses").Decode(t, &in)
	r := newTextRun(t, in)
	sources := r.sources(t, in)
	sources.Texts.Known = collect.ReadFiledTexts(deps.Transaction)
	stored := func() string {
		tally := run(t, find(t, sources, "sec_text"), []string{"SNDK"}, func(o *collect.RunOptions) {
			o.Deps, o.Now, o.Session = deps, in.Now, date(in.Session)
		})
		record := tally.RecordFor("SNDK")
		encoded, err := json.Marshal([]any{record.OK, record.Rows, record.Latest, record.Reason})
		if err != nil {
			t.Fatal(err)
		}
		return string(encoded)
	}
	for _, want := range []string{`[true,2,"2026-11-19T21:05:09+00:00",null]`, `[true,0,"2026-11-19T21:05:09+00:00",null]`} {
		if got := stored(); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
	var row struct {
		Filings, Observations int
		Documents             int
		Accepted              bool
	}
	err := conn.Raw("SELECT (SELECT count(*) FROM filings) AS filings, count(*) AS observations, " +
		"sum(jsonb_array_length(payload->'analysis'->'sources')) AS documents, bool_and(disclosed_at IS NOT NULL) AS accepted " +
		"FROM us_research_observations WHERE dataset = 'filings'").Scan(&row).Error
	if err != nil || row.Filings != 2 || row.Observations != 2 || row.Documents != 3 || !row.Accepted {
		t.Errorf("stored: %+v %v", row, err)
	}
}

type fredInput struct {
	Series  string     `json:"series"`
	Session string     `json:"session"`
	APIKey  bool       `json:"api_key"`
	Answers []answered `json:"answers"`
}

func TestFREDMatchesPython(t *testing.T) {
	for _, c := range golden.Load(t, "adapters/fred") {
		t.Run(c.Name, func(t *testing.T) {
			var in fredInput
			c.Decode(t, &in)
			requests := []map[string]any{}
			key := ""
			if in.APIKey {
				key = "fixture-key"
			}
			client := &fred.Client{APIKey: key, Sleep: func(time.Duration) {}, HTTP: &http.Client{
				Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
					params := map[string]string{}
					for name, values := range r.URL.Query() {
						params[name] = values[0]
					}
					url := *r.URL
					url.RawQuery = ""
					found := in.Answers[len(requests)]
					requests = append(requests, map[string]any{"url": url.String(), "params": params})
					return &http.Response{StatusCode: found.Status, Header: http.Header{},
						Body: io.NopCloser(strings.NewReader(found.Body))}, nil
				})}}
			end := date(in.Session)
			out, err := find(t, collect.Datasources{FRED: client}, "fred").Sources[0].Fetch(context.Background(),
				collect.Request{Target: in.Series, Session: end, Start: end, End: end, Now: now})
			outcome := map[string]any{}
			if err != nil {
				outcome = secFailure(err)
			} else {
				rows := []map[string]any{}
				for _, row := range out.Rows.([]model.Macro) {
					rows = append(rows, map[string]any{"date": row.Date.Format(time.DateOnly), "value": decimalText(row.Value)})
				}
				outcome["attempts"], outcome["rows"] = attemptsOf(out), rows
			}
			outcome["requests"] = requests
			c.Check(t, outcome)
		})
	}
}

func TestFREDStores(t *testing.T) {
	conn := disposable(t)
	deps := collect.NewDeps(conn)
	deps.FREDAPIKey = "fixture-key"
	body := `{"observations": [{"date": "2026-12-03", "value": "0.52"}, {"date": "2026-12-04", "value": "0.60"}]}`
	client := &fred.Client{APIKey: "fixture-key", HTTP: &http.Client{
		Transport: roundTrip(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}}
	a := find(t, collect.Datasources{FRED: client}, "fred")
	for _, want := range []int{2, 0} {
		tally := run(t, a, []string{"T10Y2Y"}, func(o *collect.RunOptions) { o.Deps = deps })
		record := tally.RecordFor("T10Y2Y")
		if !record.OK || record.Rows == nil || *record.Rows != want || record.Latest == nil || *record.Latest != "2026-12-04" {
			t.Errorf("record: %+v, want %d rows", record, want)
		}
	}
}

func decimalText(d decimal.Decimal) string { return indicators.Text(d) }
