package indicators

// fiscal.py: conservative fiscal-period calculations; unknown inputs stay unknown, with provenance.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// concepts is data.fundamentals.CONCEPTS' keys, in order (warnings are listed in this order).
var concepts = []string{"revenue", "gross_profit", "cost_of_revenue", "operating_income", "net_income",
	"consolidated_net_income", "common_net_income", "eps_diluted", "cfo", "cash_capex", "broad_capex", "sbc", "cash",
	"investments", "debt", "long_term_debt_total", "long_term_debt", "debt_with_leases_noncurrent",
	"debt_with_leases_current", "long_term_debt_with_leases_total", "short_term_debt", "short_term_borrowings",
	"receivables", "inventory", "shares", "weighted_shares", "repurchases"}

var instant = map[string]bool{"cash": true, "investments": true, "debt": true, "long_term_debt": true,
	"short_term_debt": true, "short_term_borrowings": true, "receivables": true, "inventory": true, "shares": true,
	"long_term_debt_total": true, "debt_with_leases_noncurrent": true, "debt_with_leases_current": true,
	"long_term_debt_with_leases_total": true}

func nonAdditive(name string) bool {
	return instant[name] || name == "eps_diluted" || name == "weighted_shares"
}

// Number is a JSON number as Python holds it: an int stays an int until a float or a division touches it.
type Number struct {
	F     float64
	Int   bool
	Valid bool
}

// Text is Python's str() of the number.
func (n Number) Text() string {
	if n.Int {
		return strconv.FormatFloat(n.F, 'f', 0, 64)
	}
	return FloatText(n.F)
}

func (n Number) MarshalJSON() ([]byte, error) {
	if !n.Valid {
		return []byte("null"), nil
	}
	return []byte(n.Text()), nil
}

// UnmarshalJSON leaves the number invalid for anything that is not a number, as finite() does.
func (n *Number) UnmarshalJSON(data []byte) error {
	*n = Number{}
	if len(data) == 0 || (data[0] != '-' && (data[0] < '0' || data[0] > '9')) {
		return nil
	}
	f, err := strconv.ParseFloat(string(data), 64)
	if err != nil {
		return nil // too large for a float: not finite
	}
	*n = Number{F: f, Int: !bytes.ContainsAny(data, ".eE"), Valid: true}
	return nil
}

func (n Number) finite() bool { return n.Valid && !math.IsNaN(n.F) && !math.IsInf(n.F, 0) }

func integer(v float64) Number { return Number{F: v, Int: true, Valid: true} }

func float(v float64) Number { return Number{F: v, Valid: true} }

func plus(a, b Number) Number { return Number{F: a.F + b.F, Int: a.Int && b.Int, Valid: true} }

func minus(a, b Number) Number { return Number{F: a.F - b.F, Int: a.Int && b.Int, Valid: true} }

// Observation is one reported fact (normalize_companyfacts' row).
type Observation struct {
	ID            string  `json:"id"`
	Metric        string  `json:"metric"`
	Value         Number  `json:"value"`
	Unit          *string `json:"unit"`
	Basis         *string `json:"basis"`
	Start         *string `json:"start"`
	End           *string `json:"end"`
	Accession     *string `json:"accession"`
	Filed         *string `json:"filed"`
	Concept       *string `json:"concept"`
	SourceURL     *string `json:"source_url"`
	SourceLocator *string `json:"source_locator"`
	SourceHash    *string `json:"source_hash"`
}

// Source says where a number came from.
type Source map[string]*string

// Metric is a derived value with its evidence.
type Metric struct {
	Value         *Number  `json:"value"`
	Unit          *string  `json:"unit"`
	Basis         *string  `json:"basis"`
	Method        string   `json:"method"`
	InputIDs      []string `json:"input_ids"`
	Sources       []Source `json:"sources"`
	MissingReason *string  `json:"missing_reason"`
}

