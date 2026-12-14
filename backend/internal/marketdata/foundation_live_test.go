//go:build live

package marketdata

import (
	"context"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/security"
	"github.com/boreasward/Bearing/backend/internal/marketdata/collect"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/csindex"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/eastmoney"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/sec"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/tencent"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/tiingo"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/yahoo"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
	"github.com/shopspring/decimal"
)

const (
	liveYahoo   = security.VendorYFinance
	liveTiingo  = security.VendorTiingo
	liveEast    = security.VendorEastmoney
	liveTencent = security.VendorTencent
)

type liveParity struct {
	calendar security.Calendar
	id       security.ID
	span     security.Span
	now      time.Time
	expected []time.Time
	route    []string
}

type liveSeries struct {
	publicOnly         bool
	full               bool
	accepted, rejected map[time.Time]security.Bar
	result             feed.Result
}

func TestFoundationMarketParity(t *testing.T) {
	if os.Getenv("IA_MD_LIVE") != "1" {
		t.Skip("set IA_MD_LIVE=1 for public, read-only quotes")
	}
	cfg, err := collect.LoadFoundationConfig("../../..")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	t.Logf("snapshot=%s; exchange calendars determine every expected session", now.Format(time.RFC3339))
	credentials := feed.Credentials{TiingoAPIKey: strings.TrimSpace(os.Getenv("TIINGO_API_KEY")), SECUserAgent: strings.TrimSpace(os.Getenv("SEC_USER_AGENT"))}
	credentials.RegisterSecrets()
	options := feed.Options{Now: func() time.Time { return now }, Credentials: func() (feed.Credentials, error) { return credentials, nil },
		TradingSession: func(req feed.Request, day time.Time) (bool, bool) { return cfg.Calendars[req.Market].IsTradingDay(day) },
		IsVerifiedStock: func(req feed.Request) bool {
			return req.Market == "US" && (req.Symbol == "AAPL" || req.Symbol == "NVDA")
		},
	}
	policy := httpx.Once()
	policy.Total, policy.Connect = 10*time.Second, 5*time.Second
	public := options
	public.Client = httpx.NewClient(policy)
	y, err := yahoo.New(yahoo.Options{TimeoutSeconds: 8, Foundation: options})
	if err != nil {
		t.Fatal(err)
	}
	defer y.Close()
	yPublic, err := yahoo.New(yahoo.Options{Foundation: public})
	if err != nil {
		t.Fatal(err)
	}
	defer yPublic.Close()
	ti := tiingo.New(public)
	sources := map[string]feed.Source{liveYahoo: y, liveTiingo: ti, liveEast: eastmoney.New(public),
		liveTencent: tencent.New(public), security.VendorCSIndex: csindex.New(public)}
	t.Run("source_access", func(t *testing.T) { checkFoundationLiveAccess(t, credentials, ti) })

	var anyPairs, routePairs, switches, probed int
	run := func(label, name string, vendors []string, explicit map[string]string, years int, span security.Span, splitDate string, factor int64) {
		t.Helper()
		t.Run(label, func(t *testing.T) {
			id, err := security.ParseID(name)
			if err != nil {
				t.Fatal(err)
			}
			p := liveParity{calendar: cfg.Calendars[id.Market], id: id, span: span, now: now}
			if span.Start.IsZero() {
				zone, _ := security.Location(id.Market)
				today := feed.Date(now.In(zone))
				end, ok := security.LastClosed(p.calendar, today, now)
				if !ok {
					t.Fatal("UNVERIFIED no latest closed exchange session")
				}
				p.span = security.Span{Start: end.AddDate(-years, 0, 1), End: end}
			}
			days, unknown := security.ExpectedTradingDays(p.calendar, p.span)
			p.expected = days
			if len(days) == 0 || len(unknown) != 0 {
				t.Fatalf("UNVERIFIED no complete calendar: days=%d unknown=%v", len(days), unknown)
			}
			t.Logf("sample=%s window=%s..%s expected=%d first=%s last=%s", id, liveDay(p.span.Start), liveDay(p.span.End), len(days), liveDay(days[0]), liveDay(days[len(days)-1]))
			series := make(map[string]liveSeries)
			for _, vendor := range vendors {
				symbol, ok := security.VendorSymbol(id, vendor, explicit)
				if !ok {
					t.Fatalf("UNVERIFIED no mapping for %s/%s", name, vendor)
				}
				series[vendor] = p.read(t, vendor, symbol, sources[vendor], yPublic)
				if splitDate != "" {
					p.checkSplit(t, vendor, series[vendor].result, feed.DateField(splitDate), decimal.NewFromInt(factor))
				}
			}
			if id.AssetType == security.AssetIndex {
				p.route = cfg.IndexRoute(id)
				anyPair, routePair := p.indices(t, vendors, series)
				if anyPair {
					anyPairs++
				}
				if routePair {
					routePairs++
				} else {
					t.Error("UNVERIFIED index: no full-window pair on production route")
				}
				// This separate request uses the same history selection, validation and
				// error classification as collection. No fallback is forced.
				collector := collect.Foundation{Config: cfg, Sources: collect.FoundationSources{History: sources}, Deps: collect.Deps{Clock: options.Now, Sleep: time.Sleep}}
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				defer cancel()
				selected, switched, attempts, err := collector.ProbeIndex(ctx, id, p.span, now)
				probed++
				if switched {
					switches++
				}
				t.Logf("index route=%v any_pair=%t route_pair=%t selected=%s actual_full_fallback=%t %s", p.route, anyPair, routePair, selected, switched, liveAccess(err, attempts))
				return
			}
			if id.Market == "CN" {
				pairs := 0
				for _, vendor := range vendors {
					pairs += p.ratios(t, vendor, series[vendor])
				}
				if pairs == 0 {
					t.Error("UNVERIFIED CN units: no source supplied valid volume/turnover pairs")
				}
			}
			for i, a := range vendors {
				for _, b := range vendors[i+1:] {
					p.compare(t, a, b, series[a], series[b])
				}
			}
		})
	}
	span := func(start, end string) security.Span {
		return security.Span{Start: feed.DateField(start), End: feed.DateField(end)}
	}
	us, cn, hk := []string{liveYahoo, liveTiingo}, []string{liveEast, liveTencent}, []string{liveEast, liveTencent, liveYahoo}
	for _, id := range []string{"US:stock:AAPL", "US:stock:NVDA", "CN:stock:600519.SH", "CN:stock:002594.SZ", "CN:stock:688981.SH", "CN:stock:300750.SZ", "CN:stock:835185.BJ", "CN:stock:920185.BJ", "HK:stock:00700.HK", "HK:stock:00005.HK"} {
		vendors, years := cn, 1
		switch id[:2] {
		case "US":
			vendors, years = us, 2
		case "HK":
			vendors = hk
		}
		run(id, id, vendors, nil, years, security.Span{}, "", 0)
	}
	run("NVDA_pre_split", "US:stock:NVDA", us, nil, 0, span("2024-05-10", "2024-06-07"), "2024-06-10", 10)
	run("BYD_distribution", "CN:stock:002594.SZ", cn, nil, 0, span("2025-07-28", "2025-08-01"), "2025-07-29", 3)
	run("BSE_old_code_historical", "CN:stock:835185.BJ", cn, nil, 0, span("2024-10-08", "2024-10-11"), "", 0)
	for _, id := range []string{"HK:stock:00700.HK", "HK:stock:00005.HK"} {
		run(id+"_historical_half_days", id, hk, nil, 0, span("2024-12-24", "2025-01-28"), "", 0)
	}
	if len(cfg.Indices) != 13 {
		t.Fatalf("expected 13 core indices, got %d", len(cfg.Indices))
	}
	for _, index := range cfg.Indices {
		run(index.ID.String(), index.ID.String(), slices.Sorted(maps.Keys(index.VendorSymbols)), index.VendorSymbols, 1, security.Span{}, "", 0)
	}
	t.Logf("index evidence universe=%d probed=%d any_full_pair=%d production_full_pair=%d actual_full_fallback=%d", len(cfg.Indices), probed, anyPairs, routePairs, switches)
}

