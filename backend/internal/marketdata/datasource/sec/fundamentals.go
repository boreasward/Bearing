package sec

// The company facts answer (data/sources/fundamentals.py). Turning the facts into observation rows is
// marketdata/collect's job: it needs the shared hashing, which a datasource may not import.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

// Facts is one companyfacts answer. Payload keeps numbers as written; SnapshotPath holds the exact bytes.
type Facts struct {
	CIK          int
	Hash         string
	SnapshotPath string
	Payload      map[string]any
}

// object is PolicyUSSources._get: the transport is Get's, the wording of a bad answer is its own.
func (e *Edgar) object(ctx context.Context, trace *Trace, address string) (map[string]any, []byte, error) {
	raw, err := e.Get(ctx, trace, address)
	if err != nil {
		return nil, nil, err
	}
	value, err := decodeObject(raw)
	if err != nil {
		return nil, nil, errors.New("Public source returned invalid JSON")
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, nil, errors.New("Public source returned invalid object")
	}
	return object, raw, nil
}

// resolveCIK asks the ticker directory again for every company, as Python does.
func (e *Edgar) resolveCIK(ctx context.Context, trace *Trace, ticker string) (int, error) {
	directory, _, err := e.object(ctx, trace, companyTickersURL)
	var refused *InvalidError
	if errors.As(err, &refused) {
		return 0, errors.New("SEC ticker identity/cache is invalid")
	}
	if err != nil {
		return 0, err
	}
	if len(directory) == 0 {
		return 0, &httpx.Error{Message: "SEC company_tickers 返回空内容", Kind: httpx.Empty, Target: CompanyTickersTarget}
	}
	for _, entry := range directory {
		fields, ok := entry.(map[string]any)
		if !ok {
			return 0, errors.New("SEC ticker identity/cache is invalid")
		}
		if name, _ := fields["ticker"].(string); strings.ToUpper(name) != ticker {
			continue
		}
		cik, ok := integer(fields["cik_str"])
		if !ok {
			return 0, errors.New("SEC ticker identity/cache is invalid")
		}
		return cik, nil
	}
	return 0, errors.New("SEC ticker identity not found")
}

// CompanyFacts fetches the standard us-gaap facts of an upper-case ticker.
func (e *Edgar) CompanyFacts(ctx context.Context, trace *Trace, ticker string) (Facts, error) {
	if !strings.Contains(e.options.UserAgent, "@") {
		return Facts{}, errors.New("SEC contact User-Agent is not configured")
	}
	cik, err := e.resolveCIK(ctx, trace, ticker)
	if err != nil {
		return Facts{}, err
	}
	payload, raw, err := e.object(ctx, trace,
		fmt.Sprintf("https://data.sec.gov/api/xbrl/companyfacts/CIK%010d.json", cik))
	if err != nil {
		return Facts{}, err
	}
	answered, ok := integer(payload["cik"])
	name, _ := payload["entityName"].(string)
	if !ok || answered != cik || strings.TrimSpace(name) == "" {
		return Facts{}, errors.New("SEC company identity mismatch")
	}
	facts, _ := payload["facts"].(map[string]any)
	if _, ok := facts["us-gaap"].(map[string]any); !ok {
		return Facts{}, errors.New("SEC company facts structure unavailable")
	}
	digest := sha256.Sum256(raw)
	out := Facts{CIK: cik, Hash: hex.EncodeToString(digest[:]), Payload: payload}
	out.SnapshotPath, err = e.keep(out.Hash+".raw", raw)
	return out, err
}
