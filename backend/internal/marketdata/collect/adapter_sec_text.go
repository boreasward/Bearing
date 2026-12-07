package collect

// The newest 10-K, two 10-Qs and earnings 8-Ks as owned local documents (data/adapters/sec_text.py): at most three
// downloads a ticker and session, existing files reused, and nothing again after a timeout.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/sec"
	"github.com/boreasward/Bearing/backend/internal/marketdata/filinganalysis"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/marketdata/repository"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

const textDailyMax = 3

var (
	textTicker   = regexp.MustCompile(`^[A-Z][A-Z0-9.-]{0,14}$`)
	documentName = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
)

// TextSettings are where the originals live and what is already known about them.
type TextSettings struct {
	Dir             string // filings.output_dir
	MonitorStateDir string // sec_monitor.state_dir; empty when unused
	// Known gives the indexed primary path and the analysed sources of every accession of a ticker.
	Known func(ctx context.Context, ticker string) (indexed map[string]string, prior map[string][]any, err error)
}

// ReadFiledTexts reads Known from the database.
func ReadFiledTexts(transaction func(context.Context, func(*gorm.DB) error) error) func(
	context.Context, string) (map[string]string, map[string][]any, error) {
	return func(ctx context.Context, ticker string) (indexed map[string]string, prior map[string][]any, err error) {
		err = transaction(ctx, func(tx *gorm.DB) error {
			if indexed, err = repository.IndexedFilingPaths(tx, ticker); err != nil {
				return err
			}
			prior, err = repository.FilingAnalysisSources(tx, ticker)
			return err
		})
		return indexed, prior, err
	}
}

// TextFiling is a filing whose documents are all on disk.
type TextFiling struct {
	sec.Filing
	Path                string
	Attachments         []string
	DocumentURLs        map[string]string
	Downloaded          bool
	DownloadedDocuments int
}

// selectFilings keeps, newest first, one 10-K, two 10-Qs and the 8-Ks reporting results (item 2.02).
func selectFilings(filings []sec.Filing) (out []sec.Filing) {
	ordered := slices.Clone(filings)
	slices.SortStableFunc(ordered, func(a, b sec.Filing) int {
		if c := strings.Compare(b.FilingDate, a.FilingDate); c != 0 {
			return c
		}
		return strings.Compare(b.AccessionNumber, a.AccessionNumber)
	})
	counts := map[string]int{}
	seen := map[string]bool{}
	for _, f := range ordered {
		if seen[f.AccessionNumber] {
			continue
		}
		seen[f.AccessionNumber] = true
		switch {
		case f.Form == "10-K" || f.Form == "10-Q":
			limit := 2
			if f.Form == "10-K" {
				limit = 1
			}
			if counts[f.Form] >= limit {
				continue
			}
			counts[f.Form]++
		case f.Form != "8-K" || !slices.Contains(f.Items, "2.02"):
			continue
		}
		out = append(out, f)
	}
	return out
}

// documentURL accepts only an https document of this accession's own Archives directory.
func documentURL(raw, accession string) (string, error) {
	parsed, err := url.Parse(raw)
	directory := regexp.MustCompile(`^/Archives/edgar/data/\d+/` +
		regexp.QuoteMeta(strings.ReplaceAll(accession, "-", "")) + `/[^/]+$`)
	if err != nil || parsed.Scheme != "https" || parsed.Host != "www.sec.gov" && parsed.Host != "sec.gov" ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || !directory.MatchString(parsed.Path) ||
		!documentName.MatchString(path.Base(parsed.Path)) || path.Base(parsed.Path) == "." || path.Base(parsed.Path) == ".." {
		return "", sec.Invalid("SEC document URL is not verified for this accession")
	}
	return raw, nil
}

// resolve is Path.resolve(): absolute, with the symbolic links of the part that exists followed.
func resolve(name string) (string, error) {
	absolute, err := filepath.Abs(name)
	if err != nil {
		return "", err
	}
	rest := ""
	for current := absolute; ; current = filepath.Dir(current) {
		real, err := filepath.EvalSymlinks(current)
		if err == nil {
			return filepath.Join(real, rest), nil
		}
		if !errors.Is(err, fs.ErrNotExist) || current == filepath.Dir(current) {
			return "", err
		}
		rest = filepath.Join(filepath.Base(current), rest)
	}
}