func checkFoundationLiveAccess(t *testing.T, creds feed.Credentials, ti *tiingo.Client) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req := feed.Request{Symbol: "AAPL", Market: "US", AssetType: "stock"}
	if creds.SECUserAgent == "" {
		t.Log("UNVERIFIED SEC directory: SEC_USER_AGENT absent; no SEC request")
	} else {
		m, err := sec.New(sec.Options{UserAgent: creds.SECUserAgent}).Lookup(ctx, req)
		if err != nil || m.Symbol != req.Symbol || m.Name == "" {
			t.Logf("UNVERIFIED SEC directory: %s", liveAccess(err, m.Attempts))
		} else {
			t.Logf("VERIFIED SEC directory ticker and name: %s", liveAccess(err, m.Attempts))
		}
	}
	if creds.TiingoAPIKey == "" {
		req.Start, req.End = feed.DateField("2025-07-29"), feed.DateField("2025-07-29")
		q, err := liveFetch(ti, req)
		if err == nil || len(q.Attempts) != 0 {
			t.Errorf("FAILED Tiingo US absent-key guard: %s", liveAccess(err, q.Attempts))
		} else {
			t.Log("UNVERIFIED Tiingo US free access: TIINGO_API_KEY absent; confirmed zero requests")
		}
	}
	req = feed.Request{Symbol: "600519", Market: "CN", AssetType: "stock", Start: feed.DateField("2025-07-29"), End: feed.DateField("2025-07-29")}
	q, err := ti.Fetch(ctx, req)
	m, lookupErr := ti.Lookup(ctx, req)
	fetchKind, _ := httpx.Classify(err)
	lookupKind, _ := httpx.Classify(lookupErr)
	if err == nil || lookupErr == nil || fetchKind != httpx.Parse || lookupKind != httpx.Parse || len(q.Attempts)+len(m.Attempts) != 0 {
		t.Errorf("FAILED optional Tiingo CN market guard: fetch=%s lookup=%s", liveAccess(err, q.Attempts), liveAccess(lookupErr, m.Attempts))
	} else {
		t.Log("UNVERIFIED optional Tiingo CN data: confirmed adapter market guard for lookup and history (zero requests)")
	}
}

