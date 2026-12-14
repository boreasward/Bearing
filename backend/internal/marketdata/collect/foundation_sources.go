package collect

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/security"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/csindex"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/eastmoney"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/sec"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/tencent"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/tiingo"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/yahoo"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

const vendorSEC = "sec"

var foundationOne = decimal.NewFromInt(1)

// FoundationSources holds the sources available to one collection request. Missing entries do not use quota.
type FoundationSources struct {
	Directories      map[string]feed.Directory
	History          map[string]feed.Source
	verifiedUSStocks map[string]bool
	close            func()
}

// NewFoundationSources assembles the verified sources. Feed's per-vendor process limiter and Tiingo quota
// are shared by default, including across credential reloads and reconstruction of Service.
func NewFoundationSources(cfg FoundationConfig, credentials config.Credentials) (FoundationSources, error) {
	verified := make(map[string]bool)
	options := feed.Options{
		Credentials: func() (feed.Credentials, error) {
			return feed.Credentials{TiingoAPIKey: credentials.TiingoAPIKey, CNSourceProxy: credentials.CNSourceProxy}, nil
		},
		TradingSession: func(req feed.Request, day time.Time) (bool, bool) {
			return cfg.Calendars[req.Market].IsTradingDay(day)
		},
		IsVerifiedStock: func(req feed.Request) bool { return req.Market == security.MarketUS && verified[req.Symbol] },
	}
	market, err := yahoo.New(yahoo.Options{Foundation: options})
	if err != nil {
		return FoundationSources{}, err
	}
	east, tx := eastmoney.New(options), tencent.New(options)
	sources := FoundationSources{
		Directories: map[string]feed.Directory{security.VendorEastmoney: east, security.VendorTencent: tx},
		History: map[string]feed.Source{security.VendorYFinance: market, security.VendorEastmoney: east, security.VendorTencent: tx,
			security.VendorCSIndex: csindex.New(options)},
		verifiedUSStocks: verified, close: market.Close,
	}
	if strings.TrimSpace(credentials.SECUserAgent) != "" {
		sources.Directories[vendorSEC] = sec.New(sec.Options{UserAgent: credentials.SECUserAgent})
	}
	if strings.TrimSpace(credentials.TiingoAPIKey) != "" {
		ti := tiingo.New(options)
		sources.Directories[security.VendorTiingo], sources.History[security.VendorTiingo] = ti, ti
	}
	return sources, nil
}

func foundationRoutes(id security.ID, directory bool) []string {
	const y, e, t, c, ti = security.VendorYFinance, security.VendorEastmoney, security.VendorTencent, security.VendorCSIndex, security.VendorTiingo
	if directory {
		if id.AssetType == security.AssetIndex {
			return nil
		}
		if id.Market == security.MarketUS {
			return []string{vendorSEC, ti}
		}
		return []string{e, t}
	}
	switch id.Market {
	case security.MarketUS:
		if id.AssetType == security.AssetIndex {
			return []string{y, e, t}
		}
		return []string{y, ti}
	case security.MarketCN:
		if id.AssetType == security.AssetIndex {
			return []string{e, c, t}
		}
		return []string{e, t}
	default:
		if id.AssetType == security.AssetIndex {
			return []string{e, t, y}
		}
		return []string{e, y, t}
	}
}

func foundationSymbol(p model.Profile, vendor string) (string, bool) {
	if vendor == vendorSEC {
		return p.ID.Code, true
	}
	if p.ID.AssetType == security.AssetIndex {
		symbol := p.VendorSymbols[vendor]
		return symbol, symbol != ""
	}
	return security.VendorSymbol(p.ID, vendor, p.VendorSymbols)
}

func foundationFallback(err error) bool {
	kind, _ := httpx.Classify(err)
	return slices.Contains(defaultFallbackKinds, kind)
}

type foundationFetch[T any] struct {
	value    T
	attempts []httpx.Attempt
	source   string
	backup   bool
	fallback Fallback
	elapsed  int
	err      error
}

