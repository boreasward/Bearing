package feed

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

type Credentials = config.Credentials

// Options permits deterministic requests. Without a custom credential loader, config.LoadCredentials
// reloads the current environment and repository .env file.
type Options struct {
	Client          *http.Client
	Now             func() time.Time
	Sleep           func(context.Context, time.Duration) error
	Limiter         *Limiter
	Credentials     func() (Credentials, error)
	Quota           *Quota
	TradingSession  func(Request, time.Time) (trades, known bool) // optional exchange session evidence
	IsVerifiedStock func(Request) bool                            // optional independent identity evidence for type-less Tiingo metadata
	BaseURL         string                                        // test override for the provider's endpoints
}

func (o Options) Clock() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now()
}

func (o Options) Load() (Credentials, error) {
	if o.Credentials == nil {
		return config.LoadCredentials("")
	}
	credentials, err := o.Credentials()
	if err != nil {
		return Credentials{}, httpx.NewError("cannot load data source credentials", httpx.Other)
	}
	credentials.RegisterSecrets()
	return credentials, nil
}

// Limiter caps in-flight requests at two and spaces request starts. Reuse one instance for a provider across
// clients and credential reloads. NewTransport uses a shared instance per source unless one is supplied.
type Limiter struct {
	slots, pacing chan struct{}
	interval      time.Duration
	next          time.Time
}

func NewLimiter(interval time.Duration) *Limiter {
	return &Limiter{slots: make(chan struct{}, 2), pacing: make(chan struct{}, 1), interval: interval}
}

var providerLimiters sync.Map

func sharedLimiter(source string) *Limiter {
	if v, ok := providerLimiters.Load(source); ok {
		return v.(*Limiter)
	}
	v, _ := providerLimiters.LoadOrStore(source, NewLimiter(200*time.Millisecond))
	return v.(*Limiter)
}

func acquire(ctx context.Context, slots chan struct{}) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case slots <- struct{}{}:
		return nil
	}
}

func (l *Limiter) start(ctx context.Context, options Options) error {
	if err := acquire(ctx, l.pacing); err != nil {
		return err
	}
	defer func() { <-l.pacing }()
	if delay := l.next.Sub(options.Clock()); delay > 0 {
		sleep := options.Sleep
		if sleep == nil {
			sleep = sleepContext
		}
		if err := sleep(ctx, delay); err != nil {
			return err
		}
	}
	l.next = options.Clock().Add(l.interval)
	return ctx.Err()
}

// RunLimited applies the provider's concurrency and pacing limits to an injected client operation.
func (o Options) RunLimited(ctx context.Context, source string, call func() error) error {
	limiter := o.Limiter
	if limiter == nil {
		limiter = sharedLimiter(source)
	}
	if err := acquire(ctx, limiter.slots); err != nil {
		return err
	}
	defer func() { <-limiter.slots }()
	if err := limiter.start(ctx, o); err != nil {
		return err
	}
	return call()
}