func liveDay(day time.Time) string {
	if day.IsZero() {
		return "n/a"
	}
	return day.Format(time.DateOnly)
}

func liveAccess(err error, attempts []httpx.Attempt) string {
	items := make([]string, 0, len(attempts))
	for _, a := range attempts {
		items = append(items, fmt.Sprintf("%d/%s", a.Status, a.Kind))
	}
	if err == nil {
		return fmt.Sprintf("ok attempts=%v", items)
	}
	kind, status := httpx.Classify(err)
	return fmt.Sprintf("error=%s status=%d attempts=%v", kind, status, items)
}

func liveFetch(source feed.Source, req feed.Request) (feed.Result, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return source.Fetch(ctx, req)
}

func (p liveParity) read(t *testing.T, vendor, symbol string, source, yahooPublic feed.Source) liveSeries {
	t.Helper()
	req := feed.Request{Symbol: symbol, Market: p.id.Market, AssetType: p.id.AssetType, Start: p.span.Start, End: p.span.End}
	r, err := liveFetch(source, req)
	publicOnly := false
	if vendor == liveYahoo && err != nil && len(r.Bars) == 0 && len(r.Gaps) == 0 {
		kind, _ := httpx.Classify(err)
		if kind == httpx.HTTP4xx || kind == httpx.HTTP5xx || kind == httpx.Network || kind == httpx.Timeout {
			t.Logf("%s %s authenticated access %s; trying public chart", vendor, symbol, liveAccess(err, r.Attempts))
			publicOnly = true
			r, err = liveFetch(yahooPublic, req)
		}
	}
	s := liveSeries{publicOnly: publicOnly, accepted: map[time.Time]security.Bar{}, rejected: map[time.Time]security.Bar{}, result: r}
	t.Logf("%s symbol=%s returned=%q currency=%q rows=%d bars_complete=%t splits_complete=%t chain_complete=%t events=%d+%d %s",
		vendor, symbol, r.Metadata.Symbol, r.Metadata.Currency, len(r.Bars), r.BarsComplete, r.SplitsComplete, r.SplitChainComplete,
		len(r.Actions), len(r.TailActions), liveAccess(err, r.Attempts))
	for _, gap := range r.Gaps {
		if gap.ObservedBar == nil {
			t.Logf("%s gap=%s %s..%s %s", vendor, gap.Kind, liveDay(gap.Start), liveDay(gap.End), httpx.SanitizeReason(gap.Reason))
			continue
		}
		bar := *gap.ObservedBar
		t.Logf("%s rejected observation %s close=%v volume=%v[%s] basis=%s reason=%s", vendor, liveDay(bar.Date), bar.Close, bar.Volume, bar.VolumeUnit, bar.PriceBasis, httpx.SanitizeReason(gap.Reason))
		observed := r
		observed.Bars, observed.Gaps = []feed.Bar{bar}, nil
		batch, normErr := collect.Normalize(observed, p.id, p.span, p.now)
		if normErr == nil && len(batch.Bars) == 1 {
			s.rejected[bar.Date] = batch.Bars[0]
		} else {
			t.Logf("%s rejected observation cannot establish raw price: %v", vendor, normErr)
		}
	}
	if len(r.Bars) == 0 {
		return s
	}
	if r.Metadata.Symbol != symbol || (p.id.Market == "HK" && r.Metadata.Currency != "HKD") {
		t.Errorf("FAILED %s returned no matching symbol/currency evidence", vendor)
		return s
	}
	batch, normErr := collect.Normalize(r, p.id, p.span, p.now)
	if normErr != nil {
		t.Errorf("FAILED %s normalization: %v", vendor, normErr)
		return s
	}
	for _, bar := range batch.Bars {
		if !slices.Contains(p.expected, bar.TradeDate) {
			t.Errorf("FAILED %s unexpected session %s", vendor, liveDay(bar.TradeDate))
			continue
		}
		s.accepted[bar.TradeDate] = bar
	}
	missing := []string{}
	for _, day := range p.expected {
		if _, ok := s.accepted[day]; !ok {
			missing = append(missing, liveDay(day))
		}
	}
	s.full = err == nil && r.BarsComplete && len(missing) == 0 && len(s.accepted) == len(r.Bars)
	t.Logf("%s normalized=%d missing=%d sample_missing=%v full=%t", vendor, len(s.accepted), len(missing), missing[:min(12, len(missing))], s.full)
	if last, ok := s.accepted[p.expected[len(p.expected)-1]]; ok {
		t.Logf("%s final session %s raw OHLC=%s/%s/%s/%s currency=%s", vendor, liveDay(last.TradeDate), last.Open, last.High, last.Low, last.Close, batch.Profile.Currency)
	}
	return s
}

