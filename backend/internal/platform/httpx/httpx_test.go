// Offline against fake servers on 127.0.0.1. The expected numbers and messages are those of tests/test_fetch_policy.py.
package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var fast = Policy{Connect: 500 * time.Millisecond, Total: time.Second, Backoff: []time.Duration{time.Millisecond, 2 * time.Millisecond}}

// sleeps records the backoff waits instead of waiting.
type sleeps []time.Duration

func (s *sleeps) sleep(d time.Duration) { *s = append(*s, d) }

func seconds(values ...float64) sleeps {
	var out sleeps
	for _, v := range values {
		out = append(out, time.Duration(v*float64(time.Second)))
	}
	return out
}

// server answers every request with handle and counts the arrivals.
func server(t *testing.T, handle http.HandlerFunc) (string, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		handle(w, r)
	}))
	t.Cleanup(s.Close)
	return s.URL, &hits
}

func status(code int, body string, headers ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		for i := 0; i+1 < len(headers); i += 2 {
			w.Header().Set(headers[i], headers[i+1])
		}
		w.WriteHeader(code)
		fmt.Fprint(w, body)
	}
}

// get runs one GET of address under policy and returns the waits and the error.
func get(address string, policy, numbers Policy) (Fetched[[]byte], sleeps, *Error) {
	var waited sleeps
	client := NewClient(policy)
	fetched, err := Fetch(context.Background(), "t", func() ([]byte, error) {
		return Read(context.Background(), client, address, nil)
	}, numbers, waited.sleep)
	var failure *Error
	if err != nil && !errors.As(err, &failure) {
		panic(err)
	}
	return fetched, waited, failure
}

func TestDefaultsAreFetch1(t *testing.T) {
	p := Default()
	if PolicyVersion != "fetch-1" || p.Connect != 10*time.Second || p.Total != 30*time.Second ||
		!slices.Equal(p.Backoff, []time.Duration{2 * time.Second, 8 * time.Second}) {
		t.Errorf("default policy = %+v (%s)", p, PolicyVersion)
	}
	if RetryAfterCap != 10*time.Second || len(Once().Backoff) != 0 || Once().Total != p.Total {
		t.Errorf("cap %v, once %+v", RetryAfterCap, Once())
	}
}

func TestClassify(t *testing.T) {
	var syntax error = json.Unmarshal([]byte("{"), &struct{}{})
	cases := []struct {
		err    error
		kind   Kind
		status int
	}{
		{context.DeadlineExceeded, Timeout, 0},
		{&url.Error{Op: "Get", URL: "x", Err: context.DeadlineExceeded}, Timeout, 0},
		{&net.OpError{Op: "dial", Err: errors.New("connection refused")}, Network, 0},
		{&url.Error{Op: "Get", URL: "x", Err: errors.New("EOF")}, Network, 0},
		{StatusError(503, "x", ""), HTTP5xx, 503},
		{StatusError(429, "x", ""), HTTP429, 429},
		{StatusError(404, "x", ""), HTTP4xx, 404},
		{syntax, Parse, 0},
		{fmt.Errorf("wrapped: %w", NewError("no bars", Empty)), Empty, 0},
		{errors.New("x"), Other, 0},
	}
	for _, c := range cases {
		if kind, code := Classify(c.err); kind != c.kind || code != c.status {
			t.Errorf("Classify(%v) = %s %d, want %s %d", c.err, kind, code, c.kind, c.status)
		}
	}
}

func TestSuccessIsOneAttempt(t *testing.T) {
	var waited sleeps
	out, err := Fetch(context.Background(), "NVDA", func() (int, error) { return 42, nil }, Default(), waited.sleep)
	if err != nil || out.Value != 42 || len(waited) != 0 || len(out.Attempts) != 1 {
		t.Fatalf("out %+v, err %v, sleeps %v", out, err, waited)
	}
	if a := out.Attempts[0]; a.N != 1 || a.Kind != "" || a.Status != 200 {
		t.Errorf("attempt = %+v", a)
	}
}

