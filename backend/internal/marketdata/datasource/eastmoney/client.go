// Package eastmoney reads Eastmoney instrument search, raw daily quotes, and corporate action tables.
package eastmoney

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
	"github.com/shopspring/decimal"
)

const (
	searchURL = "https://searchapi.eastmoney.com/api/suggest/get"
	quoteURL  = "https://push2.eastmoney.com/api/qt/stock/get"
	chartURL  = "https://push2his.eastmoney.com/api/qt/stock/kline/get"
	actionURL = "https://datacenter-web.eastmoney.com/api/data/v1/get"
	rowLimit  = 10000
)

var _ feed.Source = (*Client)(nil)
var _ feed.Directory = (*Client)(nil)

var secidPattern = regexp.MustCompile(`^(0|1|100|116|124)\.([0-9A-Z]+)$`)
var marketHeaders = map[string]string{"Referer": "https://quote.eastmoney.com/"}

type Client struct {
	options feed.Options
	http    *feed.Transport
}

func New(options feed.Options) *Client {
	return &Client{options: options, http: feed.NewTransport("eastmoney", true, options)}
}

func (c *Client) Lookup(ctx context.Context, req feed.Request) (feed.Metadata, error) {
	var result feed.Result
	m, err := c.lookup(ctx, req, &result)
	m.Attempts = result.Attempts
	return m, err
}

func (c *Client) lookup(ctx context.Context, req feed.Request, result *feed.Result) (feed.Metadata, error) {
	loc, currency, err := req.Identity()
	if err != nil {
		return feed.Metadata{}, err
	}
	secid := req.Symbol
	parts := secidPattern.FindStringSubmatch(secid)
	if parts == nil || !allowedMarket(req, parts[1]) {
		return feed.Metadata{}, feed.Invalid("unsupported Eastmoney symbol for this market and asset type")
	}
	var answer struct {
		QuotationCodeTable *struct {
			Data []struct {
				Code, QuoteID, Classify, Name, SecurityTypeName, TypeUS string
			}
		}
	}
	if err := c.get(ctx, result, searchURL, url.Values{"input": {parts[2]}, "type": {"14"}, "count": {"30"}}, &answer); err != nil {
		return feed.Metadata{}, err
	}
	if answer.QuotationCodeTable == nil {
		return feed.Metadata{}, result.ResponseError("invalid Eastmoney instrument search", httpx.Parse)
	}
	for _, row := range answer.QuotationCodeTable.Data {
		if row.QuoteID != secid || row.Code != parts[2] {
			continue
		}
		exchange, kind := instrumentType(parts[1], row.Classify, row.SecurityTypeName, row.TypeUS)
		if kind != req.AssetType {
			return feed.Metadata{}, result.ResponseError("Eastmoney instrument type does not match request", httpx.Parse)
		}
		if req.Market == "HK" && kind == "stock" {
			currency, err = c.counterCurrency(ctx, result, secid, row.Code)
			if err != nil {
				return feed.Metadata{}, err
			}
		}
		return feed.Metadata{Symbol: secid, Market: req.Market, AssetType: kind, Name: row.Name, NameLanguage: "zh", Exchange: exchange,
			Zone: loc.String(), Currency: currency}, nil
	}
	return feed.Metadata{}, result.ResponseError("Eastmoney instrument not found", httpx.Empty)
}

func allowedMarket(req feed.Request, prefix string) bool {
	switch req.Market {
	case "US":
		return req.AssetType == "index" && (req.Symbol == "100.SPX" || req.Symbol == "100.DJIA" ||
			req.Symbol == "100.NDX" || req.Symbol == "100.NDX100")
	case "CN":
		return prefix == "0" || prefix == "1"
	case "HK":
		if req.AssetType == "index" {
			return req.Symbol == "100.HSI" || req.Symbol == "100.HSCEI" || req.Symbol == "124.HSTECH"
		}
		return prefix == "116"
	}
	return false
}