func (p liveParity) ratios(t *testing.T, vendor string, s liveSeries) int {
	t.Helper()
	lower, upper := decimal.RequireFromString("0.85"), decimal.RequireFromString("1.15")
	var low, high decimal.Decimal
	n, outs := 0, 0
	for _, day := range p.expected {
		b, ok := s.accepted[day]
		if !ok || b.Turnover == nil || !b.Turnover.IsPositive() || b.Volume <= 0 || !b.Close.IsPositive() {
			continue
		}
		denominator := decimal.NewFromInt(b.Volume).Mul(b.Close)
		v := b.Turnover.Div(denominator)
		if n == 0 || v.LessThan(low) {
			low = v
		}
		high = decimal.Max(high, v)
		n++
		if b.Turnover.LessThan(lower.Mul(denominator)) || b.Turnover.GreaterThan(upper.Mul(denominator)) {
			outs++
			t.Logf("%s ratio conflict %s close=%s shares=%d turnover_CNY=%s ratio=%s", vendor, liveDay(day), b.Close, b.Volume, b.Turnover, v)
		}
	}
	t.Logf("%s turnover_CNY/(shares*raw_close_CNY) n=%d missing_or_nonpositive=%d range=%s..%s outside=%d", vendor, n, len(s.accepted)-n, low, high, outs)
	if outs > 0 {
		t.Errorf("FAILED %s turnover ratio outside [0.85,1.15]: %d rows", vendor, outs)
	} else if n == 0 {
		t.Logf("UNVERIFIED %s turnover ratio: no positive paired quantities", vendor)
	} else {
		t.Logf("VERIFIED %s turnover ratios for %d valid pairs", vendor, n)
	}
	return n
}