func TestRetryableStatusIsRetriedTwice(t *testing.T) {
	address, hits := server(t, status(503, "{}"))
	_, waited, err := get(address, fast, Default())
	if hits.Load() != 3 || !slices.Equal(waited, seconds(2, 8)) {
		t.Errorf("%d hits, waits %v", hits.Load(), waited)
	}
	if err.Kind != HTTP5xx || err.Status != 503 || err.Target != "t" || len(err.Attempts) != 3 ||
		err.Error() != "http 503: {} (3 attempts)" {
		t.Errorf("error = %+v %q", err, err)
	}
}

func TestRetryThenSuccessRecordsEveryAttempt(t *testing.T) {
	var seen atomic.Int32
	address, _ := server(t, func(w http.ResponseWriter, _ *http.Request) {
		if seen.Add(1) < 3 {
			w.WriteHeader(500)
			return
		}
		fmt.Fprint(w, `{"ok": 1}`)
	})
	out, waited, err := get(address, fast, Default())
	if err != nil || string(out.Value) != `{"ok": 1}` || !slices.Equal(waited, seconds(2, 8)) {
		t.Fatalf("%s %v %v", out.Value, waited, err)
	}
	var kinds []Kind
	for _, a := range out.Attempts {
		kinds = append(kinds, a.Kind)
	}
	if !slices.Equal(kinds, []Kind{HTTP5xx, HTTP5xx, ""}) {
		t.Errorf("kinds = %v", kinds)
	}
}

func TestRateLimitWaitsForRetryAfterWithinTheCap(t *testing.T) {
	big, hits := server(t, status(429, "{}", "Retry-After", "60"))
	_, waited, err := get(big, fast, Default())
	if err.Kind != HTTP429 || err.Status != 429 || hits.Load() != 3 || !slices.Equal(waited, seconds(2, 8)) {
		t.Errorf("%v, %d hits, waits %v", err.Kind, hits.Load(), waited)
	}
	small, _ := server(t, status(429, "{}", "Retry-After", "1"))
	if _, waited, err := get(small, fast, Default()); err.Kind != HTTP429 || !slices.Equal(waited, seconds(1, 1)) {
		t.Errorf("%v, waits %v", err.Kind, waited)
	}
}

func TestUnretryableStatusesFailAtOnce(t *testing.T) {
	for _, code := range []int{404, 401, 501} {
		address, hits := server(t, status(code, "{}"))
		_, waited, err := get(address, fast, Default())
		if hits.Load() != 1 || len(waited) != 0 || len(err.Attempts) != 1 || err.Status != code {
			t.Errorf("%d: %d hits, waits %v, %+v", code, hits.Load(), waited, err)
		}
	}
}

func closedAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	return "http://" + address + "/x"
}

func TestNetworkErrorIsRetriedAndKeepsTheURLOut(t *testing.T) {
	_, waited, err := get(closedAddress(t)+"?api_key=secret-in-url", fast, Default())
	if err.Kind != Network || len(err.Attempts) != 3 || !slices.Equal(waited, seconds(2, 8)) {
		t.Fatalf("%+v, waits %v", err, waited)
	}
	if err.Error() != "network error: ConnectionError (3 attempts)" {
		t.Errorf("message = %q", err)
	}
}

func TestSlowHeadersAndTricklingBodyTimeOut(t *testing.T) {
	policy := Policy{Connect: 500 * time.Millisecond, Total: 600 * time.Millisecond}
	slow := func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(3 * time.Second):
		case <-r.Context().Done():
		}
	}
	trickle := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "200")
		for range 200 {
			fmt.Fprint(w, "x")
			w.(http.Flusher).Flush()
			select {
			case <-time.After(100 * time.Millisecond):
			case <-r.Context().Done():
				return
			}
		}
	}
	for name, handler := range map[string]http.HandlerFunc{"headers": slow, "body": trickle} {
		address, _ := server(t, handler)
		began := time.Now()
		_, _, err := get(address, policy, policy)
		if err == nil || err.Kind != Timeout || err.Status != 0 || time.Since(began) > 2*time.Second {
			t.Errorf("%s: %+v after %v", name, err, time.Since(began))
			continue
		}
		if err.Error() != "timeout after 0.6s" {
			t.Errorf("%s: message %q", name, err)
		}
	}
}