// Foundation adapters already expose physical HTTP attempts (including the pages of one fetch).
// Let fetch-1 decide retry delays using a copy of the failure without its final-attempt marker.
func tryFoundation[T any](ctx context.Context, source string, policy httpx.Policy, sleep func(time.Duration),
	call func(context.Context) (T, []httpx.Attempt, error),
) foundationFetch[T] {
	out := foundationFetch[T]{source: source}
	answer, err := httpx.Fetch(ctx, source, func() (T, error) {
		attemptContext, cancel := context.WithTimeout(ctx, policy.Total)
		defer cancel()
		value, attempts, err := call(attemptContext)
		out.value = value
		var failure *httpx.Error
		if errors.As(err, &failure) {
			if len(attempts) == 0 {
				attempts = failure.Attempts
			}
			copy := *failure
			copy.Attempts = nil
			err = &copy
		}
		if err != nil && len(attempts) > 0 {
			kind, status := httpx.Classify(err)
			if status == 0 && (kind == httpx.Parse || kind == httpx.Empty) {
				status = attempts[len(attempts)-1].Status
			}
			if status != 0 && (failure == nil || failure.Status == 0) {
				classified := httpx.NewError(err.Error(), kind)
				classified.Status = status
				err = classified
			}
		}
		out.attempts = appendFoundationAttempts(out.attempts, attempts, source)
		return value, err
	}, policy, sleep)
	out.elapsed = answer.ElapsedMS
	var failed *httpx.Error
	if errors.As(err, &failed) {
		out.elapsed = failed.ElapsedMS()
	}
	out.err = err
	return out
}

func appendFoundationAttempts(to, from []httpx.Attempt, source string) []httpx.Attempt {
	for _, attempt := range from {
		attempt.N = len(to) + 1
		if attempt.Source == "" {
			attempt.Source = source
		}
		to = append(to, attempt)
	}
	return to
}

func nextFoundationFetch[T any](prior, next foundationFetch[T], backup bool) foundationFetch[T] {
	next.attempts = appendFoundationAttempts(prior.attempts, next.attempts, next.source)
	next.elapsed += prior.elapsed
	next.backup = backup
	next.fallback = prior.fallback
	if backup && prior.err != nil && !next.fallback.Tried {
		kind, _ := httpx.Classify(prior.err)
		reason := string(kind)
		next.fallback = Fallback{Tried: true, Reason: &reason}
	}
	return next
}

func feedRequest(id security.ID, symbol string, span security.Span) feed.Request {
	return feed.Request{Symbol: symbol, Market: id.Market, AssetType: id.AssetType, Start: span.Start, End: span.End}
}

func observedFoundationIdentity(id security.ID, req feed.Request, m feed.Metadata) error {
	if m.Symbol != "" && m.Symbol != req.Symbol {
		return feed.Invalid("provider symbol identity does not match request")
	}
	return validFoundationMetadata(id, req, m)
}

func validFoundationMetadata(id security.ID, req feed.Request, m feed.Metadata) error {
	if id.Market == security.MarketCN && id.AssetType == security.AssetStock && m.Exchange != "" && m.Exchange != foundationExchange(id, "") {
		return feed.Invalid("provider exchange identity does not match security suffix")
	}
	if m.Market != "" && req.Market != m.Market || m.AssetType != "" && req.AssetType != m.AssetType {
		return feed.Invalid("provider security identity does not match request")
	}
	loc, currency, err := req.Identity()
	if err != nil {
		return err
	}
	if m.Zone != "" && m.Zone != loc.String() || m.Currency != "" && m.Currency != currency &&
		(req.Market != security.MarketHK || req.AssetType != security.AssetStock || !foundationCurrency(m.Currency)) {
		return feed.Invalid("provider security currency or zone does not match request")
	}
	return nil
}

func foundationCurrency(currency string) bool {
	return currency == "USD" || currency == "CNY" || currency == "HKD"
}

func profileFromSeed(id security.ID, seed *security.IndexSeed, now time.Time) model.Profile {
	p := model.Profile{ID: id}
	if seed != nil {
		p.Exchange, p.Currency, p.FetchedAt = "INDEX", seed.Currency, now.UTC()
		p.NameZH, p.NameEN = &seed.NameZH, &seed.NameEN
		p.VendorSymbols, p.Source = maps.Clone(seed.VendorSymbols), "core_indices"
	}
	return p
}

func foundationExchange(id security.ID, venue string) string {
	if id.AssetType == security.AssetIndex {
		return "INDEX"
	}
	switch id.Market {
	case security.MarketHK:
		return "HKEX"
	case security.MarketCN:
		_, suffix, _ := strings.Cut(id.Code, ".")
		return map[string]string{"SH": "SSE", "SZ": "SZSE", "BJ": "BSE"}[suffix]
	}
	return feed.USExchange(venue)
}