func instrumentType(prefix, classify, typeName, typeUS string) (exchange, kind string) {
	switch {
	case typeName == "指数":
		exchange = map[string]string{"0": "SZSE", "1": "SSE"}[prefix]
		return exchange, "index"
	case prefix == "116" && classify == "HK" && typeName == "港股" && typeUS == "3":
		return "HKEX", "stock"
	case prefix == "0" && typeName == "京A":
		return "BSE", "stock"
	case prefix == "0" && (typeName == "深A" || typeName == "创业板"):
		return "SZSE", "stock"
	case prefix == "1" && (typeName == "沪A" || typeName == "科创板"):
		return "SSE", "stock"
	}
	return "", ""
}

func (c *Client) counterCurrency(ctx context.Context, result *feed.Result, secid, code string) (string, error) {
	var quote struct {
		Data *struct {
			Code     string `json:"f57"`
			Market   string `json:"f112"`
			Currency string `json:"f172"`
		}
	}
	params := url.Values{"secid": {secid}, "fields": {"f57,f112,f172"}}
	if err := c.get(ctx, result, quoteURL, params, &quote); err != nil {
		kind, _ := httpx.Classify(err)
		if kind == httpx.Network || kind == httpx.Timeout || kind == httpx.HTTP5xx {
			// HKEX allocates regular equities to 00001–09999 and RMB counters to 80000–89999.
			// Lookup has already excluded ETFs, including USD counters in the regular range.
			if number, err := strconv.Atoi(code); len(code) == 5 && err == nil {
				switch {
				case number >= 1 && number <= 9999:
					return "HKD", nil
				case number >= 80000 && number <= 89999:
					return "CNY", nil
				}
			}
		}
		return "", err
	}
	if quote.Data == nil || quote.Data.Code != code || quote.Data.Market != "HK" {
		return "", result.ResponseError("Eastmoney Hong Kong counter identity does not match request", httpx.Parse)
	}
	currency := quote.Data.Currency
	if currency != "HKD" && currency != "CNY" && currency != "USD" {
		return "", result.ResponseError("Eastmoney Hong Kong counter currency is unavailable", httpx.Parse)
	}
	return currency, nil
}

func (c *Client) Fetch(ctx context.Context, request feed.Request) (feed.Result, error) {
	var result feed.Result
	req, err := request.Window(c.options.Clock())
	if err != nil {
		return result, err
	}
	result.Basis = req.Basis
	result.Metadata, err = c.lookup(ctx, req, &result)
	if err != nil {
		return result, err
	}
	priceErr := c.bars(ctx, req, &result)
	if req.AssetType == "index" {
		result.ActionsComplete, result.SplitChainComplete = true, true
		return result, priceErr
	}
	code := strings.SplitN(result.Metadata.Symbol, ".", 2)[1]
	if req.Market == "CN" {
		bonus := c.actions(ctx, req, &result, code, "RPT_SHAREBONUS_DET", splitCoverage|cashCoverage, mainlandBonus)
		rights := c.actions(ctx, req, &result, code, "RPT_IPO_ALLOTMENT", rightsCoverage, mainlandRights)
		result.SplitsComplete, result.DividendsComplete = bonus.window.has(splitCoverage), bonus.window.has(cashCoverage)
		result.SplitChainComplete = bonus.throughBasis.has(splitCoverage)
		result.RightsComplete = rights.window.has(rightsCoverage)
	} else {
		payout := c.actions(ctx, req, &result, code, "RPT_HKF10_MAIN_DIVBASIC", cashCoverage, parseHongKongPayout)
		result.DividendsComplete = payout.window.has(cashCoverage)
		result.Gap("splits", req.Start, req.Basis, "Eastmoney Hong Kong dividend table does not cover all splits or rights")
	}
	result.ActionsComplete = result.SplitsComplete && result.DividendsComplete && result.RightsComplete
	return result, priceErr
}