func TestInnerFailureWithAttemptsIsFinal(t *testing.T) {
	inner := NewError("inner gave up", Network)
	inner.Attempts = []Attempt{{N: 1, Kind: Network}, {N: 2, Kind: Network}, {N: 3, Kind: Network}}
	calls := 0
	var waited sleeps
	_, err := Fetch(context.Background(), "outer", func() (int, error) { calls++; return 0, inner }, Default(), waited.sleep)
	var failure *Error
	if !errors.As(err, &failure) || failure != inner || calls != 1 || len(waited) != 0 || inner.Target != "outer" {
		t.Errorf("err %v, %d calls, waits %v", err, calls, waited)
	}
}

func TestOnlyRetryableKindsRetry(t *testing.T) {
	calls := 0
	var waited sleeps
	_, err := Fetch(context.Background(), "t", func() (int, error) { calls++; return 0, errors.New("bad data") }, Default(), waited.sleep)
	if kind, _ := Classify(err); calls != 1 || kind != Other || err.Error() != "bad data" || len(waited) != 0 {
		t.Errorf("%d calls, %v", calls, err)
	}
}

func TestParseRetryAfter(t *testing.T) {
	for text, want := range map[string]time.Duration{"5": 5 * time.Second, " 1.5 ": 1500 * time.Millisecond, "-3": 0} {
		if got, ok := ParseRetryAfter(text); !ok || got != want {
			t.Errorf("%q = %v %v, want %v", text, got, ok, want)
		}
	}
	for _, text := range []string{"", "soon"} {
		if _, ok := ParseRetryAfter(text); ok {
			t.Errorf("%q was read", text)
		}
	}
	later := time.Now().Add(time.Hour).UTC().Format(http.TimeFormat)
	if got, ok := ParseRetryAfter(later); !ok || got < 59*time.Minute || got > time.Hour {
		t.Errorf("date = %v %v", got, ok)
	}
}

func TestSanitizeReason(t *testing.T) {
	t.Setenv("FRED_API_KEY", "FRED-KEY-0123456789")
	if got := SanitizeReason("api_key=FRED-KEY-0123456789 failed"); got != "api_key=*** failed" {
		t.Errorf("got %q", got)
	}
	long := strings.Repeat("长", 400)
	if got := []rune(SanitizeReason(long)); len(got) != 300 {
		t.Errorf("kept %d characters", len(got))
	}
	var waited sleeps
	_, err := Fetch(context.Background(), "t", func() (int, error) {
		return 0, errors.New("GET /api/webhooks/123/abc-DEF_9 FRED-KEY-0123456789")
	}, Default(), waited.sleep)
	if err.Error() != "GET /api/webhooks/<redacted> ***" {
		t.Errorf("message = %q", err)
	}
}

func TestGetJSON(t *testing.T) {
	ctx := context.Background()
	var asked string
	address, _ := server(t, func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.RawQuery + " " + r.Header.Get("User-Agent")
		fmt.Fprint(w, `{"a": 1}`)
	})
	var out struct{ A int }
	fetched, err := GetJSON(ctx, address, &out, Request{
		Params: url.Values{"k": {"v"}}, Headers: map[string]string{"User-Agent": "example-ua"}, Policy: fast,
	})
	if err != nil || out.A != 1 || asked != "k=v example-ua" || len(fetched) != 1 {
		t.Fatalf("%v %+v %q %v", err, out, asked, fetched)
	}

	bad, hits := server(t, status(200, "not json"))
	_, err = GetJSON(ctx, bad, &out, Request{Policy: fast, Sleep: func(time.Duration) {}})
	if kind, code := Classify(err); kind != Parse || code != 200 || hits.Load() != 1 ||
		!strings.HasPrefix(err.Error(), "bad json: ") {
		t.Errorf("%v %v %d", err, kind, code)
	}

	secret := "FRED-KEY-0123456789"
	echo, _ := server(t, status(500, "oops "+secret))
	_, err = GetJSON(ctx, echo, &out, Request{Policy: fast, Sleep: func(time.Duration) {},
		Redact: func(s string) string { return strings.ReplaceAll(s, secret, "***") }})
	if strings.Contains(err.Error(), secret) || err.Error() != "http 500: oops *** (3 attempts)" {
		t.Errorf("message = %q", err)
	}
}