func applyFoundationMetadata(p *model.Profile, vendor string, m feed.Metadata) {
	if m.Exchange != "" {
		if exchange := foundationExchange(p.ID, m.Exchange); exchange != "" && exchange != "US" {
			p.Exchange = exchange
		}
	}
	if m.Currency != "" {
		p.Currency = m.Currency
	}
	if m.Name != "" {
		if m.NameLanguage == "zh" || m.NameLanguage == "" && p.ID.Market == security.MarketCN {
			p.NameZH = &m.Name
		} else {
			p.NameEN = &m.Name
		}
	}
	if !m.ListedDate.IsZero() && feed.Date(m.ListedDate).Equal(m.ListedDate) {
		p.ListedDate = &m.ListedDate
	}
	if m.Symbol != "" && vendor != "" {
		if p.VendorSymbols == nil {
			p.VendorSymbols = make(map[string]string)
		}
		p.VendorSymbols[vendor] = m.Symbol
	}
	if vendor != "" && (m.AssetType != "" || p.Exchange != "" || p.Currency != "" || p.ListedDate != nil || m.Name != "" || m.Symbol != "") {
		p.Source = vendor
	}
}

// Normalize validates an observed result and restores its raw price and action basis. It uses an inclusive
// span of exchange dates and today's actual local adjustment basis at now. Exchange-session evidence can
// additionally be applied with FoundationCoverage before passing the batch to the repository.
func Normalize(result feed.Result, id security.ID, span security.Span, now time.Time) (model.Batch, error) {
	return normalizeFoundation(result, id, span, now, now)
}

func normalizeFoundation(result feed.Result, id security.ID, span security.Span, now, basisAt time.Time) (model.Batch, error) {
	zone, ok := security.Location(id.Market)
	if !ok || span.Start.IsZero() || span.End.Before(span.Start) {
		return model.Batch{}, feed.Invalid("invalid normalization window")
	}
	// Provider symbols have already been verified by the adapter; the canonical code supplies market defaults.
	req := feedRequest(id, id.Code, span)
	if err := validFoundationMetadata(id, req, result.Metadata); err != nil {
		return model.Batch{}, err
	}
	_, currency, _ := req.Identity()
	profile := model.Profile{ID: id, Exchange: foundationExchange(id, "US"), FetchedAt: now.UTC()}
	profile.Currency = currency
	applyFoundationMetadata(&profile, "", result.Metadata)
	batch := model.Batch{Profile: profile, Span: span, BarsComplete: result.BarsComplete,
		ActionsComplete: result.ActionsComplete || id.AssetType == security.AssetIndex, FetchedAt: now.UTC()}
	actualBasis := feed.Date(basisAt.In(zone))
	adjusted := func(a feed.Action) bool {
		return a.PriceBasis == feed.SplitAdjusted && (a.CashDividend != nil || a.RightsPrice != nil)
	}
	adjustedBar := func(b feed.Bar) bool { return b.PriceBasis == feed.SplitAdjusted }
	if slices.ContainsFunc(result.Bars, adjustedBar) || slices.ContainsFunc(result.Actions, adjusted) {
		if !result.SplitChainComplete || !result.Basis.Equal(actualBasis) {
			return model.Batch{}, feed.Invalid("incomplete split chain through actual local basis")
		}
	}
	chain, err := foundationSplitChain(result, span, actualBasis)
	if err != nil {
		return model.Batch{}, err
	}
	for _, row := range result.Bars {
		bar, use, err := normalizeFoundationBar(row, id, span, now, profile.Currency, chain)
		if err != nil {
			return model.Batch{}, err
		}
		if use {
			batch.Bars = append(batch.Bars, bar)
		}
	}
	slices.SortFunc(batch.Bars, func(a, b security.Bar) int { return a.TradeDate.Compare(b.TradeDate) })
	for i := 1; i < len(batch.Bars); i++ {
		if batch.Bars[i].TradeDate.Equal(batch.Bars[i-1].TradeDate) {
			return model.Batch{}, feed.Invalid("duplicate daily bar date")
		}
	}
	if id.AssetType == security.AssetStock {
		batch.Actions, batch.ActionNotes, err = normalizeFoundationActions(result.Actions, span, profile.Currency, chain)
		if err != nil {
			return model.Batch{}, err
		}
	}
	for _, observed := range result.Gaps {
		gap := security.Gap{Span: security.Span{Start: observed.Start, End: observed.End}, Kind: observed.Kind, Reason: observed.Reason}
		switch {
		case observed.Kind == "splits" || observed.Kind == "tail_actions":
			// Through-basis gaps carry different evidence from in-window actions completeness.
			if id.AssetType == security.AssetStock {
				gap.Kind = security.GapBasis
				batch.Gaps = append(batch.Gaps, gap)
			}
		case observed.Kind == security.GapBars || observed.Kind == security.GapCalendar || observed.Kind == security.GapPagination ||
			observed.Kind == security.GapActions && id.AssetType == security.AssetStock:
			if clipped, ok := intersects(gap.Span, span); ok {
				gap.Span = clipped
				batch.Gaps = append(batch.Gaps, gap)
			}
		}
	}
	if id.Market == security.MarketHK && result.DividendsComplete {
		batch.ConfirmedCash = make(map[time.Time]bool)
		for _, a := range batch.Actions {
			if a.CashDividend.IsPositive() && !slices.ContainsFunc(batch.Gaps, func(g security.Gap) bool {
				return (g.Kind == security.GapPagination || g.Kind == security.GapActions) && feed.InWindow(a.ExDate, g.Span.Start, g.Span.End)
			}) {
				batch.ConfirmedCash[a.ExDate] = true
			}
		}
	}
	return batch, nil
}