func sleepContext(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// QuotaLimits represent stricter plan limits if independently known. A zero or higher limit keeps the Starter cap.
type QuotaLimits struct{ Hourly, Daily, MonthlySymbols int }

// Quota is a process budget independent of HTTP client and credentials. The hourly and daily windows roll,
// and the distinct-symbol count resets at the beginning of a UTC calendar month.
type Quota struct {
	mu       sync.Mutex
	limits   QuotaLimits
	requests []time.Time
	symbols  map[string]bool
	month    string
	cooldown time.Time
}

func NewQuota(limits QuotaLimits) *Quota {
	return &Quota{limits: QuotaLimits{
		Hourly: tighter(limits.Hourly, 50), Daily: tighter(limits.Daily, 1000),
		MonthlySymbols: tighter(limits.MonthlySymbols, 500),
	}}
}

func tighter(requested, cap int) int {
	if requested > 0 && requested < cap {
		return requested
	}
	return cap
}

type Gate interface {
	Allow(time.Time) error
	RateLimited(time.Time, time.Duration)
}

type quotaGate struct {
	quota  *Quota
	symbol string
}

func (q *Quota) Gate(symbol string) Gate {
	return quotaGate{quota: q, symbol: strings.ToUpper(symbol)}
}

func (g quotaGate) Allow(at time.Time) error {
	q := g.quota
	q.mu.Lock()
	defer q.mu.Unlock()
	limited := func() error {
		return httpx.NewError("data source request quota exhausted or cooling down", httpx.HTTP429)
	}
	if at.Before(q.cooldown) {
		return limited()
	}
	month := at.UTC().Format("2006-01")
	if q.month != month {
		q.month, q.symbols = month, make(map[string]bool)
	}
	q.requests = slices.DeleteFunc(q.requests, func(when time.Time) bool { return !when.After(at.Add(-24 * time.Hour)) })
	if len(q.requests) >= q.limits.Daily || !q.symbols[g.symbol] && len(q.symbols) >= q.limits.MonthlySymbols {
		return limited()
	}
	hourly := 0
	for _, when := range q.requests {
		if when.After(at.Add(-time.Hour)) {
			hourly++
		}
	}
	if hourly >= q.limits.Hourly {
		return limited()
	}
	q.requests = append(q.requests, at)
	q.symbols[g.symbol] = true
	return nil
}

func (g quotaGate) RateLimited(at time.Time, delay time.Duration) {
	if delay <= 0 {
		delay = time.Hour
	}
	q := g.quota
	q.mu.Lock()
	defer q.mu.Unlock()
	if until := at.Add(delay); until.After(q.cooldown) {
		q.cooldown = until
	}
}

// Transport executes one bounded GET at a time per call and records the actual HTTP outcome. It never includes
// upstream bodies or request URLs in error text, and rejects redirects before another request can be sent.
type Transport struct {
	source         string
	domestic       bool
	options        Options
	limiter        *Limiter
	client         *http.Client
	mu             sync.Mutex
	proxy          string
	domesticClient *http.Client
}

func NewTransport(source string, domestic bool, options Options) *Transport {
	limiter := options.Limiter
	if limiter == nil {
		limiter = sharedLimiter(source)
	}
	client := options.Client
	if client == nil {
		client = httpx.NewClient(httpx.Once())
	}
	copy := *client
	copy.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Transport{source: source, domestic: domestic, options: options, limiter: limiter, client: &copy}
}

func (t *Transport) httpClient(credentials Credentials) (*http.Client, error) {
	if !t.domestic {
		return t.client, nil
	}
	base := t.client.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	transport, ok := base.(*http.Transport)
	if !ok {
		// An injected RoundTripper owns its network behavior.
		return t.client, nil
	}
	setting := strings.TrimSpace(credentials.CNSourceProxy)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.domesticClient != nil && setting == t.proxy {
		return t.domesticClient, nil
	}
	copy := transport.Clone()
	copy.Proxy = nil
	if setting != "" {
		switch strings.ToLower(setting) {
		case "0", "false", "off":
		case "1", "true", "on":
			copy.Proxy = httpx.NewClient(httpx.Once()).Transport.(*http.Transport).Proxy
		default:
			proxy, err := url.Parse(setting)
			if err != nil || proxy.Host == "" || proxy.Scheme != "http" && proxy.Scheme != "https" && proxy.Scheme != "socks5" && proxy.Scheme != "socks5h" {
				return nil, httpx.NewError("invalid domestic proxy setting", httpx.Other)
			}
			copy.Proxy = http.ProxyURL(proxy)
		}
	}
	client := *t.client
	client.Transport = copy
	if t.domesticClient != nil {
		t.domesticClient.CloseIdleConnections()
	}
	t.domesticClient, t.proxy = &client, setting
	return &client, nil
}

func (o Options) Endpoint(address string) string {
	if o.BaseURL == "" {
		return address
	}
	original, _ := url.Parse(address)
	return strings.TrimRight(o.BaseURL, "/") + original.EscapedPath()
}

func (t *Transport) GetJSON(ctx context.Context, result *Result, address string, params url.Values, headers map[string]string, gate Gate) (json.RawMessage, error) {
	return t.GetJSONWithCredentials(ctx, result, address, params, staticHeaders(headers), gate)
}

// GetJSONWithCredentials derives request headers from the same configuration load used by the transport.
// The callback can fail locally before the request consumes quota or produces an HTTP attempt.
func (t *Transport) GetJSONWithCredentials(ctx context.Context, result *Result, address string, params url.Values, headers func(Credentials) (map[string]string, error), gate Gate) (json.RawMessage, error) {
	body, err := t.get(ctx, result, address, params, headers, gate)
	if err != nil {
		return nil, err
	}
	if !json.Valid(body) {
		return nil, result.ResponseError("invalid provider JSON", httpx.Parse)
	}
	return json.RawMessage(body), nil
}

func staticHeaders(headers map[string]string) func(Credentials) (map[string]string, error) {
	return func(Credentials) (map[string]string, error) { return headers, nil }
}

func (t *Transport) Get(ctx context.Context, result *Result, address string, params url.Values, headers map[string]string, gate Gate) ([]byte, error) {
	return t.get(ctx, result, address, params, staticHeaders(headers), gate)
}

func (t *Transport) get(ctx context.Context, result *Result, address string, params url.Values, loadHeaders func(Credentials) (map[string]string, error), gate Gate) ([]byte, error) {
	credentials, err := t.options.Load()
	if err != nil {
		return nil, err
	}
	headers, err := loadHeaders(credentials)
	if err != nil {
		return nil, err
	}
	client, err := t.httpClient(credentials)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, t.options.Endpoint(address), nil)
	if err != nil || request.URL.Scheme != "https" && request.URL.Scheme != "http" || request.URL.Host == "" || request.URL.User != nil {
		return nil, httpx.NewError("invalid source URL", httpx.Other)
	}
	request.URL.RawQuery = params.Encode()
	request.Header.Set("User-Agent", "Mozilla/5.0")
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	if err := acquire(ctx, t.limiter.slots); err != nil {
		return nil, err
	}
	defer func() { <-t.limiter.slots }()
	if err := t.limiter.start(ctx, t.options); err != nil {
		return nil, err
	}
	started := t.options.Clock()
	if gate != nil {
		if err := gate.Allow(started); err != nil {
			return nil, err
		}
	}
	attempt := httpx.Attempt{N: len(result.Attempts) + 1, Source: t.source}
	defer func() {
		attempt.ElapsedMS = int(max(0, t.options.Clock().Sub(started)).Milliseconds())
		result.Attempts = append(result.Attempts, attempt)
	}()
	response, err := client.Do(request)
	if err != nil {
		attempt.Kind, _ = httpx.Classify(err)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, httpx.NewError("data source connection failed", attempt.Kind)
	}
	defer response.Body.Close()
	attempt.Status = response.StatusCode
	if response.StatusCode != http.StatusOK {
		failure := httpx.StatusError(response.StatusCode, fmt.Sprintf("data source HTTP %d", response.StatusCode), "")
		attempt.Kind = failure.Kind
		if response.StatusCode == http.StatusTooManyRequests {
			delay := retryAfter(response.Header.Get("Retry-After"), t.options.Clock())
			if delay > 0 {
				failure.RetryAfter = &delay
			}
			if gate != nil {
				gate.RateLimited(t.options.Clock(), delay)
			}
		}
		return nil, failure
	}
	const maxBody = 32 << 20
	body, err := io.ReadAll(io.LimitReader(response.Body, maxBody+1))
	if err != nil {
		attempt.Kind = httpx.Network
		if kind, _ := httpx.Classify(err); kind == httpx.Timeout {
			attempt.Kind = kind
		}
		return nil, httpx.NewError("data source body read failed", attempt.Kind)
	}
	if len(body) > maxBody {
		attempt.Kind = httpx.Parse
		return nil, Invalid("data source body exceeds size limit")
	}
	return body, nil
}

func retryAfter(text string, now time.Time) time.Duration {
	if seconds, err := strconv.ParseInt(text, 10, 32); err == nil && seconds > 0 {
		return time.Duration(seconds) * time.Second
	}
	if at, err := http.ParseTime(text); err == nil {
		return max(0, at.Sub(now))
	}
	return 0
}

// ResponseError classifies a decoded HTTP response while retaining its observed status.
func (r *Result) ResponseError(reason string, kind httpx.Kind) error {
	err := httpx.NewError(reason, kind)
	if n := len(r.Attempts); n > 0 {
		attempt := &r.Attempts[n-1]
		attempt.Kind = kind
		err.Status = attempt.Status
	}
	return err
}