func (c *Client) get(ctx context.Context, result *feed.Result, address string, params url.Values, dst any) error {
	body, err := c.http.GetJSON(ctx, result, address, params, marketHeaders, nil)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return result.ResponseError("invalid Eastmoney response fields", httpx.Parse)
	}
	return nil
}

func (c *Client) bars(ctx context.Context, req feed.Request, result *feed.Result) error {
	var answer struct {
		RC   *int
		Data *struct {
			Code   string
			Market *int
			Klines []string
		}
	}
	const compactDate = "20060102"
	secid := result.Metadata.Symbol
	params := url.Values{
		"secid": {secid}, "klt": {"101"}, "fqt": {"0"}, "lmt": {strconv.Itoa(rowLimit)},
		"fields1": {"f1,f2,f3,f4,f5,f6"}, "fields2": {"f51,f52,f53,f54,f55,f56,f57"},
		"beg": {req.Start.Format(compactDate)}, "end": {req.End.Format(compactDate)},
	}
	if err := c.get(ctx, result, chartURL, params, &answer); err != nil {
		return err
	}
	if answer.RC == nil || *answer.RC != 0 || answer.Data == nil || answer.Data.Market == nil || answer.Data.Klines == nil {
		return result.ResponseError("invalid Eastmoney daily price response", httpx.Parse)
	}
	if strconv.Itoa(*answer.Data.Market)+"."+answer.Data.Code != secid {
		return result.ResponseError("Eastmoney quote identity does not match request", httpx.Parse)
	}
	if len(answer.Data.Klines) == 0 {
		return result.ResponseError("Eastmoney returned no raw daily prices", httpx.Empty)
	}
	result.BarsComplete = len(answer.Data.Klines) < rowLimit
	if !result.BarsComplete {
		result.Gap("bars", req.Start, req.End, "Eastmoney reached the daily quote row limit")
	}
	unit := feed.Shares
	if req.Market == "CN" {
		unit = feed.Lots
	}
	var prior time.Time
	for _, row := range answer.Data.Klines {
		fields := strings.Split(row, ",")
		day := feed.DateField(fields[0])
		if len(fields) < 7 || day.IsZero() || !day.After(prior) || !feed.InWindow(day, req.Start, req.End) {
			result.BarsComplete = false
			return result.ResponseError("invalid Eastmoney quote row or date sequence", httpx.Parse)
		}
		prior = day
		bar := feed.Bar{Date: day, Open: feed.Decimal(fields[1]), Close: feed.Decimal(fields[2]), High: feed.Decimal(fields[3]),
			Low: feed.Decimal(fields[4]), Volume: feed.Decimal(fields[5]), Turnover: feed.Decimal(fields[6]),
			VolumeUnit: unit, TurnoverUnit: feed.CurrencyUnits, Currency: result.Metadata.Currency, PriceBasis: feed.Raw}
		if !bar.HasPrices() {
			result.BarsComplete = false
			result.Gap("bars", day, day, "Eastmoney quote OHLC is incomplete")
			continue
		}
		result.Bars = append(result.Bars, bar)
	}
	if len(result.Bars) == 0 {
		return result.ResponseError("Eastmoney returned no usable raw daily prices", httpx.Empty)
	}
	return nil
}

type actionRow struct {
	NOTICE_DATE, FINANCE_CODE                                                                                                string
	SECURITY_CODE, SECUCODE, EX_DIVIDEND_DATE, ASSIGN_PROGRESS, IMPL_PLAN_PROFILE, PLAN_EXPLAIN, IS_BFP, CORRECODE_NAME_ABBR string
	BONUS_RATIO, IT_RATIO, BONUS_IT_RATIO, PRETAX_BONUS_RMB, PLACING_RATIO, ISSUE_PRICE                                      *decimal.Decimal
}

type actionCoverage uint8

const (
	splitCoverage actionCoverage = 1 << iota
	cashCoverage
	rightsCoverage
)

func (c actionCoverage) has(category actionCoverage) bool { return c&category == category }