func (p liveParity) checkSplit(t *testing.T, vendor string, r feed.Result, day time.Time, want decimal.Decimal) {
	t.Helper()
	splits, conflicts := liveSplits(r)
	if conflicts > 0 {
		t.Errorf("FAILED %s returned conflicting split observations", vendor)
		return
	}
	got, ok := splits[day]
	complete := r.SplitsComplete
	if day.After(p.span.End) {
		complete = r.SplitChainComplete
	}
	if !ok && !complete {
		t.Errorf("UNVERIFIED %s split %s: incomplete event evidence", vendor, liveDay(day))
	} else if !ok || !got.Equal(want) {
		t.Errorf("FAILED %s split %s observed=%s want=%s", vendor, liveDay(day), got, want)
	} else {
		t.Logf("VERIFIED %s split %s factor=%s tail=%t", vendor, liveDay(day), got, day.After(p.span.End))
		for _, a := range r.Actions {
			if a.Date.Equal(day) {
				t.Logf("%s event %s cash=%v currency=%s", vendor, liveDay(day), a.CashDividend, a.DividendCurrency)
			}
		}
	}
}

func liveSplits(r feed.Result) (map[time.Time]decimal.Decimal, int) {
	out := map[time.Time]decimal.Decimal{}
	conflicts := 0
	for _, a := range slices.Concat(r.Actions, r.TailActions) {
		if a.SplitFactor == nil || a.SplitFactor.Equal(decimal.NewFromInt(1)) {
			continue
		}
		if previous, ok := out[a.Date]; ok && !previous.Equal(*a.SplitFactor) {
			conflicts++
		}
		out[a.Date] = *a.SplitFactor
	}
	return out, conflicts
}