func TestDeadline(t *testing.T) {
	began := time.Now()
	_, err := Deadline(context.Background(), 100*time.Millisecond, func() (int, error) { time.Sleep(2 * time.Second); return 1, nil })
	if kind, _ := Classify(err); kind != Timeout || err.Error() != "timeout after 0.1s" || time.Since(began) > time.Second {
		t.Errorf("%v", err)
	}
	if value, err := Deadline(context.Background(), time.Second, func() (int, error) { return 7, nil }); value != 7 || err != nil {
		t.Errorf("%d %v", value, err)
	}
}

// The client goes through the proxy named in the environment. Go reads the environment once per process, so the
// check runs in a child process that starts with the variable set.
func TestClientUsesTheEnvironmentProxy(t *testing.T) {
	if os.Getenv("HTTPX_PROXY_CHILD") == "1" {
		body, err := Read(context.Background(), NewClient(fast), "http://data.example.invalid/series", nil)
		if err != nil || string(body) != "via proxy: data.example.invalid /series" {
			t.Fatalf("%s %v", body, err)
		}
		return
	}
	proxy, hits := server(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "via proxy: %s %s", r.Host, r.URL.Path)
	})
	child := exec.Command(os.Args[0], "-test.run=^TestClientUsesTheEnvironmentProxy$", "-test.v")
	child.Env = append(os.Environ(), "HTTPX_PROXY_CHILD=1", "HTTP_PROXY="+proxy, "http_proxy="+proxy, "NO_PROXY=", "no_proxy=")
	out, err := child.CombinedOutput()
	if err != nil || hits.Load() != 1 {
		t.Fatalf("child: %v, %d proxy hits\n%s", err, hits.Load(), out)
	}
}

// A cancelled request is over: the failure is not one of the kinds worth trying again.
func TestFetchStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var calls int
	var waited sleeps
	_, err := Fetch(ctx, "t", func() (int, error) {
		calls++
		cancel()
		return 0, &url.Error{Op: "Get", URL: "x", Err: context.Canceled} // would count as a network failure
	}, Default(), waited.sleep)
	var failure *Error
	if calls != 1 || len(waited) != 0 || !errors.As(err, &failure) || !errors.Is(err, context.Canceled) ||
		len(failure.Attempts) != 1 {
		t.Errorf("calls %d, waits %v, err %v", calls, waited, err)
	}
	// whatever the source made of it
	_, err = Fetch(ctx, "t", func() (int, error) {
		calls++
		return 0, NewError("SEC 请求失败", Network)
	}, Default(), waited.sleep)
	if calls != 2 || len(waited) != 0 || !errors.Is(err, context.Canceled) {
		t.Errorf("calls %d, waits %v, err %v", calls, waited, err)
	}
}

func TestBackoffWaitHonorsCancel(t *testing.T) {
	for name, sleep := range map[string]func(time.Duration){"default": nil, "given": time.Sleep} {
		ctx, cancel := context.WithCancel(context.Background())
		var calls int
		time.AfterFunc(20*time.Millisecond, cancel)
		began := time.Now()
		_, err := Fetch(ctx, "t", func() (int, error) { calls++; return 0, NewError("slow", Timeout) }, Default(), sleep)
		if took := time.Since(began); took > 70*time.Millisecond || calls != 1 || !errors.Is(err, context.Canceled) {
			t.Errorf("%s: %s, %d calls, %v", name, took, calls, err)
		}
	}
}

// A library call that takes no context is abandoned as soon as the request is cancelled.
func TestDeadlineHonorsCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	release := make(chan struct{})
	defer close(release)
	time.AfterFunc(20*time.Millisecond, cancel)
	began := time.Now()
	_, err := Deadline(ctx, time.Minute, func() (int, error) { <-release; return 0, nil })
	if took := time.Since(began); took > 70*time.Millisecond || !errors.Is(err, context.Canceled) {
		t.Errorf("%s: %v", took, err)
	}
}