// ownedPath: the file lies under the ticker's directory and carries the accession in its name.
func ownedPath(raw, root, ticker, accession string) (string, error) {
	resolved, err := resolve(raw)
	if err != nil {
		return "", err
	}
	home := filepath.Join(root, ticker) + string(filepath.Separator)
	if !strings.HasPrefix(resolved, home) || !strings.Contains(filepath.Base(resolved), accession) {
		return "", sec.Invalid("本地原文缺失或证券归属无效")
	}
	return resolved, nil
}

type monitorRecord struct {
	Meta struct {
		Ticker          string            `json:"ticker"`
		AccessionNumber string            `json:"accession_number"`
		Form            string            `json:"form"`
		Path            string            `json:"path"`
		Attachments     []string          `json:"attachments"`
		DocumentURLs    map[string]string `json:"document_urls"`
	} `json:"meta"`
}

func monitorMetadata(dir string) (map[string]monitorRecord, error) {
	if dir == "" {
		return nil, nil
	}
	content, err := os.ReadFile(filepath.Join(dir, "state.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var state struct {
		Version int                      `json:"version"`
		Files   map[string]monitorRecord `json:"files"`
	}
	if err := json.Unmarshal(content, &state); err != nil || state.Version != 1 || state.Files == nil {
		return nil, sec.Invalid("invalid monitor metadata")
	}
	return state.Files, nil
}

// documents are a filing's files in the order they were learnt of: the primary one, then every verified original
// seen before, so that a later analysis is never poorer.
type documents struct {
	order []string
	urls  map[string]string
}

func (d *documents) set(local, address string) {
	if _, known := d.urls[local]; !known {
		d.order = append(d.order, local)
	}
	d.urls[local] = address
}

func (d *documents) has(address string) bool {
	for _, known := range d.urls {
		if known == address {
			return true
		}
	}
	return false
}

func filingDocuments(f sec.Filing, root, indexed string, archived monitorRecord, prior []any) (string, *documents, error) {
	accession, document := f.AccessionNumber, f.PrimaryDocument
	primaryURL, err := documentURL(f.EdgarURL, accession)
	if err != nil {
		return "", nil, err
	}
	if path.Base(primaryURL) != document {
		return "", nil, sec.Invalid("SEC primary URL/document mismatch")
	}
	raw := indexed
	if raw == "" {
		raw = filepath.Join(root, f.Ticker, f.Form, accession+"-"+document)
	}
	primary, err := ownedPath(raw, root, f.Ticker, accession)
	if err != nil {
		return "", nil, err
	}
	if filepath.Base(primary) != accession+"-"+document {
		return "", nil, sec.Invalid("SEC indexed document identity mismatch")
	}
	out := &documents{urls: map[string]string{}}
	out.set(primary, primaryURL)
	add := func(raw, address string) error {
		local, err := ownedPath(raw, root, f.Ticker, accession)
		if err != nil {
			return err
		}
		if address, err = documentURL(address, accession); err != nil {
			return err
		}
		out.set(local, address)
		return nil
	}
	if meta := archived.Meta; meta.Path != "" || meta.Ticker != "" {
		stored, err := resolve(meta.Path)
		if err != nil {
			return "", nil, err
		}
		if meta.Ticker != f.Ticker || meta.AccessionNumber != accession || meta.Form != f.Form || stored != primary {
			return "", nil, sec.Invalid("monitor metadata identity mismatch")
		}
		for _, attachment := range meta.Attachments {
			if err := add(attachment, meta.DocumentURLs[attachment]); err != nil {
				return "", nil, err
			}
		}
	}
	for _, item := range prior {
		entry, _ := item.(map[string]any)
		file, _ := entry["path"].(string)
		address, _ := entry["url"].(string)
		local, err := ownedPath(file, root, f.Ticker, accession)
		if err != nil {
			return "", nil, err
		}
		if local != primary {
			if err := add(local, address); err != nil {
				return "", nil, err
			}
		}
	}
	for local, address := range out.urls {
		directory := primaryURL[:strings.LastIndex(primaryURL, "/")]
		parsed, err := url.Parse(address)
		if err != nil || address[:strings.LastIndex(address, "/")] != directory ||
			filepath.Base(local) != accession+"-"+path.Base(parsed.Path) {
			return "", nil, sec.Invalid("SEC attachment identity mismatch")
		}
	}
	return primary, out, nil
}

// budget is one ticker's downloads of one session, shared with Python through the file.
type budget struct {
	file      string
	Attempted []string `json:"attempted"`
	Timeout   bool     `json:"timeout"`
}

// save writes json.dumps' bytes: the keys in this order, ", " and ": " between them.
func (b *budget) save() error {
	names := make([]string, len(b.Attempted))
	for i, name := range b.Attempted {
		quoted, err := json.Marshal(name)
		if err != nil {
			return err
		}
		names[i] = string(quoted)
	}
	return sec.WriteFile(b.file, fmt.Appendf(nil, `{"attempted": [%s], "timeout": %t}`, strings.Join(names, ", "), b.Timeout))
}

func isFile(name string) bool {
	info, err := os.Stat(name)
	return err == nil && info.Mode().IsRegular()
}

// download fetches what is missing of one filing; complete is false when the session's budget ran out before a
// periodic report could be had.
func download(ctx context.Context, source *sec.Edgar, trace *sec.Trace, spent *budget, f sec.Filing, primary string,
	files *documents) (downloaded int, complete bool, err error) {
	for _, local := range files.order {
		if isFile(local) {
			continue
		}
		address := files.urls[local]
		key := f.AccessionNumber + ":" + path.Base(address)
		// a legacy reservation of the accession alone counts as its primary document
		attempted := slices.Contains(spent.Attempted, key) ||
			local == primary && slices.Contains(spent.Attempted, f.AccessionNumber)
		if attempted || len(spent.Attempted) >= textDailyMax {
			if f.Form == "8-K" || local != primary {
				return downloaded, false, &httpx.Error{Kind: httpx.Other,
					Message: "SEC text incomplete: document budget exhausted; retry next session"}
			}
			return downloaded, false, nil
		}
		spent.Attempted = append(spent.Attempted, key)
		if err := spent.save(); err != nil {
			return downloaded, false, err
		}
		content, err := source.Get(ctx, trace, address)
		if err != nil {
			return downloaded, false, err
		}
		if err := sec.WriteFile(local, content); err != nil {
			return downloaded, false, err
		}
		downloaded++
	}
	return downloaded, true, nil
}

func textsOf(ctx context.Context, ds Datasources, source *sec.Edgar, trace *sec.Trace, spent *budget, root string,
	r Request) ([]TextFiling, error) {
	found, err := source.Discover(ctx, trace, r.Target, r.Start.Format(time.DateOnly), r.End.Format(time.DateOnly), true)
	if err != nil {
		return nil, err
	}
	var eligible []sec.Filing
	for _, f := range found {
		if f.AcceptedAt == nil || !f.AcceptedAt.After(r.Now) {
			eligible = append(eligible, f)
		}
	}
	selected := selectFilings(eligible)
	indexed, prior, err := ds.Texts.Known(ctx, r.Target)
	if err != nil {
		return nil, err
	}
	archived, err := monitorMetadata(ds.Texts.MonitorStateDir)
	if err != nil {
		return nil, err
	}
	rows := []TextFiling{}
	for _, f := range selected {
		primary, files, err := filingDocuments(f, root, indexed[f.AccessionNumber],
			archived[r.Target+":"+f.AccessionNumber], prior[f.AccessionNumber])
		if err != nil {
			return nil, err
		}
		if f.Form == "8-K" {
			if _, err := documentURL(f.IndexURL, f.AccessionNumber); err != nil {
				return nil, err
			}
			page, err := source.Get(ctx, trace, f.IndexURL)
			if err != nil {
				return nil, err
			}
			exhibits, err := sec.ExhibitURLs(f.IndexURL, f.EdgarURL, page)
			if err != nil {
				return nil, err
			}
			for _, address := range exhibits {
				if _, err := documentURL(address, f.AccessionNumber); err != nil {
					return nil, err
				}
				if files.has(address) {
					continue
				}
				local, err := ownedPath(filepath.Join(root, r.Target, f.Form, f.AccessionNumber+"-"+path.Base(address)),
					root, r.Target, f.AccessionNumber)
				if err != nil {
					return nil, err
				}
				files.set(local, address)
			}
		}
		downloaded, complete, err := download(ctx, source, trace, spent, f, primary, files)
		if err != nil {
			return nil, err
		}
		if complete {
			rows = append(rows, TextFiling{Filing: f, Path: primary, DocumentURLs: files.urls,
				Attachments: slices.DeleteFunc(slices.Clone(files.order), func(p string) bool { return p == primary }),
				Downloaded:  downloaded > 0, DownloadedDocuments: downloaded})
		}
	}
	return rows, nil
}

func fetchSECText(ds Datasources) func(context.Context, Request) (Output, error) {
	return func(ctx context.Context, r Request) (Output, error) {
		if ds.Texts.Dir == "" {
			return Output{}, errors.New("sec_text_dir must be the configured persistent filings.output_dir")
		}
		if !textTicker.MatchString(r.Target) {
			return Output{}, errors.New("invalid SEC ticker")
		}
		var trace sec.Trace
		rows, err := func() ([]TextFiling, error) {
			root, err := resolve(ds.Texts.Dir)
			if err != nil {
				return nil, err
			}
			dir := filepath.Join(root, ".budgets")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return nil, err
			}
			stem := filepath.Join(dir, r.Target+"-"+r.Session.Format(time.DateOnly))
			lock, err := os.OpenFile(stem+".lock", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
			if err != nil {
				return nil, err
			}
			defer lock.Close() //nolint:errcheck // closing releases the lock
			if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
				return nil, err
			}
			spent := &budget{file: stem + ".json", Attempted: []string{}}
			content, err := os.ReadFile(spent.file)
			if err == nil {
				err = json.Unmarshal(content, spent)
			}
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil, err
			}
			if spent.Timeout {
				return nil, &httpx.Error{Kind: httpx.Timeout, Message: "SEC text target timed out this session; retry next session"}
			}
			found, err := textsOf(ctx, ds, ds.SEC.NoRetry(), &trace, spent, root, r)
			if kind, _ := httpx.Classify(err); err != nil && kind == httpx.Timeout {
				spent.Timeout = true
				if saved := spent.save(); saved != nil {
					return nil, saved
				}
			}
			return found, err
		}()
		return secOutcome(&trace, rows, err)
	}
}