func (p liveParity) compare(t *testing.T, aName, bName string, a, b liveSeries) {
	t.Helper()
	us := p.id.Market == "US"
	limit := decimal.RequireFromString("0.01")
	metric := "raw_close"
	if us {
		limit, metric = decimal.RequireFromString("0.0001"), "raw_OHLC_relative"
	}
	accepted, compared, conflicts := 0, 0, 0
	var maxDelta decimal.Decimal
	var maxDate time.Time
	for _, day := range p.expected {
		x, okA := a.accepted[day]
		y, okB := b.accepted[day]
		if okA && okB {
			accepted++
		}
		if !okA {
			x, okA = a.rejected[day]
		}
		if !okB {
			y, okB = b.rejected[day]
		}
		if !okA || !okB {
			continue
		}
		compared++
		pairs := [][2]decimal.Decimal{{x.Close, y.Close}}
		fields := []string{"close"}
		if us {
			pairs = append(pairs, [2]decimal.Decimal{x.Open, y.Open}, [2]decimal.Decimal{x.High, y.High}, [2]decimal.Decimal{x.Low, y.Low})
			fields = append(fields, "open", "high", "low")
		}
		for i, pair := range pairs {
			diff := pair[0].Sub(pair[1]).Abs()
			delta, allowed := diff, limit
			if us {
				delta, allowed = diff.Div(pair[1].Abs()), limit.Mul(pair[1].Abs())
			}
			if maxDate.IsZero() || delta.GreaterThan(maxDelta) {
				maxDelta, maxDate = delta, day
			}
			if diff.GreaterThan(allowed) {
				conflicts++
				_, rejectedA := a.rejected[day]
				_, rejectedB := b.rejected[day]
				t.Logf("%s/%s conflict %s %s %s/%s delta=%s rejected=%t/%t", aName, bName, liveDay(day), fields[i], pair[0], pair[1], delta, rejectedA, rejectedB)
			}
		}
	}
	t.Logf("%s/%s %s accepted_overlap=%d diagnostic_overlap=%d expected=%d max_delta=%s at=%s limit=%s conflicts=%d",
		aName, bName, metric, accepted, compared, len(p.expected), maxDelta, liveDay(maxDate), limit, conflicts)
	splitCoverage, splitMatch := true, true
	if us {
		splitCoverage = a.result.SplitsComplete && b.result.SplitsComplete && a.result.SplitChainComplete && b.result.SplitChainComplete
		x, nx := liveSplits(a.result)
		y, ny := liveSplits(b.result)
		splitMatch = nx+ny == 0 && maps.EqualFunc(x, y, func(l, r decimal.Decimal) bool { return l.Equal(r) })
		t.Logf("%s/%s split evidence complete=%t exact_match=%t events=%d/%d conflicting_duplicates=%d/%d", aName, bName, splitCoverage, splitMatch, len(x), len(y), nx, ny)
		for _, item := range []struct {
			vendor string
			splits map[time.Time]decimal.Decimal
		}{{aName, x}, {bName, y}} {
			for _, day := range slices.SortedFunc(maps.Keys(item.splits), time.Time.Compare) {
				t.Logf("%s split observation %s factor=%s", item.vendor, liveDay(day), item.splits[day])
			}
		}
	}
	switch {
	case conflicts > 0 || splitCoverage && !splitMatch:
		t.Errorf("FAILED %s/%s parity: conflicts=%d split_match=%t", aName, bName, conflicts, splitMatch)
	case accepted == 0 || accepted != len(p.expected) || !a.full || !b.full || !splitCoverage:
		t.Errorf("UNVERIFIED %s/%s parity: need complete windows with genuine overlap and applicable split evidence", aName, bName)
	default:
		t.Logf("VERIFIED %s/%s full-window parity", aName, bName)
	}
}

func (p liveParity) indices(t *testing.T, vendors []string, series map[string]liveSeries) (bool, bool) {
	t.Helper()
	for _, vendor := range vendors {
		r := series[vendor].result
		if len(r.Actions)+len(r.TailActions) != 0 {
			t.Errorf("FAILED %s index response contains corporate actions", vendor)
		}
	}
	anyPair, routed := false, false
	for i, a := range vendors {
		for _, b := range vendors[i+1:] {
			var overlap []time.Time
			var maxDelta decimal.Decimal
			var maxDate time.Time
			for _, day := range p.expected {
				if _, ok := series[a].accepted[day]; ok {
					if _, ok := series[b].accepted[day]; ok {
						overlap = append(overlap, day)
						x, y := series[a].accepted[day].Close, series[b].accepted[day].Close
						delta := x.Sub(y).Abs().Div(y.Abs())
						if maxDate.IsZero() || delta.GreaterThan(maxDelta) {
							maxDelta, maxDate = delta, day
						}
					}
				}
			}
			if len(overlap) > 0 {
				first, last := overlap[0], overlap[len(overlap)-1]
				t.Logf("%s/%s index overlap=%d first=%s last=%s ending_closes=%s/%s max_relative_close=%s at=%s", a, b, len(overlap), liveDay(first), liveDay(last), series[a].accepted[last].Close, series[b].accepted[last].Close, maxDelta, liveDay(maxDate))
			} else {
				t.Logf("UNVERIFIED %s/%s index overlap=0", a, b)
			}
			if series[a].full && series[b].full && len(overlap) == len(p.expected) {
				anyPair = true
				if slices.Contains(p.route, a) && slices.Contains(p.route, b) && !series[a].publicOnly && !series[b].publicOnly {
					routed = true
				}
			}
		}
	}
	return anyPair, routed
}