type actionProof struct{ window, throughBasis actionCoverage }
type actionParser func(actionRow, feed.Action, string) (feed.Action, actionCoverage)

func (c *Client) actions(ctx context.Context, req feed.Request, result *feed.Result, code, table string, expected actionCoverage, parse actionParser) actionProof {
	const pageSize, pageLimit = 100, 100
	// Fetch the instrument's entire small action table. The Hong Kong report uses slash dates and rejects
	// the date predicate accepted by mainland reports. Client-side date filtering also keeps tail evidence.
	params := url.Values{"reportName": {table}, "columns": {"ALL"}, "filter": {fmt.Sprintf(`(SECURITY_CODE="%s")`, code)},
		"pageSize": {strconv.Itoa(pageSize)}, "sortColumns": {"EX_DIVIDEND_DATE,NOTICE_DATE"}, "sortTypes": {"-1,-1"}}
	if table == "RPT_IPO_ALLOTMENT" {
		params.Set("sortColumns", "EX_DIVIDEND_DATE,FINANCE_CODE")
	}
	seen := make(map[actionRowKey]bool)
	wantPages, wantCount, received := 1, -1, 0
	complete := true
	proof := actionProof{window: expected, throughBasis: expected}
	for page := 1; page <= wantPages && page <= pageLimit; page++ {
		var answer struct {
			Success bool
			Code    int
			Result  *struct {
				Count, Pages *int
				Data         []actionRow
			}
		}
		params.Set("pageNumber", strconv.Itoa(page))
		if err := c.get(ctx, result, actionURL, params, &answer); err != nil {
			complete = false
			break
		}
		// This code is the provider's explicit empty selection for an existing report.
		if page == 1 && !answer.Success && answer.Code == 9201 && answer.Result == nil {
			return proof
		}
		batch := answer.Result
		if !answer.Success || batch == nil || batch.Pages == nil || batch.Count == nil || *batch.Pages < 0 || *batch.Count < 0 {
			_ = result.ResponseError("Eastmoney action report is unavailable", httpx.Parse)
			complete = false
			break
		}
		if page == 1 {
			wantPages, wantCount = *batch.Pages, *batch.Count
		}
		if *batch.Pages != wantPages || *batch.Count != wantCount || len(batch.Data) == 0 && wantCount > 0 {
			complete = false
			break
		}
		received += len(batch.Data)
		for _, row := range batch.Data {
			key := actionKey(row)
			if seen[key] || !actionIdentity(row, result.Metadata, code) {
				complete = false
				continue
			}
			seen[key] = true
			if explicitNoAction(row, expected) {
				continue
			}
			day := feed.DateField(row.EX_DIVIDEND_DATE)
			if day.IsZero() {
				proof = actionProof{}
				continue
			}
			if !feed.InWindow(day, req.Start, req.Basis) {
				continue
			}
			action, known := parse(row, feed.Action{Date: day, PriceBasis: feed.Raw}, result.Metadata.Currency)
			proof.throughBasis &= known
			if !day.After(req.End) {
				proof.window &= known
			}
			if action.CashDividend != nil || action.SplitFactor != nil || action.RightsRatio != nil {
				result.AddAction(req, action)
			}
		}
	}
	if !complete || wantPages > pageLimit || received != wantCount || wantPages == 0 && wantCount != 0 {
		proof = actionProof{}
	}
	if proof.window != expected {
		result.Gap("actions", req.Start, req.End, "Eastmoney "+table+" did not establish complete action coverage")
	}
	if proof.throughBasis != expected && req.End.Before(req.Basis) {
		result.Gap("tail_actions", req.End.AddDate(0, 0, 1), req.Basis, "Eastmoney "+table+" did not establish action coverage through basis")
	}
	return proof
}