func foundationSplitChain(result feed.Result, span security.Span, basis time.Time) ([]security.Action, error) {
	factors := make(map[time.Time]decimal.Decimal)
	for _, group := range []struct {
		events []feed.Action
		span   security.Span
	}{
		{result.Actions, span}, {result.TailActions, security.Span{Start: span.End.AddDate(0, 0, 1), End: basis}},
	} {
		for _, a := range group.events {
			if a.SplitFactor == nil || !feed.InWindow(a.Date, group.span.Start, group.span.End) {
				continue
			}
			if !a.SplitFactor.IsPositive() {
				return nil, feed.Invalid("invalid provider split factor")
			}
			factor, ok := factors[a.Date]
			if !ok {
				factor = foundationOne
			}
			factors[a.Date] = factor.Mul(*a.SplitFactor)
		}
	}
	chain := make([]security.Action, 0, len(factors))
	for day, factor := range factors {
		chain = append(chain, security.Action{ExDate: day, SplitFactor: factor, Active: true})
	}
	return chain, nil
}

func normalizeFoundationBar(row feed.Bar, id security.ID, span security.Span, now time.Time, currency string, chain []security.Action) (security.Bar, bool, error) {
	zone, _ := security.Location(id.Market)
	if row.Date.IsZero() || !feed.Date(row.Date).Equal(row.Date) || row.Date.After(feed.Date(now.In(zone))) {
		return security.Bar{}, false, feed.Invalid("invalid or future trade date")
	}
	if !feed.InWindow(row.Date, span.Start, span.End) {
		return security.Bar{}, false, nil
	}
	if row.Volume != nil && row.Volume.IsNegative() {
		return security.Bar{}, false, feed.Invalid("negative volume")
	}
	if !row.HasPrices() {
		return security.Bar{}, false, nil
	}
	zeroVolume := row.Volume == nil || row.Volume.IsZero()
	if zeroVolume && zeroPrices(row) {
		return security.Bar{}, false, nil
	}
	if row.Currency != "" && row.Currency != currency {
		return security.Bar{}, false, feed.Invalid("daily bar trading currency mismatch")
	}
	if row.PriceBasis != "" && row.PriceBasis != feed.Raw && row.PriceBasis != feed.SplitAdjusted {
		return security.Bar{}, false, feed.Invalid("unknown daily bar price basis")
	}
	bar := security.Bar{TradeDate: row.Date, Open: *row.Open, High: *row.High, Low: *row.Low, Close: *row.Close}
	if row.Volume != nil {
		volume := *row.Volume
		switch row.VolumeUnit {
		case feed.Lots:
			if id.AssetType == security.AssetStock {
				volume = volume.Mul(decimal.NewFromInt(100))
			}
		case feed.Shares:
		default:
			return bar, false, feed.Invalid("unknown volume unit")
		}
		if !volume.IsInteger() || !volume.BigInt().IsInt64() {
			return bar, false, feed.Invalid("invalid equity volume")
		}
		bar.Volume = volume.IntPart()
	} else if id.AssetType == security.AssetStock {
		return bar, false, nil
	}
	if row.Turnover != nil {
		value := *row.Turnover
		switch row.TurnoverUnit {
		case feed.CurrencyUnits:
		case feed.TenThousand:
			value = value.Shift(4)
		case feed.HundredMillion:
			value = value.Shift(8)
		default:
			return bar, false, feed.Invalid("unknown turnover unit")
		}
		bar.Turnover = &value
	}
	if row.PriceBasis == feed.SplitAdjusted {
		restored, err := security.RestoreRaw([]security.Bar{bar}, chain, span)
		if err != nil {
			return bar, false, feed.Invalid(err.Error())
		}
		bar = restored[0]
	}
	if err := security.Validate(id, bar, now); err != nil {
		return bar, false, feed.Invalid(err.Error())
	}
	if id.Market == security.MarketCN && id.AssetType == security.AssetStock && zeroVolume {
		return bar, false, nil
	}
	return bar, true, nil
}