func TestLiveIndexRoutingEvidence(t *testing.T) {
	id, _ := security.ParseID("CN:index:399001.SZ")
	day := feed.DateField("2026-12-11")
	cfg, err := collect.LoadFoundationConfig("../../..")
	if err != nil {
		t.Fatal(err)
	}
	p := liveParity{id: id, expected: []time.Time{day}, route: cfg.IndexRoute(id)}
	s := liveSeries{full: true, accepted: map[time.Time]security.Bar{day: {Close: decimal.NewFromInt(100)}}}
	if anyPair, routePair := p.indices(t, []string{liveTencent, liveYahoo}, map[string]liveSeries{liveTencent: s, liveYahoo: s}); !anyPair || routePair {
		t.Error("CN Tencent/Yahoo cannot certify a production pair")
	}
	if anyPair, routePair := p.indices(t, []string{liveEast, liveTencent}, map[string]liveSeries{liveTencent: s, liveEast: s}); !anyPair || !routePair {
		t.Error("mapped Eastmoney/Tencent pair should count")
	}
	if liveDay(time.Time{}) == "0001-01-01" {
		t.Error("zero comparison date exposed")
	}
}

type indexProbeSource func(context.Context, feed.Request) (feed.Result, error)

func (source indexProbeSource) Fetch(ctx context.Context, r feed.Request) (feed.Result, error) {
	return source(ctx, r)
}
func TestLiveIndexProbeClassification(t *testing.T) {
	cfg, err := collect.LoadFoundationConfig("../../..")
	if err != nil {
		t.Fatal(err)
	}
	id, _ := security.ParseID("CN:index:000001.SH")
	day, now := feed.DateField("2026-12-11"), feed.DateField("2026-12-12")
	for _, block := range []bool{true, false} {
		calls := 0
		f := collect.Foundation{Config: cfg, Deps: collect.Deps{Sleep: func(time.Duration) {}, Clock: func() time.Time { return now }}, Sources: collect.FoundationSources{History: map[string]feed.Source{
			liveEast: indexProbeSource(func(context.Context, feed.Request) (feed.Result, error) {
				return feed.Result{}, feed.Empty("no prices")
			}),
			security.VendorCSIndex: indexProbeSource(func(context.Context, feed.Request) (feed.Result, error) {
				if block {
					err := httpx.NewError("forbidden", httpx.HTTP4xx)
					err.Status = 403
					return feed.Result{}, err
				}
				return feed.Result{}, feed.Empty("no prices")
			}),
			liveTencent: indexProbeSource(func(_ context.Context, r feed.Request) (feed.Result, error) {
				calls++
				v := feed.Decimal("100")
				return feed.Result{Metadata: feed.Metadata{Symbol: r.Symbol, Market: "CN", AssetType: "index"}, BarsComplete: true, Bars: []feed.Bar{{Date: day, Open: v, High: v, Low: v, Close: v}}}, nil
			}),
		}}}
		source, switched, _, err := f.ProbeIndex(context.Background(), id, security.Span{Start: day, End: day}, now)
		if block && (calls != 0 || switched || err == nil) || !block && (calls != 1 || !switched || source != liveTencent || err != nil) {
			t.Fatalf("block=%v switched=%v calls=%d selected=%s err=%v", block, switched, calls, source, err)
		}
	}
}
