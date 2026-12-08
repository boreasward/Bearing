package sec_test

// The transport rules of EdgarSource.get; what is parsed out of the answers is compared with Python in the adapter
// tests of marketdata/collect.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/sec"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func reply(status int, body string, header http.Header) *http.Response {
	if header == nil {
		header = http.Header{}
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: header}
}

func edgar(t *testing.T, agent string, transport roundTrip) (*sec.Edgar, string) {
	t.Helper()
	dir := t.TempDir()
	return sec.New(sec.Options{EvidenceDir: dir, UserAgent: agent, Sleep: func(time.Duration) {}, Transport: transport}), dir
}

const ticker = "https://www.sec.gov/files/company_tickers.json"

func TestGetSendsTheAgentAndKeepsTheBytes(t *testing.T) {
	var calls []time.Time
	source, dir := edgar(t, "fixture-agent @", func(r *http.Request) (*http.Response, error) {
		calls = append(calls, time.Now())
		if r.Header.Get("User-Agent") != "fixture-agent @" {
			t.Errorf("agent: %q", r.Header.Get("User-Agent"))
		}
		return reply(200, "payload", nil), nil
	})
	var trace sec.Trace
	for range 3 {
		if _, err := source.Get(context.Background(), &trace, ticker); err != nil {
			t.Fatal(err)
		}
	}
	// at most ~5 requests a second
	if gap := calls[2].Sub(calls[0]); gap < 400*time.Millisecond {
		t.Errorf("three requests within %s", gap)
	}
	if len(trace.Outcomes) != 3 || len(trace.Outcomes[0].Attempts) != 1 {
		t.Errorf("trace: %+v", trace.Outcomes)
	}
	sum := sha256.Sum256([]byte("payload"))
	path := filepath.Join(dir, hex.EncodeToString(sum[:])+".response")
	content, err := os.ReadFile(path)
	if err != nil || string(content) != "payload" {
		t.Errorf("evidence: %q %v", content, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode: %v %v", info.Mode(), err)
	}
}

func TestGetRefusesBeforeSending(t *testing.T) {
	never := func(*http.Request) (*http.Response, error) {
		t.Error("nothing may be sent")
		return nil, errors.New("sent")
	}
	for _, c := range []struct{ agent, url, want string }{
		{"no contact", ticker, "SEC_USER_AGENT 缺失或没有联系邮箱"},
		{"", ticker, "SEC_USER_AGENT 缺失或没有联系邮箱"},
		{"fixture-agent @", "http://www.sec.gov/x", "拒绝非 SEC 来源 URL"},
		{"fixture-agent @", "https://example.com/x", "拒绝非 SEC 来源 URL"},
	} {
		source, _ := edgar(t, c.agent, never)
		var trace sec.Trace
		_, err := source.Get(context.Background(), &trace, c.url)
		var invalid *sec.InvalidError
		if !errors.As(err, &invalid) || err.Error() != c.want || len(trace.Outcomes) != 0 {
			t.Errorf("%q %s: %v", c.agent, c.url, err)
		}
	}
}

func TestNetworkFailuresAreRetriedAndNameTheURL(t *testing.T) {
	calls := 0
	source, _ := edgar(t, "fixture-agent @", func(*http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("read: connection reset by peer")
	})
	var trace sec.Trace
	_, err := source.Get(context.Background(), &trace, ticker)
	var failure *httpx.Error
	want := "SEC 请求失败 (ConnectionError; connection_reset): " + ticker + " (3 attempts)"
	if !errors.As(err, &failure) || failure.Kind != httpx.Network || err.Error() != want || calls != 3 ||
		failure.Target != "sec:company_tickers" {
		t.Errorf("err = %v, %d calls", err, calls)
	}
}

func TestRedirectsAreNotFollowed(t *testing.T) {
	calls := 0
	source, _ := edgar(t, "fixture-agent @", func(*http.Request) (*http.Response, error) {
		calls++
		return reply(301, "", http.Header{"Location": {"https://example.com/"}}), nil
	})
	var trace sec.Trace
	_, err := source.Get(context.Background(), &trace, ticker)
	if calls != 1 || err == nil || !strings.HasPrefix(err.Error(), "SEC HTTP 301; Retry-After=无: ") {
		t.Errorf("err = %v, %d calls", err, calls)
	}
}

// A snapshot is named after what it holds (data.research_rows.archive_snapshot): one that no longer does is an error,
// not evidence of the new answer.
func TestCompanyfactsSnapshotHashMismatch(t *testing.T) {
	const body = `{"cik":2000,"entityName":"Sandisk","facts":{"us-gaap":{}}}`
	source, dir := edgar(t, "fixture-agent @", func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "www.sec.gov" {
			return reply(200, `{"0":{"cik_str":2000,"ticker":"SNDK","title":"x"}}`, nil), nil
		}
		return reply(200, body, nil), nil
	})
	var trace sec.Trace
	facts, err := source.CompanyFacts(context.Background(), &trace, "SNDK")
	if err != nil {
		t.Fatal(err)
	}
	// the same answer again finds its snapshot
	if _, err := source.CompanyFacts(context.Background(), &trace, "SNDK"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(facts.SnapshotPath, []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = source.CompanyFacts(context.Background(), &trace, "SNDK")
	if err == nil || err.Error() != "已存来源快照摘要不匹配" {
		t.Errorf("err = %v", err)
	}
	if kept, _ := os.ReadFile(filepath.Join(dir, facts.Hash+".raw")); string(kept) != "changed" {
		t.Errorf("the file was overwritten: %q", kept)
	}
}
