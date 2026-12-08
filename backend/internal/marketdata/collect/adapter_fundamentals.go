package collect

// SEC company facts as version-preserving observation rows (data/fundamentals.py, data/research_rows.py).

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/identity"
	"github.com/boreasward/Bearing/backend/internal/domain/pyjson"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/sec"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/marketdata/repository"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

// concepts are the us-gaap tags of each metric, in Python's order. Separate attribution and investment scopes are
// intentional, not interchangeable aliases.
var concepts = []struct {
	metric string
	tags   []string
}{
	{"revenue", []string{"RevenueFromContractWithCustomerExcludingAssessedTax", "Revenues", "SalesRevenueNet",
		"SalesRevenueGoodsNet"}},
	{"gross_profit", []string{"GrossProfit"}},
	{"cost_of_revenue", []string{"CostOfRevenue", "CostOfGoodsAndServicesSold", "CostOfGoodsSold"}},
	{"operating_income", []string{"OperatingIncomeLoss"}},
	{"net_income", []string{"NetIncomeLoss"}},
	{"consolidated_net_income", []string{"ProfitLoss"}},
	{"common_net_income", []string{"NetIncomeLossAvailableToCommonStockholdersBasic"}},
	{"eps_diluted", []string{"EarningsPerShareDiluted"}},
	{"cfo", []string{"NetCashProvidedByUsedInOperatingActivities"}},
	{"cash_capex", []string{"PaymentsToAcquirePropertyPlantAndEquipment"}},
	{"broad_capex", []string{"PaymentsToAcquireProductiveAssets"}},
	{"sbc", []string{"ShareBasedCompensation"}},
	{"cash", []string{"CashAndCashEquivalentsAtCarryingValue"}},
	{"investments", []string{"ShortTermInvestments"}},
	{"long_term_debt_total", []string{"LongTermDebt"}},
	{"long_term_debt", []string{"LongTermDebtNoncurrent"}},
	{"debt_with_leases_noncurrent", []string{"LongTermDebtAndCapitalLeaseObligations",
		"LongTermDebtAndFinanceLeaseObligationsNoncurrent"}},
	{"debt_with_leases_current", []string{"DebtCurrent"}},
	{"long_term_debt_with_leases_total", []string{"LongTermDebtAndFinanceLeaseObligationsIncludingCurrentMaturities"}},
	{"short_term_debt", []string{"LongTermDebtCurrent"}},
	{"short_term_borrowings", []string{"ShortTermBorrowings"}},
	{"receivables", []string{"AccountsReceivableNetCurrent"}},
	{"inventory", []string{"InventoryNet"}},
	{"shares", []string{"CommonStockSharesOutstanding"}},
	{"weighted_shares", []string{"WeightedAverageNumberOfDilutedSharesOutstanding"}},
	{"repurchases", []string{"PaymentsForRepurchaseOfCommonStock"}},
}

var (
	currency  = regexp.MustCompile(`^[A-Z]{3}$`)
	perShare  = regexp.MustCompile(`^[A-Z]{3}/shares$`)
	accession = regexp.MustCompile(`^\d{10}-\d{2}-\d{6}$`)
)

var idFields = []string{"metric", "value", "unit", "basis", "start", "end", "accession", "filed", "concept",
	"source_locator", "source_hash"}

var economicFields = []string{"metric", "value", "unit", "basis", "start", "end", "period_kind", "form", "accession",
	"filed", "concept"}

var naturalFields = []string{"metric", "unit", "basis", "start", "end", "accession", "concept"}

func sha(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func finite(value any) (json.Number, bool) {
	number, ok := value.(json.Number)
	if !ok {
		return "", false
	}
	if strings.ContainsAny(number.String(), ".eE") {
		if _, err := strconv.ParseFloat(number.String(), 64); err != nil {
			return "", false // overflows to infinity
		}
	}
	return number, true
}

// finiteJSON is the payload with numbers that overflow written as null.
func finiteJSON(value any) any {
	switch v := value.(type) {
	case json.Number:
		if _, ok := finite(v); !ok {
			return nil
		}
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			out[key] = finiteJSON(item)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = finiteJSON(item)
		}
		return out
	}
	return value
}

func isoDate(value any) (string, bool) {
	text, ok := value.(string)
	if !ok {
		return "", false
	}
	day, err := time.Parse(time.DateOnly, text)
	return day.Format(time.DateOnly), err == nil
}

type fact struct {
	row                         map[string]any
	end, metric, start, filedOn string
	id                          string
}

func pick(row map[string]any, fields []string) []any {
	out := make([]any, len(fields))
	for i, field := range fields {
		out[i] = row[field]
	}
	return out
}