func zeroPrices(row feed.Bar) bool {
	return row.Open.IsZero() && row.High.IsZero() && row.Low.IsZero() && row.Close.IsZero()
}

func normalizeFoundationActions(events []feed.Action, span security.Span, currency string, chain []security.Action) ([]security.Action, map[string]string, error) {
	byDay := make(map[time.Time]security.Action)
	notes := make(map[string]string)
	for _, event := range events {
		if !feed.InWindow(event.Date, span.Start, span.End) {
			continue
		}
		if !feed.Date(event.Date).Equal(event.Date) {
			return nil, nil, feed.Invalid("invalid corporate action date")
		}
		a, exists := byDay[event.Date]
		if !exists {
			a = security.Action{ExDate: event.Date, Active: true, SplitFactor: foundationOne}
		}
		if event.SplitFactor != nil {
			a.SplitFactor = a.SplitFactor.Mul(*event.SplitFactor)
		}
		if event.CashDividend != nil && !event.CashDividend.IsZero() {
			if event.CashDividend.IsNegative() || !foundationCurrency(event.DividendCurrency) || a.DividendCurrency != "" && a.DividendCurrency != event.DividendCurrency {
				return nil, nil, feed.Invalid("invalid or mixed same-day cash dividend currencies")
			}
			cash := *event.CashDividend
			if event.PriceBasis == feed.SplitAdjusted {
				cash = cash.Mul(actionCashMultiplier(event.Date, chain))
			}
			a.CashDividend, a.DividendCurrency = a.CashDividend.Add(cash), event.DividendCurrency
		}
		if event.RightsRatio != nil && !event.RightsRatio.IsZero() {
			if event.RightsRatio.IsNegative() || event.RightsPrice != nil && event.RightsPrice.IsNegative() {
				return nil, nil, feed.Invalid("invalid provider rights issue")
			}
			price := event.RightsPrice
			if price != nil && event.RightsCurrency != "" && event.RightsCurrency != currency {
				price = nil
			}
			if price != nil && event.PriceBasis == feed.SplitAdjusted {
				rawPrice := price.Mul(actionCashMultiplier(event.Date, chain))
				price = &rawPrice
			}
			if a.RightsRatio.IsZero() {
				a.RightsPrice = price
			} else if price == nil || a.RightsPrice == nil {
				a.RightsPrice = nil
			} else {
				weighted := a.RightsPrice.Mul(a.RightsRatio).Add(price.Mul(*event.RightsRatio)).Div(a.RightsRatio.Add(*event.RightsRatio))
				a.RightsPrice = &weighted
			}
			a.RightsRatio = a.RightsRatio.Add(*event.RightsRatio)
		}
		byDay[event.Date] = a
		if event.RawNote != "" {
			key := event.Date.Format(time.DateOnly)
			notes[key] = strings.TrimSpace(notes[key] + "\n" + event.RawNote)
		}
	}
	var actions []security.Action
	for _, a := range byDay {
		if !a.SplitFactor.Equal(foundationOne) || !a.CashDividend.IsZero() || !a.RightsRatio.IsZero() {
			actions = append(actions, a)
		}
	}
	slices.SortFunc(actions, func(a, b security.Action) int { return a.ExDate.Compare(b.ExDate) })
	return actions, notes, nil
}

func actionCashMultiplier(day time.Time, chain []security.Action) decimal.Decimal {
	// Daily prices are after the day's split. Cash is normalized to the old share on ex-date.
	factor := foundationOne
	for _, a := range chain {
		if !a.ExDate.Before(day) {
			factor = factor.Mul(a.SplitFactor)
		}
	}
	return factor
}