func explicitNoAction(row actionRow, categories actionCoverage) bool {
	if categories == cashCoverage {
		return row.IS_BFP == "1"
	}
	if categories != splitCoverage|cashCoverage {
		return false
	}
	switch strings.TrimSpace(row.ASSIGN_PROGRESS) {
	case "不分配", "不分配不转增", "取消分配", "终止实施":
		for _, value := range []*decimal.Decimal{row.PRETAX_BONUS_RMB, row.BONUS_IT_RATIO, row.BONUS_RATIO, row.IT_RATIO} {
			if value != nil && !value.IsZero() {
				return false
			}
		}
		return !cashInPlan.MatchString(row.IMPL_PLAN_PROFILE) && !sharesInPlan.MatchString(row.IMPL_PLAN_PROFILE)
	}
	return false
}

func actionIdentity(row actionRow, metadata feed.Metadata, code string) bool {
	if row.SECURITY_CODE != "" && row.SECURITY_CODE != code {
		return false
	}
	suffix := map[string]string{"SSE": "SH", "SZSE": "SZ", "BSE": "BJ", "HKEX": "HK"}[metadata.Exchange]
	if row.SECUCODE == "" {
		return row.SECURITY_CODE == code
	}
	return row.SECUCODE == code+"."+suffix
}

type actionRowKey struct{ code, ex, note, notice string }

func actionKey(row actionRow) actionRowKey {
	return actionRowKey{row.SECUCODE, row.EX_DIVIDEND_DATE, row.IMPL_PLAN_PROFILE + row.PLAN_EXPLAIN + row.CORRECODE_NAME_ABBR,
		row.NOTICE_DATE + "|" + row.FINANCE_CODE + "|" + row.ASSIGN_PROGRESS + row.IS_BFP}
}

var (
	cashInPlan   = regexp.MustCompile(`派\s*([0-9]+(?:\.[0-9]+)?)\s*元`)
	sharesInPlan = regexp.MustCompile(`(?:送|转增|轉增|转|轉)\s*([0-9]+(?:\.[0-9]+)?)\s*股`)
)

func mainlandBonus(row actionRow, action feed.Action, currency string) (feed.Action, actionCoverage) {
	action.RawNote = row.IMPL_PLAN_PROFILE
	note := strings.TrimSpace(action.RawNote)
	var known actionCoverage
	cash := row.PRETAX_BONUS_RMB
	statedCash := planAmount(note, cashInPlan)
	statedShares := planAmount(note, sharesInPlan)
	if categoryKnown(cash, statedCash, statedShares, strings.Contains(note, "派")) {
		known |= cashCoverage
		if cash != nil && cash.IsPositive() {
			action.CashDividend, action.DividendCurrency = perShare(cash), currency
		}
	}
	extra, consistent := declaredShareIncrease(row)
	if consistent && categoryKnown(extra, statedShares, statedCash, strings.ContainsAny(note, "送转轉")) {
		known |= splitCoverage
		if extra != nil && extra.IsPositive() {
			factor := decimal.NewFromInt(1).Add(*perShare(extra))
			action.SplitFactor = &factor
		}
	}
	return action, known
}

func declaredShareIncrease(row actionRow) (*decimal.Decimal, bool) {
	var components *decimal.Decimal
	for _, part := range []*decimal.Decimal{row.BONUS_RATIO, row.IT_RATIO} {
		if part == nil {
			continue
		}
		if part.IsNegative() {
			return nil, false
		}
		sum := *part
		if components != nil {
			sum = sum.Add(*components)
		}
		components = &sum
	}
	if row.BONUS_IT_RATIO == nil {
		return components, true
	}
	if components != nil && row.BONUS_IT_RATIO.LessThan(*components) {
		return nil, false
	}
	if row.BONUS_RATIO != nil && row.IT_RATIO != nil && !row.BONUS_IT_RATIO.Equal(*components) {
		return nil, false
	}
	return row.BONUS_IT_RATIO, true
}

// Eastmoney's implemented plan describes both categories per ten pre-event shares.
// A numeric clause for the other category establishes a zero only when this category is absent from the plan.
func categoryKnown(structured, stated, other *decimal.Decimal, mentioned bool) bool {
	if structured == nil {
		return !mentioned && stated == nil && other != nil
	}
	if structured.IsNegative() {
		return false
	}
	if stated != nil {
		return structured.Equal(*stated)
	}
	return !mentioned || structured.IsPositive()
}

