// Package sec reads EDGAR the way data/sources/edgar.py does: one throttled, retried, evidence-keeping GET, the
// ticker directory once per source, the filing listings, the SIC code and the company facts.
package sec

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

const (
	companyTickersURL = "https://www.sec.gov/files/company_tickers.json"
	// CompanyTickersTarget is the fetch target of the ticker directory: without it no ticker can be resolved.
	CompanyTickersTarget = "sec:company_tickers"
	// SEC asks for at most ~5 requests a second.
	defaultThrottle = 210 * time.Millisecond
)

var (
	accessionPattern  = regexp.MustCompile(`^\d{10}-\d{2}-\d{6}$`)
	documentPattern   = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	acceptancePattern = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})(?:\.\d+)?Z$`)
	archivePattern    = regexp.MustCompile(`^CIK\d+-submissions-\d+\.json$`)
	submissionsLabel  = regexp.MustCompile(`/submissions/(CIK\d+)`)
	archiveLabel      = regexp.MustCompile(`/Archives/edgar/data/\d+/(\d{18})/`)
	sicPattern        = regexp.MustCompile(`^[0-9]{1,4}$`)
)

// InvalidError is an answer or a request that is not acceptable (Python's ValueError); it counts as a parse failure.
type InvalidError struct{ Message string }

func (e *InvalidError) Error() string { return e.Message }

// Invalid is an *InvalidError.
func Invalid(format string, args ...any) error {
	return &InvalidError{Message: fmt.Sprintf(format, args...)}
}

// Outcome is one GET's attempts; Err is set when it failed.
type Outcome struct {
	Attempts  []httpx.Attempt
	ElapsedMS int
	Err       error
}

// Trace collects the requests made for one target, so that its record keeps the real attempts.
type Trace struct{ Outcomes []Outcome }

// Options configure an Edgar. UserAgent must carry a contact address; Throttle 0 means SEC's pace.
type Options struct {
	EvidenceDir string
	UserAgent   string
	Sleep       func(time.Duration)
	Throttle    time.Duration
	Transport   http.RoundTripper // nil: the environment's proxy
}

// Edgar is one source: its throttle and ticker directory are shared by everything one collection run asks, except the
// views NoRetry gives out, which keep a directory of their own.
type Edgar struct {
	*shared
	*directory
	policy httpx.Policy
}

type shared struct {
	options Options
	client  *http.Client

	throttle sync.Mutex
	last     time.Time
}

// directory is company_tickers.json once it has been asked for: the mapping, or why it could not be had.
type directory struct {
	mu       sync.Mutex
	ciks     map[string]int
	names    map[string]string
	cikError error
}

// New builds a source.
func New(options Options) *Edgar {
	if options.Throttle == 0 {
		options.Throttle = defaultThrottle
	}
	client := httpx.NewClient(httpx.Default())
	if options.Transport != nil {
		client.Transport = options.Transport
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Edgar{shared: &shared{options: options, client: client}, directory: &directory{}, policy: httpx.Default()}
}

// NoRetry is the copy of the source Python takes for one filing-text target: it asks only once, so that a failure waits
// for the next session. The copy starts with the ticker directory (or its failure) this source already has and keeps
// what it learns to itself: unless a listing ran before, every target asks for the directory again.
func (e *Edgar) NoRetry() *Edgar {
	e.mu.Lock()
	defer e.mu.Unlock()
	return &Edgar{shared: e.shared, directory: &directory{ciks: e.ciks, names: e.names, cikError: e.cikError}, policy: httpx.Once()}
}

// targetLabel names a URL's fetch target.
func targetLabel(address string) string {
	if strings.Contains(address, "company_tickers") {
		return CompanyTickersTarget
	}
	if found := submissionsLabel.FindStringSubmatch(address); found != nil {
		return "sec:submissions:" + found[1][3:]
	}
	if found := archiveLabel.FindStringSubmatch(address); found != nil {
		raw := found[1]
		return "sec:archive:" + raw[:10] + "-" + raw[10:12] + "-" + raw[12:]
	}
	return "sec:other"
}

// transportError classifies without repeating proxy credentials or a complete request error.
func transportError(err error, address string) error {
	detail := strings.ToLower(err.Error())
	kind, _ := httpx.Classify(err)
	class, reason := "ConnectionError", "network_error"
	var timeout net.Error
	var certificate x509.UnknownAuthorityError
	var hostname x509.HostnameError
	switch {
	case errors.As(err, &certificate) || errors.As(err, &hostname) || strings.Contains(detail, "x509:"):
		class, reason = "SSLError", "certificate_validation_failed"
	case errors.Is(err, io.ErrUnexpectedEOF) || strings.HasSuffix(detail, ": eof"):
		class, reason = "SSLError", "tls_peer_closed"
	case strings.Contains(detail, "connection reset"):
		reason = "connection_reset"
	case strings.Contains(detail, "proxyconnect"):
		class, reason = "ProxyError", "proxy_unavailable"
	case errors.As(err, &timeout) && timeout.Timeout():
		class, reason = "ReadTimeout", "request_timeout"
	}
	if kind != httpx.Timeout {
		kind = httpx.Network
	}
	return httpx.NewError(fmt.Sprintf("SEC 请求失败 (%s; %s): %s", class, reason, address), kind)
}

// Get is one GET under fetch-1; a success is kept as evidence.
func (e *Edgar) Get(ctx context.Context, trace *Trace, address string) ([]byte, error) {
	return e.get(ctx, trace, address, true)
}

func (e *Edgar) get(ctx context.Context, trace *Trace, address string, keepEvidence bool) ([]byte, error) {
	agent := e.options.UserAgent
	if !strings.Contains(agent, "@") {
		return nil, Invalid("SEC_USER_AGENT 缺失或没有联系邮箱")
	}
	parsed, err := url.Parse(address)
	if err != nil || parsed.Scheme != "https" || parsed.Host != "www.sec.gov" && parsed.Host != "data.sec.gov" {
		return nil, Invalid("拒绝非 SEC 来源 URL")
	}
	fetched, err := httpx.Fetch(ctx, targetLabel(address), func() ([]byte, error) {
		e.wait() // before every attempt, retries included
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
		if err != nil {
			return nil, err
		}
		request.Header.Set("User-Agent", agent)
		response, err := e.client.Do(request)
		if err != nil {
			return nil, transportError(err, address)
		}
		defer response.Body.Close() //nolint:errcheck // read below
		content, err := io.ReadAll(response.Body)
		if err != nil {
			return nil, transportError(err, address)
		}
		if response.StatusCode != http.StatusOK {
			retry := response.Header.Get("Retry-After")
			shown := retry
			if shown == "" {
				shown = "无"
			}
			return nil, httpx.StatusError(response.StatusCode,
				fmt.Sprintf("SEC HTTP %d; Retry-After=%s: %s", response.StatusCode, shown, address), retry)
		}
		if len(content) == 0 {
			return nil, fmt.Errorf("SEC 返回空正文: %s", address)
		}
		return content, nil
	}, e.policy, e.options.Sleep)
	if err != nil {
		var failure *httpx.Error
		if errors.As(err, &failure) {
			trace.Outcomes = append(trace.Outcomes,
				Outcome{Attempts: failure.Attempts, ElapsedMS: failure.ElapsedMS(), Err: failure})
		}
		return nil, err
	}
	trace.Outcomes = append(trace.Outcomes, Outcome{Attempts: fetched.Attempts, ElapsedMS: fetched.ElapsedMS})
	if keepEvidence {
		digest := sha256.Sum256(fetched.Value)
		if _, err := e.keep(hex.EncodeToString(digest[:])+".response", fetched.Value); err != nil {
			return nil, err
		}
	}
	return fetched.Value, nil
}

func (e *Edgar) wait() {
	e.throttle.Lock() // reserve the next slot first, so concurrent callers queue up
	wait := max(0, e.options.Throttle-time.Since(e.last))
	e.last = time.Now().Add(wait)
	e.throttle.Unlock()
	time.Sleep(wait)
}

// archive is data.research_rows.archive_snapshot: the snapshot of content is named after its hash, and one already
// there has to still hold it.
func (e *Edgar) archive(hash string, content []byte) (string, error) {
	path := filepath.Join(e.options.EvidenceDir, hash+".raw")
	kept, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return path, WriteFile(path, content)
	case err != nil:
		return "", err
	}
	if digest := sha256.Sum256(kept); hex.EncodeToString(digest[:]) != hash {
		return "", errors.New("已存来源快照摘要不匹配")
	}
	return path, nil
}

// keep writes content under name in the evidence directory unless it is already there, and returns the path.
func (e *Edgar) keep(name string, content []byte) (string, error) {
	path := filepath.Join(e.options.EvidenceDir, name)
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	return path, WriteFile(path, content)
}

// WriteFile replaces path atomically, readable by its owner only.
func WriteFile(path string, content []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp") // created 0600
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name()) //nolint:errcheck // gone after the rename
	_, err = temp.Write(content)
	if err == nil {
		err = temp.Sync()
	}
	if closed := temp.Close(); err == nil {
		err = closed
	}
	if err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}

// decodeObject reads a JSON object, numbers kept as written.
func decodeObject(content []byte) (value any, err error) {
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, errors.New("extra data")
	}
	return value, nil
}

// JSON gets an object.
func (e *Edgar) JSON(ctx context.Context, trace *Trace, address string) (map[string]any, error) {
	return e.json(ctx, trace, address, true)
}

func (e *Edgar) json(ctx context.Context, trace *Trace, address string, keepEvidence bool) (map[string]any, error) {
	content, err := e.get(ctx, trace, address, keepEvidence)
	var refused *InvalidError
	if errors.As(err, &refused) {
		return nil, Invalid("SEC JSON 无效: %s", address)
	}
	if err != nil {
		return nil, err
	}
	value, err := decodeObject(content)
	if err != nil {
		return nil, Invalid("SEC JSON 无效: %s", address)
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, Invalid("SEC JSON 结构无效: %s", address)
	}
	return object, nil
}

func integer(value any) (int, bool) {
	switch v := value.(type) {
	case json.Number:
		n, err := strconv.Atoi(v.String())
		return n, err == nil
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(v))
		return n, err == nil
	}
	return 0, false
}

// companyTickers is fetched once per source; a failure is remembered and given to every later ticker, which would
// otherwise burn its own retries on the same dead request.
func (e *Edgar) companyTickers(ctx context.Context, trace *Trace) (map[string]int, error) {
	ciks, _, err := e.loadCompanyTickers(ctx, trace, true)
	return ciks, err
}

func (e *Edgar) loadCompanyTickers(ctx context.Context, trace *Trace, keepEvidence bool) (map[string]int, map[string]string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ciks != nil || e.cikError != nil {
		return e.ciks, e.names, e.cikError
	}
	mapping, err := e.json(ctx, trace, companyTickersURL, keepEvidence)
	ciks := make(map[string]int, len(mapping))
	names := make(map[string]string, len(mapping))
	if err == nil {
		for _, entry := range mapping {
			fields, _ := entry.(map[string]any)
			ticker, named := fields["ticker"]
			cik, numbered := integer(fields["cik_str"])
			if !named || !numbered {
				err = Invalid("SEC company_tickers 结构无效")
				break
			}
			symbol := strings.ToUpper(fmt.Sprint(ticker))
			ciks[symbol] = cik
			names[symbol], _ = fields["title"].(string)
		}
	}
	if err != nil {
		var failure *httpx.Error
		if !errors.As(err, &failure) {
			failure = &httpx.Error{Message: err.Error(), Kind: httpx.Parse, Target: CompanyTickersTarget}
			if keepEvidence {
				failure.Attempts = []httpx.Attempt{{N: 1, Kind: httpx.Parse, Status: 200}}
			}
		}
		if keepEvidence {
			e.cikError = failure
		}
		return nil, nil, failure
	}
	e.ciks, e.names = ciks, names
	return ciks, names, nil
}

// Filing is one listed 10-Q, 10-K or 8-K. FilingDate is SEC's text; a nil Items means SEC gave none.
type Filing struct {
	Ticker          string
	Form            string
	FilingDate      string
	AccessionNumber string
	PrimaryDocument string
	EdgarURL        string
	IndexURL        string
	AcceptedAt      *time.Time // UTC
	Items           []string
}

// acceptance reads acceptanceDateTime, which is UTC: an after-hours 8-K filed on the 21st is stamped on the 22nd.
func acceptance(value any) *time.Time {
	text, _ := value.(string)
	found := acceptancePattern.FindStringSubmatch(text)
	if found == nil {
		return nil
	}
	when, err := time.Parse("2006-01-02T15:04:05", found[1])
	if err != nil {
		return nil
	}
	return &when
}

func items(value any) []string {
	text, ok := value.(string)
	if !ok {
		return nil
	}
	out := []string{}
	for _, item := range strings.Split(text, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

// listingRows turns the parallel arrays of a submissions file into rows.
func listingRows(value any) ([]map[string]any, error) {
	payload, _ := value.(map[string]any)
	required := []string{"form", "filingDate", "accessionNumber", "primaryDocument"}
	columns := map[string][]any{}
	for _, key := range required {
		column, ok := payload[key].([]any)
		if !ok {
			return nil, Invalid("SEC submissions 缺少必需数组")
		}
		columns[key] = column
	}
	count := len(columns["form"])
	for _, key := range required {
		if len(columns[key]) != count {
			return nil, Invalid("SEC submissions 数组长度不一致")
		}
	}
	for _, key := range []string{"acceptanceDateTime", "items"} {
		if column, ok := payload[key].([]any); ok && len(column) == count {
			columns[key] = column
		}
	}
	rows := make([]map[string]any, count)
	for i := range rows {
		rows[i] = map[string]any{}
		for key, column := range columns {
			rows[i][key] = column[i]
		}
	}
	return rows, nil
}

// Discover lists one ticker's filings in [start, end] (ISO dates), oldest first. TSLA's annual report is left out
// unless includeAnnual (the filing texts want it).
func (e *Edgar) Discover(ctx context.Context, trace *Trace, ticker, start, end string, includeAnnual bool) ([]Filing, error) {
	ciks, err := e.companyTickers(ctx, trace)
	if err != nil {
		return nil, err
	}
	cik, known := ciks[ticker]
	if !known {
		return nil, Invalid("SEC 未找到 %s 的 CIK", ticker)
	}
	data, err := e.JSON(ctx, trace, fmt.Sprintf("https://data.sec.gov/submissions/CIK%010d.json", cik))
	if err != nil {
		return nil, err
	}
	filings, ok := data["filings"].(map[string]any)
	var files []any
	if ok {
		files, ok = filings["files"].([]any)
	}
	if !ok {
		return nil, Invalid("%s submissions 缺少 filings/files", ticker)
	}
	rows, err := listingRows(filings["recent"])
	if err != nil {
		return nil, err
	}
	for _, entry := range files {
		archive, _ := entry.(map[string]any)
		from, okFrom := archive["filingFrom"].(string)
		to, okTo := archive["filingTo"].(string)
		name, okName := archive["name"].(string)
		if !okFrom || !okTo || !okName {
			return nil, Invalid("%s 历史 submissions 索引无效", ticker)
		}
		if from > end || to < start {
			continue
		}
		if !archivePattern.MatchString(name) {
			return nil, Invalid("SEC 历史文件名无效")
		}
		older, err := e.JSON(ctx, trace, "https://data.sec.gov/submissions/"+name)
		if err != nil {
			return nil, err
		}
		more, err := listingRows(older)
		if err != nil {
			return nil, err
		}
		rows = append(rows, more...)
	}
	results := []Filing{}
	seen := map[string]bool{}
	for _, row := range rows {
		form, _ := row["form"].(string)
		accession, _ := row["accessionNumber"].(string)
		filed, ok := row["filingDate"].(string)
		if form != "10-Q" && form != "10-K" && form != "8-K" {
			continue
		}
		if !ok {
			return nil, Invalid("SEC submissions 的 filingDate 无效")
		}
		if filed < start || filed > end || ticker == "TSLA" && form == "10-K" && !includeAnnual || seen[accession] {
			continue
		}
		seen[accession] = true
		document, _ := row["primaryDocument"].(string)
		if !accessionPattern.MatchString(accession) || !documentPattern.MatchString(document) {
			return nil, Invalid("SEC accession/主文文件名无效")
		}
		base := fmt.Sprintf("https://www.sec.gov/Archives/edgar/data/%d/%s/", cik, strings.ReplaceAll(accession, "-", ""))
		results = append(results, Filing{Ticker: ticker, Form: form, FilingDate: filed, AccessionNumber: accession,
			PrimaryDocument: document, EdgarURL: base + document, IndexURL: base + accession + "-index.html",
			AcceptedAt: acceptance(row["acceptanceDateTime"]), Items: items(row["items"])})
	}
	slices.SortStableFunc(results, func(a, b Filing) int {
		if c := strings.Compare(a.FilingDate, b.FilingDate); c != 0 {
			return c
		}
		return strings.Compare(a.AccessionNumber, b.AccessionNumber)
	})
	return results, nil
}

// SIC is a company's industry code; both are nil when SEC gives none.
type SIC struct{ Code, Description *string }

// SIC reads the code and description from the submissions file.
func (e *Edgar) SIC(ctx context.Context, trace *Trace, ticker string) (SIC, error) {
	ticker = strings.ToUpper(ticker)
	ciks, err := e.companyTickers(ctx, trace)
	if err != nil {
		return SIC{}, err
	}
	cik, known := ciks[ticker]
	if !known {
		return SIC{}, &httpx.Error{Message: "SEC 未找到 " + ticker + " 的 CIK", Kind: httpx.Empty,
			Target: CompanyTickersTarget}
	}
	address := fmt.Sprintf("https://data.sec.gov/submissions/CIK%010d.json", cik)
	broken := &httpx.Error{Message: "SEC SIC 响应无效", Kind: httpx.Parse, Target: targetLabel(address)}
	payload, err := e.JSON(ctx, trace, address)
	if err != nil {
		var refused *InvalidError
		if errors.As(err, &refused) {
			return SIC{}, broken
		}
		return SIC{}, err
	}
	var out SIC
	if value := payload["sic"]; value != nil {
		var text string
		switch v := value.(type) {
		case string:
			text = strings.TrimSpace(v)
		case json.Number:
			if strings.ContainsAny(v.String(), ".eE") {
				return SIC{}, broken
			}
			text = v.String()
		default:
			return SIC{}, broken
		}
		if text != "" && !sicPattern.MatchString(text) {
			return SIC{}, broken
		}
		if text != "" {
			text = strings.Repeat("0", 4-len(text)) + text
			if text != "0000" {
				out.Code = &text
			}
		}
	}
	if value := payload["sicDescription"]; value != nil {
		text, ok := value.(string)
		if !ok {
			return SIC{}, broken
		}
		if text = strings.TrimSpace(text); text != "" {
			out.Description = &text
		}
	}
	return out, nil
}