// errStructure is what the host says when normalize_companyfacts raises: the whole company fails, nothing is stored.
var errStructure = errors.New("SEC company facts structure invalid")

// recordsOf is what `facts.get(tag, {}).get('units', {}).items()` walks.
func recordsOf(gaap map[string]any, tag string) (map[string]any, error) {
	found, present := gaap[tag]
	if !present {
		return nil, nil
	}
	entry, ok := found.(map[string]any)
	if !ok {
		return nil, errStructure
	}
	listed, present := entry["units"]
	if !present {
		return nil, nil
	}
	units, ok := listed.(map[string]any)
	if !ok {
		return nil, errStructure
	}
	return units, nil
}

// enumerated is `enumerate(records)` followed by `raw.get`: only a list of objects survives it, and an empty object or
// string gives nothing to look at.
func enumerated(records any) ([]any, error) {
	switch v := records.(type) {
	case []any:
		return v, nil
	case map[string]any:
		if len(v) == 0 {
			return nil, nil
		}
	case string:
		if v == "" {
			return nil, nil
		}
	}
	return nil, errStructure
}

// truthy is Python's truth of a decoded JSON value.
func truthy(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != ""
	case json.Number:
		f, err := strconv.ParseFloat(v.String(), 64)
		return err != nil || f != 0
	case []any:
		return len(v) > 0
	case map[string]any:
		return len(v) > 0
	}
	return true
}

// normalizeFacts is normalize_companyfacts followed by the host's source hash.
func normalizeFacts(facts sec.Facts, ticker string) ([]map[string]any, error) {
	forms := []string{"10-Q", "10-K", "8-K"}
	if ticker == "TSLA" {
		forms = []string{"10-Q", "8-K"}
	}
	// The order of ties follows ids bound to the canonical payload, before the response's own hash replaces it.
	canonical, err := pyjson.Compact(finiteJSON(facts.Payload))
	if err != nil {
		return nil, err
	}
	payloadHash := sha(canonical)
	all, _ := facts.Payload["facts"].(map[string]any)
	gaap, _ := all["us-gaap"].(map[string]any)
	var rows []fact
	for _, concept := range concepts {
		for _, tag := range concept.tags {
			units, err := recordsOf(gaap, tag)
			if err != nil {
				return nil, err
			}
			for unit, listed := range units {
				var valid bool
				switch concept.metric {
				case "shares", "weighted_shares":
					valid = unit == "shares"
				case "eps_diluted":
					valid = perShare.MatchString(unit)
				default:
					valid = currency.MatchString(unit)
				}
				if !valid {
					continue
				}
				records, err := enumerated(listed)
				if err != nil {
					return nil, err
				}
				for index, item := range records {
					raw, ok := item.(map[string]any)
					if !ok {
						return nil, errStructure
					}
					value, numbered := finite(raw["val"])
					if !numbered {
						continue
					}
					switch raw["form"].(type) {
					case []any, map[string]any: // unhashable: "in forms" raises
						return nil, errStructure
					}
					form, _ := raw["form"].(string)
					if !slices.Contains(forms, form) {
						continue
					}
					end, okEnd := isoDate(raw["end"])
					filed, okFiled := isoDate(raw["filed"])
					var start any
					startText, okStart := "", true
					if truthy(raw["start"]) {
						startText, okStart = isoDate(raw["start"])
						start = startText
					}
					if !okEnd || !okFiled || !okStart {
						continue
					}
					found, present := raw["accn"]
					number, isText := found.(string)
					if present && !isText { // re.fullmatch of anything else raises
						return nil, errStructure
					}
					if !accession.MatchString(number) || startText > end {
						continue
					}
					basis := "us-gaap:consolidated"
					switch concept.metric {
					case "net_income":
						basis = "us-gaap:parent"
					case "common_net_income":
						basis = "us-gaap:common"
					case "eps_diluted", "weighted_shares", "shares":
						basis = "us-gaap:reported_share_basis_unverified"
					}
					kind := "instant"
					if startText != "" {
						kind = "duration"
					}
					escaped := strings.ReplaceAll(strings.ReplaceAll(unit, "~", "~0"), "/", "~1")
					row := map[string]any{"metric": concept.metric, "value": value, "unit": unit, "basis": basis,
						"start": start, "end": end, "period_kind": kind, "form": form, "accession": number,
						"filed": filed, "source_url": fmt.Sprintf("https://www.sec.gov/Archives/edgar/data/%d/%s/%s-index.html",
							facts.CIK, strings.ReplaceAll(number, "-", ""), number),
						"concept": tag, "source_locator": fmt.Sprintf("/facts/us-gaap/%s/units/%s/%d", tag, escaped, index),
						"source_hash": payloadHash, "fiscal_year_reported": raw["fy"],
						"fiscal_period_reported": raw["fp"], "frame": raw["frame"]}
					identified := map[string]any{}
					for _, field := range idFields {
						identified[field] = row[field]
					}
					text, err := pyjson.Compact(identified)
					if err != nil {
						return nil, err
					}
					row["source_hash"] = facts.Hash
					rows = append(rows, fact{row: row, end: end, metric: concept.metric, start: startText, filedOn: filed,
						id: sha(text)})
				}
			}
		}
	}
	slices.SortFunc(rows, func(a, b fact) int {
		for _, pair := range [][2]string{{a.end, b.end}, {a.metric, b.metric}, {a.start, b.start}, {a.filedOn, b.filedOn}} {
			if c := strings.Compare(pair[0], pair[1]); c != 0 {
				return c
			}
		}
		return strings.Compare(a.id, b.id)
	})
	out := make([]map[string]any, len(rows))
	for i, r := range rows {
		out[i] = r.row
	}
	return out, nil
}