// storeSECText analyses the files and records them with their analysis.
func storeSECText(tx *gorm.DB, target, _ string, rows any, now time.Time) (Receipt, error) {
	filings, ok := rows.([]TextFiling)
	if !ok {
		return Receipt{}, fmt.Errorf("sec_text: unexpected rows %T", rows)
	}
	texts := make([]model.FilingText, len(filings))
	for i, f := range filings {
		analysis, err := filinganalysis.AnalyzeFiles(f.Form, f.Path, f.EdgarURL, f.Attachments, f.DocumentURLs)
		if err != nil {
			return Receipt{}, err
		}
		filed, err := time.Parse(time.DateOnly, f.FilingDate)
		if err != nil {
			return Receipt{}, err
		}
		texts[i] = model.FilingText{Form: f.Form, FilingDate: filed, AccessionNumber: f.AccessionNumber,
			PrimaryDocument: f.PrimaryDocument, Path: f.Path, EdgarURL: f.EdgarURL, AcceptedAt: f.AcceptedAt,
			Items: f.Items, Downloaded: f.Downloaded, DownloadedDocuments: &f.DownloadedDocuments, Analysis: analysis}
	}
	counts, err := repository.StoreFilingTexts(tx, target, texts, now)
	if err != nil {
		return Receipt{}, err
	}
	return observationReceipt(counts), nil
}