// Quarter is one element of financial_series.
type Quarter struct {
	Period   string            `json:"period"`
	Start    string            `json:"start"`
	End      string            `json:"end"`
	Days     int               `json:"days"`
	Metrics  map[string]Metric `json:"metrics"`
	TTM      map[string]Metric `json:"ttm"`
	Warnings []string          `json:"warnings"`
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func ptr(s string) *string { return &s }

func same(a, b *string) bool { return (a == nil) == (b == nil) && deref(a) == deref(b) }

// quoted is json.dumps(s, ensure_ascii=False); a nil pointer is null.
func quoted(s *string) string {
	if s == nil {
		return "null"
	}
	var out strings.Builder
	out.WriteByte('"')
	for _, r := range *s {
		switch r {
		case '"':
			out.WriteString(`\"`)
		case '\\':
			out.WriteString(`\\`)
		case '\n':
			out.WriteString(`\n`)
		case '\r':
			out.WriteString(`\r`)
		case '\t':
			out.WriteString(`\t`)
		case '\b':
			out.WriteString(`\b`)
		case '\f':
			out.WriteString(`\f`)
		default:
			if r < 0x20 {
				fmt.Fprintf(&out, `\u%04x`, r)
			} else {
				out.WriteRune(r)
			}
		}
	}
	out.WriteByte('"')
	return out.String()
}

// canonicalHash hashes an object whose values are already JSON text, as canonical_hash does.
func canonicalHash(values map[string]string) string {
	var parts []string
	for _, key := range slices.Sorted(maps.Keys(values)) {
		parts = append(parts, quoted(&key)+":"+values[key])
	}
	sum := sha256.Sum256([]byte("{" + strings.Join(parts, ",") + "}"))
	return hex.EncodeToString(sum[:])
}

func (o Observation) id() string {
	if o.ID != "" {
		return o.ID
	}
	value := "null"
	if o.Value.Valid {
		value = o.Value.Text()
	}
	return canonicalHash(map[string]string{"metric": quoted(&o.Metric), "value": value, "unit": quoted(o.Unit),
		"basis": quoted(o.Basis), "start": quoted(o.Start), "end": quoted(o.End), "accession": quoted(o.Accession),
		"filed": quoted(o.Filed), "concept": quoted(o.Concept), "source_locator": quoted(o.SourceLocator),
		"source_hash": quoted(o.SourceHash)})
}

// evidence is what a metric is built from: reported facts, other metrics or price bars.
type evidence interface{ evidence() ([]string, []Source) }

func (o Observation) evidence() ([]string, []Source) {
	return []string{o.id()}, []Source{{"source_url": o.SourceURL, "source_locator": o.SourceLocator,
		"source_hash": o.SourceHash, "concept": o.Concept, "accession": o.Accession, "filed": o.Filed,
		"start": o.Start, "end": o.End}}
}

func (m Metric) evidence() ([]string, []Source) { return m.InputIDs, m.Sources }

func facts(rows []Observation) []evidence {
	out := make([]evidence, len(rows))
	for i, r := range rows {
		out[i] = r
	}
	return out
}

type spec struct {
	value  *Number
	unit   *string
	basis  *string
	method string
	reason string
}

// metric is fiscal.metric: de-duplicated evidence, and a reason whenever there is no value.
func metric(s spec, inputs ...evidence) Metric {
	if s.method == "" {
		s.method = "unavailable"
	}
	out := Metric{Unit: s.unit, Basis: s.basis, Method: s.method, InputIDs: []string{}, Sources: []Source{}}
	if s.value != nil && s.value.finite() {
		out.Value = s.value
	}
	seenIDs, seenSources := map[string]bool{}, map[string]bool{}
	for _, input := range inputs {
		ids, sources := input.evidence()
		for _, id := range ids {
			if !seenIDs[id] {
				seenIDs[id] = true
				out.InputIDs = append(out.InputIDs, id)
			}
		}
		for _, source := range sources {
			var key strings.Builder
			for _, k := range slices.Sorted(maps.Keys(source)) {
				key.WriteString(quoted(&k) + ":" + quoted(source[k]) + ",")
			}
			if !seenSources[key.String()] {
				seenSources[key.String()] = true
				out.Sources = append(out.Sources, source)
			}
		}
	}
	if out.Value == nil {
		if s.reason == "" {
			s.reason = "No compatible source observation"
		}
		out.MissingReason = &s.reason
	}
	return out
}

// claim is the part of a fact that two filings must agree on.
func claim(value Number, unit, basis *string) string {
	return FloatText(value.F) + "|" + quoted(unit) + "|" + quoted(basis)
}

func distinct(rows []Observation) int {
	seen := map[string]bool{}
	for _, r := range rows {
		seen[claim(r.Value, r.Unit, r.Basis)] = true
	}
	return len(seen)
}

// selectFact resolves the latest version inside each concept before comparing taxonomy aliases.
func selectFact(rows []Observation) (*Observation, string) {
	if len(rows) == 0 {
		return nil, "No source observation"
	}
	var order []string
	byConcept := map[string][]Observation{}
	for _, r := range rows {
		key := r.Metric
		if r.Concept != nil {
			key = *r.Concept
		}
		if _, ok := byConcept[key]; !ok {
			order = append(order, key)
		}
		byConcept[key] = append(byConcept[key], r)
	}
	var selected []Observation
	for _, key := range order {
		latest := ""
		for _, r := range byConcept[key] {
			latest = max(latest, deref(r.Filed))
		}
		var current []Observation
		for _, r := range byConcept[key] {
			if deref(r.Filed) == latest {
				current = append(current, r)
			}
		}
		if distinct(current) != 1 {
			return nil, "Conflicting facts within the same latest filing date"
		}
		slices.SortStableFunc(current, func(a, b Observation) int {
			if c := strings.Compare(deref(a.Accession), deref(b.Accession)); c != 0 {
				return c
			}
			return strings.Compare(a.id(), b.id())
		})
		selected = append(selected, current[len(current)-1])
	}
	if distinct(selected) != 1 {
		return nil, "Conflicting overlapping taxonomy aliases or units"
	}
	best := selected[0]
	for _, r := range selected[1:] {
		if deref(r.Filed) > deref(best.Filed) {
			best = r
		}
	}
	return &best, ""
}

func direct(rows []Observation) Metric {
	row, reason := selectFact(rows)
	if row == nil {
		return metric(spec{reason: reason}, facts(rows)...)
	}
	return metric(spec{value: &row.Value, unit: row.Unit, basis: row.Basis, method: "reported"}, *row)
}

func where(rows []Observation, keep func(Observation) bool) []Observation {
	var out []Observation
	for _, r := range rows {
		if keep(r) {
			out = append(out, r)
		}
	}
	return out
}

func parseDay(s string) time.Time {
	d, _ := time.Parse(time.DateOnly, s) // rows with unreadable dates are dropped before any arithmetic
	return d
}

func daysFrom(a, b string) int { return int(parseDay(b).Sub(parseDay(a)).Hours() / 24) }

// inclusiveDays is _days: both ends count.
func inclusiveDays(start, end string) int { return daysFrom(start, end) + 1 }

func dayAfter(s string, n int) string { return parseDay(s).AddDate(0, 0, n).Format(time.DateOnly) }

// quarterValue is the amount of one fiscal quarter: reported, or the difference of two cumulative figures.
func quarterValue(rows []Observation, name, start, end string, preferDirect bool) Metric {
	reported := where(rows, func(r Observation) bool { return deref(r.End) == end && r.Start != nil && *r.Start == start })
	if len(reported) > 0 && preferDirect {
		return direct(reported)
	}
	if nonAdditive(name) {
		return metric(spec{reason: "EPS, weighted shares and instant balances cannot be differenced"})
	}
	candidates := where(rows, func(r Observation) bool {
		s := deref(r.Start)
		return deref(r.End) == end && s != "" && s < start && inclusiveDays(s, end) > 120 && inclusiveDays(s, end) <= 380
	})
	latestStart := ""
	for _, r := range candidates {
		latestStart = max(latestStart, deref(r.Start))
	}
	candidates = where(candidates, func(r Observation) bool { return deref(r.Start) == latestStart })
	current, reason := selectFact(candidates)
	if current == nil {
		method := "unavailable"
		if len(candidates) > 0 {
			method = "cumulative_unavailable"
		}
		return metric(spec{method: method, reason: reason}, facts(candidates)...)
	}
	priorEnd := dayAfter(start, -1)
	boundary := where(rows, func(r Observation) bool { return deref(r.End) == priorEnd && same(r.Start, current.Start) })
	prior := where(boundary, func(r Observation) bool { return same(r.Unit, current.Unit) && same(r.Basis, current.Basis) })
	if len(prior) == 0 {
		reason = "Missing preceding cumulative boundary observation"
		if len(boundary) > 0 {
			reason = "Incompatible preceding cumulative unit/basis"
		}
		return metric(spec{method: "cumulative_unavailable", reason: reason},
			append([]evidence{*current}, facts(boundary)...)...)
	}
	var previous *Observation
	values := map[float64]bool{}
	for _, r := range prior {
		values[r.Value.F] = true
	}
	switch sameFiling := where(prior, func(r Observation) bool { return same(r.Accession, current.Accession) }); {
	case len(sameFiling) > 0:
		previous, reason = selectFact(sameFiling)
	case len(values) > 1:
		previous, reason = nil, "Unresolved restatement across cumulative filings"
	default:
		previous, reason = selectFact(prior)
	}
	if previous == nil {
		if reason == "" {
			reason = "Missing compatible preceding cumulative quarter"
		}
		return metric(spec{method: "cumulative_unavailable", reason: reason},
			append([]evidence{*current}, facts(prior)...)...)
	}
	value := minus(current.Value, previous.Value)
	method := "ytd_difference"
	if inclusiveDays(deref(current.Start), end) >= 330 {
		method = "annual_minus_nine_months"
	}
	return metric(spec{value: &value, unit: current.Unit, basis: current.Basis, method: method}, *current, *previous)
}

type combination struct {
	op       func(a, b Number) Number
	method   string
	unit     string
	positive bool
}

// combine is _combine: both inputs present and in the same unit and basis.
func combine(left, right Metric, c combination) Metric {
	if left.Value == nil || right.Value == nil {
		return metric(spec{method: c.method, reason: "Missing compatible calculation input"}, left, right)
	}
	// Earnings attribution may differ for a margin; currency must still agree.
	if !same(left.Unit, right.Unit) || !same(left.Basis, right.Basis) {
		return metric(spec{method: c.method, reason: "Incompatible input units or accounting basis"}, left, right)
	}
	if c.positive && right.Value.F <= 0 {
		return metric(spec{method: c.method, reason: "Nonpositive denominator"}, left, right)
	}
	value := c.op(*left.Value, *right.Value)
	unit := left.Unit
	if c.unit != "" {
		unit = ptr(c.unit)
	}
	return metric(spec{value: &value, unit: unit, basis: left.Basis, method: c.method}, left, right)
}

func ratio(a, b Number) Number { return float(a.F / b.F) }

func growth(a, b Number) Number { return float(a.F/b.F - 1) }

// derived fills the metrics computed from others.
func derived(m map[string]Metric) {
	if m["gross_profit"].Value == nil {
		m["gross_profit"] = combine(m["revenue"], m["cost_of_revenue"], combination{op: minus, method: "revenue_minus_cost"})
	}
	m["fcf"] = combine(m["cfo"], m["cash_capex"], combination{op: minus, method: "cfo_minus_cash_ppe"})
	for _, d := range [][2]string{{"gross_margin", "gross_profit"}, {"operating_margin", "operating_income"},
		{"fcf_margin", "fcf"}} {
		m[d[0]] = combine(m[d[1]], m["revenue"],
			combination{op: ratio, method: "aggregate_amount_ratio", unit: "ratio", positive: true})
	}
}

// debt derives total borrowing from mutually exclusive components.
func debt(m map[string]Metric) {
	// DebtCurrent already includes short borrowing/current leases. Do not add them again.
	inclusive := combine(m["debt_with_leases_noncurrent"], m["debt_with_leases_current"],
		combination{op: plus, method: "noncurrent_plus_current_debt_including_finance_leases"})
	if inclusive.Value != nil {
		inclusive.Basis = ptr("us-gaap:debt_including_finance_leases")
		m["debt"] = inclusive
		return
	}
	total := m["long_term_debt_total"]
	if total.Value == nil {
		total = combine(m["long_term_debt"], m["short_term_debt"],
			combination{op: plus, method: "noncurrent_plus_current_long_term_debt"})
	}
	out := combine(total, m["short_term_borrowings"],
		combination{op: plus, method: "long_term_total_plus_short_borrowings"})
	out.Basis = ptr("us-gaap:debt_excluding_finance_leases")
	if out.Value == nil {
		out.MissingReason = ptr("Incomplete mutually exclusive debt components; missing borrowing/lease coverage is unknown")
	}
	m["debt"] = out
}

func contiguous(rows []Quarter) bool {
	for i := 1; i < len(rows); i++ {
		if rows[i].Start != dayAfter(rows[i-1].End, 1) {
			return false
		}
	}
	return true
}

func validDay(s *string) bool {
	if s == nil {
		return false
	}
	_, err := time.Parse(time.DateOnly, *s)
	return err == nil
}

// FinancialSeries is financial_series: one element per fiscal quarter, oldest first, at most limit.
func FinancialSeries(observations []Observation, limit int) []Quarter {
	if limit <= 0 {
		return []Quarter{}
	}
	known := map[string]bool{}
	for _, name := range concepts {
		known[name] = true
	}
	var rows []Observation
	byID := map[string]Observation{}
	byMetric := map[string][]Observation{}
	for _, r := range observations {
		if !known[r.Metric] || !r.Value.finite() || !validDay(r.End) || (deref(r.Start) != "" && !validDay(r.Start)) {
			continue
		}
		r.ID = r.id() // computed once; the same identity Python derives each time
		rows = append(rows, r)
		byID[r.ID] = r
		byMetric[r.Metric] = append(byMetric[r.Metric], r)
	}

	// Fiscal dates come from durations, never filing fy/fp or calendar-quarter Frames.
	intervals := map[string]map[string]int{}
	count := func(end, start string) {
		if intervals[end] == nil {
			intervals[end] = map[string]int{}
		}
		intervals[end][start]++
	}
	for _, r := range rows {
		if s := deref(r.Start); s != "" {
			if d := inclusiveDays(s, *r.End); d >= 60 && d <= 120 {
				count(*r.End, s)
			}
		}
	}
	for _, r := range rows {
		s := deref(r.Start)
		if s == "" || nonAdditive(r.Metric) {
			continue
		}
		if d := inclusiveDays(s, *r.End); d <= 120 || d > 380 {
			continue
		}
		for _, p := range byMetric[r.Metric] {
			if deref(p.Start) != s || *p.End >= *r.End {
				continue
			}
			start := dayAfter(*p.End, 1)
			if d := inclusiveDays(start, *r.End); d >= 60 && d <= 120 && intervals[*r.End] == nil {
				count(*r.End, start)
			}
		}
	}

	results := []Quarter{}
	type key struct{ end, name string }
	conflicts := map[key]Metric{}
	for _, end := range slices.Sorted(maps.Keys(intervals)) {
		starts, start := intervals[end], ""
		for _, s := range slices.Sorted(maps.Keys(starts)) {
			if start == "" || starts[s] >= starts[start] { // the most supported, ties to the later date
				start = s
			}
		}
		m := map[string]Metric{}
		for _, name := range concepts {
			if instant[name] {
				m[name] = direct(where(byMetric[name], func(r Observation) bool { return *r.End == end && deref(r.Start) == "" }))
			} else {
				m[name] = quarterValue(byMetric[name], name, start, end, true)
			}
		}
		if m["debt"].Value == nil {
			debt(m)
		}
		// A later direct quarter can disagree with older overlapping YTD observations even though no two input facts
		// have identical intervals. Preserve the direct report, but do not sum it into TTM alongside those versions.
		for _, name := range concepts {
			current := m[name]
			if nonAdditive(name) || current.Method != "reported" || current.Value == nil {
				continue
			}
			cumulative := quarterValue(byMetric[name], name, start, end, false)
			if cumulative.Method == "cumulative_unavailable" || (cumulative.Value != nil &&
				claim(*current.Value, current.Unit, current.Basis) != claim(*cumulative.Value, cumulative.Unit, cumulative.Basis)) {
				conflicts[key{end, name}] = cumulative
			}
		}
		derived(m)
		days := inclusiveDays(start, end)
		for _, d := range [][3]string{{"receivable_days", "receivables", "revenue"},
			{"inventory_days", "inventory", "cost_of_revenue"}} {
			openingDate := dayAfter(start, -1)
			opening := direct(where(byMetric[d[1]], func(r Observation) bool { return *r.End == openingDate && deref(r.Start) == "" }))
			average := combine(opening, m[d[1]], combination{method: "average_opening_closing_balance",
				op: func(a, b Number) Number { return float((a.F + b.F) / 2) }})
			m[d[0]] = combine(average, m[d[2]], combination{method: "average_balance_over_quarter_flow_times_days",
				unit: "days", positive: true, op: func(a, b Number) Number { return float(a.F / b.F * float64(days)) }})
		}
		row := Quarter{Period: start + "/" + end, Start: start, End: end, Days: days, Metrics: m, TTM: map[string]Metric{},
			Warnings: []string{"Historical backfill of currently available filing versions; not strict point-in-time"}}
		for _, name := range concepts {
			if _, ok := conflicts[key{end, name}]; ok {
				row.Warnings = append(row.Warnings, name+": direct quarter conflicts with overlapping cumulative filings")
			}
		}
		if len(starts) > 1 {
			row.Warnings = append(row.Warnings, "Multiple reported quarter starts; most-supported actual interval selected")
		}
		results = append(results, row)

		window := Tail(results, 4)
		for _, name := range concepts {
			var inputs []evidence
			var parts []Metric
			for _, q := range window {
				parts = append(parts, q.Metrics[name])
				inputs = append(inputs, q.Metrics[name])
			}
			last := parts[len(parts)-1]
			reason := ""
			switch {
			case nonAdditive(name):
				reason = "Non-additive metric; TTM summation unavailable without verified share basis"
			case len(window) != 4 || !contiguous(window):
				reason = "Four contiguous fiscal quarters required"
			case slices.ContainsFunc(parts, func(x Metric) bool { return x.Value == nil }):
				reason = "Missing quarter input"
			case slices.ContainsFunc(parts, func(x Metric) bool { return !same(x.Unit, parts[0].Unit) || !same(x.Basis, parts[0].Basis) }):
				reason = "Incompatible quarter currency or basis"
			}
			versions := map[string]float64{}
			for _, x := range parts {
				for _, id := range x.InputIDs {
					fact, ok := byID[id]
					if !ok {
						continue
					}
					version := strings.Join([]string{fact.Metric, quoted(fact.Start), quoted(fact.End), quoted(fact.Unit),
						quoted(fact.Basis)}, "|")
					if previous, seen := versions[version]; seen && previous != fact.Value.F {
						reason = "Conflicting restatement inputs across TTM quarters"
					}
					versions[version] = fact.Value.F
				}
			}
			var explanations []string
			for _, q := range window {
				conflict, ok := conflicts[key{q.End, name}]
				if !ok {
					continue
				}
				inputs = append(inputs, conflict)
				why := deref(conflict.MissingReason)
				if why == "" {
					why = "Value/unit/basis mismatch"
				}
				if !slices.Contains(explanations, why) {
					explanations = append(explanations, why)
				}
			}
			if len(explanations) > 0 {
				reason = "Direct quarter and overlapping cumulative versions are inconsistent or unresolved: " +
					strings.Join(explanations, "; ")
			}
			var value *Number
			if reason == "" {
				total := integer(0)
				for _, x := range parts {
					total = plus(total, *x.Value)
				}
				value = &total
			}
			row.TTM[name] = metric(spec{value: value, unit: last.Unit, basis: last.Basis,
				method: "sum_four_contiguous_quarters", reason: reason}, inputs...)
		}
		derived(row.TTM)

		for _, suffix := range []string{"qoq", "yoy"} {
			back := 2
			if suffix == "yoy" {
				back = 5
			}
			reason := ""
			var previous Quarter
			if len(results) < back {
				reason = "Comparable prior fiscal quarter unavailable"
			} else {
				previous = results[len(results)-back]
				apart := daysFrom(previous.End, end)
				switch {
				case suffix == "qoq" && !contiguous([]Quarter{previous, row}):
					reason = "Prior quarter is not contiguous"
				case suffix == "yoy" && (!contiguous(Tail(results, 5)) || apart < 350 || apart > 380):
					reason = "Prior-year fiscal period is not comparable"
				}
			}
			if reason != "" {
				m["revenue_"+suffix] = metric(spec{reason: reason})
			} else {
				m["revenue_"+suffix] = combine(m["revenue"], previous.Metrics["revenue"],
					combination{op: growth, method: "comparable_quarter_growth", unit: "ratio", positive: true})
			}
		}
	}
	return Tail(results, limit)
}

// AdjustedPrice is one input of performance_view.
type AdjustedPrice struct {
	ID            string  `json:"id"`
	Date          *string `json:"date"`
	AdjustedClose Number  `json:"adjusted_close"`
	SourceURL     *string `json:"source_url"`
	SourceHash    *string `json:"source_hash"`
}

// RelativeMetric is a benchmark comparison with the dates it was taken on.
type RelativeMetric struct {
	Metric
	Start *string `json:"start"`
	End   *string `json:"end"`
}

// Window is one look-back window of performance_view.
type Window struct {
	TargetStart  *string                   `json:"target_start"`
	Start        *string                   `json:"start"`
	End          *string                   `json:"end"`
	Observations int                       `json:"observations"`
	MaxGapDays   *int                      `json:"max_gap_days"`
	Return       Metric                    `json:"return"`
	MaxDrawdown  Metric                    `json:"max_drawdown"`
	Relative     map[string]RelativeMetric `json:"relative"`
}

// PerformanceView is the result of performance_view.
type PerformanceView struct {
	Windows     map[string]Window `json:"windows"`
	Basis       string            `json:"basis"`
	Limitations []string          `json:"limitations"`
}

// prices maps ISO dates to positive adjusted closes; a date given two different prices is dropped.
func prices(bars []AdjustedPrice) map[string]float64 {
	out, conflicting := map[string]float64{}, map[string]bool{}
	for _, b := range bars {
		if !validDay(b.Date) || !b.AdjustedClose.finite() || b.AdjustedClose.F <= 0 {
			continue
		}
		if previous, ok := out[*b.Date]; ok && previous != b.AdjustedClose.F {
			conflicting[*b.Date] = true
		}
		out[*b.Date] = b.AdjustedClose.F
	}
	for day := range conflicting {
		delete(out, day)
	}
	return out
}

type barSource struct {
	id     string
	source Source
}

func (b barSource) evidence() ([]string, []Source) { return []string{b.id}, []Source{b.source} }

func barEvidence(bars []AdjustedPrice, start, end string) []evidence {
	if start == "" || end == "" {
		return nil
	}
	var out []evidence
	for _, b := range bars {
		if day := deref(b.Date); day < start || day > end {
			continue
		}
		source := Source{"source_url": b.SourceURL, "source_hash": b.SourceHash, "date": b.Date}
		id := b.ID
		if id == "" {
			id = canonicalHash(map[string]string{"source_url": quoted(b.SourceURL), "source_hash": quoted(b.SourceHash),
				"date": quoted(b.Date)})
		}
		out = append(out, barSource{id, source})
	}
	return out
}

// monthsBefore keeps the day of the month, or the month's last one.
func monthsBefore(day string, months int) string {
	d := parseDay(day)
	first := time.Date(d.Year(), d.Month()-time.Month(months), 1, 0, 0, 0, 0, time.UTC)
	last := first.AddDate(0, 1, -1).Day()
	return first.AddDate(0, 0, min(d.Day(), last)-1).Format(time.DateOnly)
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func upTo(days []string, limit string) string {
	found := ""
	for _, d := range days {
		if limit != "" && d <= limit {
			found = d
		}
	}
	return found
}

// Performance is performance_view over 3, 6 and 12 months.
func Performance(bars []AdjustedPrice, benchmarks map[string][]AdjustedPrice) PerformanceView {
	own := prices(bars)
	dates := slices.Sorted(maps.Keys(own))
	end := ""
	if len(dates) > 0 {
		end = dates[len(dates)-1]
	}
	view := PerformanceView{Windows: map[string]Window{}, Basis: "adjusted_close", Limitations: []string{
		"Adjusted prices reflect the provider current split/dividend history; sparse coverage is disclosed by observation count"}}
	for _, months := range []int{3, 6, 12} {
		target := ""
		if end != "" {
			target = monthsBefore(end, months)
		}
		start := upTo(dates, target)
		// At most seven calendar days accommodates ordinary market holidays; stale windows are missing.
		covered := start != "" && daysFrom(start, target) <= 7
		reason := ""
		if !covered {
			reason = "Insufficient adjusted-price calendar coverage"
		}
		var selected []string
		if covered {
			for _, d := range dates {
				if d >= start && d <= end {
					selected = append(selected, d)
				}
			}
		}
		maxGap := 0
		for i := 1; i < len(selected); i++ {
			maxGap = max(maxGap, daysFrom(selected[i-1], selected[i]))
		}
		drawdownCovered := covered && maxGap <= 7
		peak, worst := 0.0, integer(0)
		for _, d := range selected {
			peak = max(peak, own[d])
			if v := own[d]/peak - 1; v < worst.F {
				worst = float(v)
			}
		}
		var gain, drawdown *Number
		if covered {
			v := float(own[end]/own[start] - 1)
			gain = &v
		}
		if drawdownCovered {
			drawdown = &worst
		}
		drawdownReason := reason
		if drawdownReason == "" {
			drawdownReason = "Interior daily price coverage is incomplete"
		}
		inputs := barEvidence(bars, start, end)
		w := Window{TargetStart: optional(target), Start: optional(start), End: optional(end), Observations: len(selected),
			Return: metric(spec{value: gain, unit: ptr("ratio"), basis: ptr("adjusted_close"),
				method: "end_over_start_minus_one", reason: reason}, inputs...),
			MaxDrawdown: metric(spec{value: drawdown, unit: ptr("ratio"), basis: ptr("adjusted_close"),
				method: "minimum_close_over_running_peak_minus_one", reason: drawdownReason}, inputs...),
			Relative: map[string]RelativeMetric{}}
		if covered {
			w.MaxGapDays = &maxGap
		}
		for symbol, benchBars := range benchmarks {
			bench := prices(benchBars)
			var common []string
			for _, d := range dates {
				if _, ok := bench[d]; ok {
					common = append(common, d)
				}
			}
			a, b := upTo(common, target), upTo(common, end)
			compatible := a != "" && b != "" && b > a && daysFrom(a, target) <= 7 && daysFrom(b, end) <= 7
			var value *Number
			if compatible {
				v := float(own[b]/own[a] - bench[b]/bench[a])
				value = &v
			}
			w.Relative[symbol] = RelativeMetric{Metric: metric(spec{value: value, unit: ptr("ratio"),
				basis: ptr("adjusted_close_common_dates"), method: "stock_return_minus_benchmark_return",
				reason: "Insufficient common-date calendar coverage"},
				append(barEvidence(bars, a, b), barEvidence(benchBars, a, b)...)...), Start: optional(a), End: optional(b)}
		}
		view.Windows[strconv.Itoa(months)+"m"] = w
	}
	return view
}

// Quote is the market quote valuation_view needs.
type Quote struct {
	MarketCap         Number  `json:"market_cap"`
	MarketCapVerified bool    `json:"market_cap_verified"`
	ShareClassBasis   *string `json:"share_class_basis"`
	Date              *string `json:"date"`
	Currency          *string `json:"currency"`
	SourceURL         *string `json:"source_url"`
	SourceHash        *string `json:"source_hash"`
}

// Market carries the optional quote.
type Market struct {
	Quote *Quote `json:"quote"`
}

// ValuationMetric is a multiple with the date of the quote behind it.
type ValuationMetric struct {
	Metric
	MarketDate *string `json:"market_date"`
}

// Valuation is valuation_view: pe_ttm, ps_ttm and fcf_yield of the latest trailing four quarters.
func Valuation(financials []Quarter, market Market) map[string]ValuationMetric {
	var quote Quote
	if market.Quote != nil {
		quote = *market.Quote
	}
	var ttm map[string]Metric
	if len(financials) > 0 {
		ttm = financials[len(financials)-1].TTM
	}
	capital := quote.MarketCap
	compatible := capital.finite() && capital.F > 0 && quote.MarketCapVerified &&
		deref(quote.ShareClassBasis) == "all_common_equity" && deref(quote.Date) != ""
	result := map[string]ValuationMetric{}
	for _, item := range [][2]string{{"pe_ttm", "common_net_income"}, {"ps_ttm", "revenue"}, {"fcf_yield", "fcf"}} {
		name, source := item[0], item[1]
		denom, ok := ttm[source]
		if !ok {
			denom = metric(spec{})
		}
		yield := name == "fcf_yield"
		reason := ""
		switch {
		case !compatible:
			reason = "Market capitalization date/currency/share-class compatibility unverified"
		case denom.Value == nil:
			reason = "Compatible TTM metric unavailable"
			if source == "common_net_income" {
				reason = "Verified common-shareholder TTM earnings unavailable"
			}
		case !same(denom.Unit, quote.Currency):
			reason = "Market capitalization and financial currency differ or are unknown"
		case slices.ContainsFunc(denom.Sources, func(s Source) bool { return deref(s["filed"]) > *quote.Date }) ||
			(len(financials) > 0 && financials[len(financials)-1].End > *quote.Date):
			reason = "Financial period or filing version is later than the market quote"
		case source == "common_net_income" && deref(denom.Basis) != "us-gaap:common":
			reason = "Earnings attribution to common shareholders unverified"
		case !yield && denom.Value.F <= 0:
			reason = "Nonpositive TTM denominator; conventional valuation multiple unavailable"
		}
		var value *Number
		if reason == "" {
			v := float(capital.F / denom.Value.F)
			if yield {
				v = float(denom.Value.F / capital.F)
			}
			value = &v
		}
		unit, method := "multiple", "market_cap_over_ttm"
		if yield {
			unit, method = "ratio", "fcf_over_market_cap"
		}
		m := metric(spec{value: value, unit: &unit, basis: denom.Basis, method: method, reason: reason}, denom)
		if deref(quote.SourceURL) != "" {
			m.Sources = append(slices.Clone(m.Sources), Source{"source_url": quote.SourceURL, "date": quote.Date,
				"source_hash": quote.SourceHash, "share_class_basis": quote.ShareClassBasis})
		}
		result[name] = ValuationMetric{Metric: m, MarketDate: quote.Date}
	}
	return result
}