// financialRows groups the facts of one (metric, unit, basis, period, accession, concept): two economic values for one
// of them are kept as a conflict with no value.
func financialRows(facts sec.Facts, ticker string) ([]model.Observation, error) {
	observations, err := normalizeFacts(facts, ticker)
	if err != nil {
		return nil, err
	}
	type group struct {
		order []string
		byKey map[string]map[string]any
	}
	groups := map[string]*group{}
	var keys []string
	for _, row := range observations {
		row["snapshot_path"] = facts.SnapshotPath
		key, err := pyjson.Compact(pick(row, naturalFields))
		if err != nil {
			return nil, err
		}
		fingerprint, err := pyjson.Dumps(pick(row, economicFields))
		if err != nil {
			return nil, err
		}
		g := groups[key]
		if g == nil {
			g = &group{byKey: map[string]map[string]any{}}
			groups[key] = g
			keys = append(keys, key)
		}
		if _, seen := g.byKey[fingerprint]; !seen {
			g.byKey[fingerprint] = row
			g.order = append(g.order, fingerprint)
		}
	}
	rows := make([]model.Observation, 0, len(keys))
	for _, key := range keys {
		g := groups[key]
		slices.Sort(g.order)
		first := g.byKey[g.order[0]]
		body := first
		latest := ""
		candidates := []any{}
		for _, fingerprint := range g.order {
			candidate := g.byKey[fingerprint]
			candidates = append(candidates, candidate)
			filed, _ := candidate["filed"].(string)
			latest = max(latest, filed)
		}
		if len(g.order) > 1 {
			body = map[string]any{}
			for field, value := range first {
				body[field] = value
			}
			body["value"], body["source_locator"], body["conflicts"] = nil, nil, candidates
		}
		url, _ := first["source_url"].(string)
		hash, _ := first["source_hash"].(string)
		rows = append(rows, model.Observation{NaturalKey: key, Payload: body, DisclosedAt: latest, SourceURL: &url,
			SourceHash: &hash})
	}
	return rows, nil
}

func fetchFundamentals(ds Datasources) func(context.Context, Request) (Output, error) {
	return func(ctx context.Context, r Request) (Output, error) {
		var trace sec.Trace
		rows, err := func() ([]model.Observation, error) {
			id, err := identity.StockID(r.Target)
			if err != nil {
				return nil, &httpx.Error{Message: err.Error(), Kind: httpx.Parse}
			}
			ticker := strings.TrimPrefix(id, "US:stock:")
			facts, err := ds.SEC.CompanyFacts(ctx, &trace, ticker)
			if err != nil {
				return nil, err
			}
			return financialRows(facts, ticker)
		}()
		return secOutcome(&trace, rows, err)
	}
}

func storeFundamentals(tx *gorm.DB, target, _ string, rows any, now time.Time) (Receipt, error) {
	observations, ok := rows.([]model.Observation)
	if !ok {
		return Receipt{}, fmt.Errorf("fundamentals: unexpected rows %T", rows)
	}
	return storeObservations(tx, target, "financials", observations, now)
}

func storeObservations(tx *gorm.DB, target, dataset string, rows []model.Observation, now time.Time) (Receipt, error) {
	id, err := identity.StockID(target)
	if err != nil {
		return Receipt{}, err
	}
	counts, err := repository.StoreObservationRows(tx, id, dataset, rows, now)
	if err != nil {
		return Receipt{}, err
	}
	return observationReceipt(counts), nil
}

func observationReceipt(counts model.ObservationCounts) Receipt {
	out := Receipt{Inserted: counts.Inserted, Existing: counts.Existing}
	if counts.Latest != nil {
		out.Latest = latestMoment([]time.Time{*counts.Latest})
	}
	return out
}