func planAmount(note string, pattern *regexp.Regexp) *decimal.Decimal {
	matches := pattern.FindAllStringSubmatch(note, -1)
	if len(matches) == 0 {
		return nil
	}
	sum := decimal.Zero
	for _, match := range matches {
		sum = sum.Add(*feed.Decimal(match[1]))
	}
	return &sum
}

func mainlandRights(row actionRow, action feed.Action, currency string) (feed.Action, actionCoverage) {
	if row.PLACING_RATIO == nil || row.ISSUE_PRICE == nil || !row.PLACING_RATIO.IsPositive() || !row.ISSUE_PRICE.IsPositive() {
		return action, 0
	}
	action.RightsRatio, action.RightsPrice, action.RightsCurrency = perShare(row.PLACING_RATIO), row.ISSUE_PRICE, currency
	action.RawNote = row.CORRECODE_NAME_ABBR
	return action, rightsCoverage
}

func parseHongKongPayout(row actionRow, action feed.Action, currency string) (feed.Action, actionCoverage) {
	payout, _ := hongKongPayout(row, action, currency)
	if payout.CashDividend != nil {
		return payout, cashCoverage
	}
	return payout, 0
}

func perShare(value *decimal.Decimal) *decimal.Decimal {
	amount := value.Shift(-1)
	return &amount
}

const currencies = `港元|港币|人民幣|人民币|美元|HKD|CNY|RMB|USD`
const amount = `[0-9]+(?:\.[0-9]+)?`

var (
	currencyFirst = regexp.MustCompile(`(?i)(` + currencies + `)\s*(` + amount + `)`)
	amountFirst   = regexp.MustCompile(`(?i)(` + amount + `)\s*(` + currencies + `)`)
	hkSplit       = regexp.MustCompile(`([0-9]+)股[拆合併并]+(?:細|细)?(?:為|为|成)?([0-9]+)股`)
	hkEstimate    = regexp.MustCompile(`^\s*(?:元)?\s*[(（]\s*[计計]算值`)
)

func hongKongPayout(row actionRow, action feed.Action, counterCurrency string) (feed.Action, bool) {
	action.RawNote = row.PLAN_EXPLAIN
	if row.IS_BFP == "1" {
		return action, true
	}
	// A cash amount in the trading counter's currency takes precedence over the declared currency.
	currencies := map[string]string{"港元": "HKD", "港币": "HKD", "人民幣": "CNY", "人民币": "CNY", "RMB": "CNY", "美元": "USD"}
	consider := func(currency, value string) {
		currency = strings.ToUpper(currency)
		if alias := currencies[currency]; alias != "" {
			currency = alias
		}
		if action.CashDividend == nil || currency == counterCurrency && action.DividendCurrency != counterCurrency {
			action.CashDividend, action.DividendCurrency = feed.Decimal(value), currency
		}
	}
	note := row.PLAN_EXPLAIN
	for _, match := range currencyFirst.FindAllStringSubmatchIndex(note, -1) {
		if !hkEstimate.MatchString(note[match[1]:]) {
			consider(note[match[2]:match[3]], note[match[4]:match[5]])
		}
	}
	for _, match := range amountFirst.FindAllStringSubmatchIndex(note, -1) {
		if !hkEstimate.MatchString(note[match[1]:]) {
			consider(note[match[4]:match[5]], note[match[2]:match[3]])
		}
	}
	if split := hkSplit.FindStringSubmatch(row.PLAN_EXPLAIN); split != nil {
		old, next := feed.Decimal(split[1]), feed.Decimal(split[2])
		if old.IsPositive() && next.IsPositive() {
			factor := next.DivRound(*old, 16)
			action.SplitFactor = &factor
		}
	}
	return action, action.CashDividend != nil || action.SplitFactor != nil
}
