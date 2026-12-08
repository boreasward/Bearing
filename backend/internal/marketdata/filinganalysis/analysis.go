// Package filinganalysis is data/sec/extraction.py: source-grounded financial facts and quotes from a filing's
// documents. A missing value is never inferred. The result is JSON-shaped, as it is stored.
package filinganalysis

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/shopspring/decimal"
	"golang.org/x/net/html"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/platform/htmltree"
)

const version = 1

var labels = map[string]string{"revenue": "营收", "gross_profit": "毛利", "operating_income": "营业利润",
	"gross_margin": "毛利率", "operating_margin": "营业利润率", "eps_diluted": "摊薄 EPS（GAAP）",
	"eps_non_gaap": "摊薄 EPS（non-GAAP）"}

var concepts = []struct {
	metric string
	tags   []string
}{
	{"revenue", []string{"Revenues", "RevenueFromContractWithCustomerExcludingAssessedTax", "SalesRevenueNet"}},
	{"gross_profit", []string{"GrossProfit"}},
	{"operating_income", []string{"OperatingIncomeLoss"}},
	{"eps_diluted", []string{"EarningsPerShareDiluted"}},
}

// Document is one file of a filing; SHA256 is of its bytes when they are known, else of Text.
type Document struct {
	Path   string `json:"path"`
	URL    string `json:"url"`
	Text   string `json:"text"`
	SHA256 string `json:"sha256,omitempty"`
}

type object = map[string]any

// local is a tag or attribute name without its prefix.
func local(name string) string {
	name = name[strings.LastIndex(name, "}")+1:]
	return strings.ToLower(name[strings.LastIndex(name, ":")+1:])
}

// isoDate reads the date formats of a cover page; "" for anything else.
func isoDate(text string) string {
	text = htmltree.Normalize(text)
	for _, layout := range []string{"2006-1-2", "January 2, 2006", "Jan 2, 2006"} {
		if day, err := time.Parse(layout, text); err == nil {
			return day.Format(time.DateOnly)
		}
	}
	return ""
}

var (
	transforms = []string{"", "num-dot-decimal", "numdotdecimal", "num-comma-decimal", "numcommadecimal", "zerodash",
		"fixed-zero", "num-dash"}
	numeric = regexp.MustCompile(`^[+-]?\d+(?:\.\d+)?$`)
)

func number(text, transform, scale, sign string) (decimal.Decimal, error) {
	transform = strings.ToLower(transform[strings.LastIndex(transform, ":")+1:])
	if !slices.Contains(transforms, transform) {
		return decimal.Decimal{}, errors.New("unsupported numeric transform")
	}
	text = strings.NewReplacer(" ", "", " ", "", "$", "", "%", "").Replace(strings.TrimSpace(text))
	if text == "—" || text == "–" || text == "-" {
		text = "0"
	}
	negative := sign == "-" || strings.HasPrefix(text, "(")
	text = strings.Trim(text, "()")
	if strings.Contains(transform, "comma") {
		text = strings.ReplaceAll(strings.ReplaceAll(text, ".", ""), ",", ".")
	} else {
		text = strings.ReplaceAll(text, ",", "")
	}
	power, err := strconv.Atoi(strings.TrimSpace(scale))
	if !numeric.MatchString(text) || err != nil || power < -15 || power > 15 {
		return decimal.Decimal{}, errors.New("unrecognized numeric value")
	}
	value, err := decimal.NewFromString(strings.TrimPrefix(text, "+"))
	if err != nil {
		return decimal.Decimal{}, err
	}
	factor := decimal.New(1, int32(power))
	if power > 0 {
		factor = indicators.Int(factor.IntPart())
	}
	value = indicators.Mul(value, factor)
	if negative {
		value = value.Abs().Neg()
	}
	return value, nil
}

func source(doc Document, node *htmltree.Node, quote string) object {
	locator, _ := node.Get("id")
	if locator == "" {
		locator = node.Path()
	}
	return object{"path": doc.Path, "url": doc.URL, "sha256": doc.SHA256, "locator": locator, "quote": quote}
}

// grouped is format(value, ",.2f").
func grouped(value decimal.Decimal) string {
	text := indicators.QuantizedText(value, 2, indicators.HalfEven)
	sign := ""
	if strings.HasPrefix(text, "-") {
		sign, text = "-", text[1:]
	}
	whole, fraction, _ := strings.Cut(text, ".")
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	return sign + whole + "." + fraction
}

func display(value decimal.Decimal, unit string) string {
	switch unit {
	case "%":
		return grouped(value) + "%"
	case "USD/shares":
		return grouped(value) + " 美元/股"
	}
	return grouped(indicators.Div(value, indicators.Int(1_000_000))) + " 百万美元"
}

func newFact(value decimal.Decimal, unit, period, basis, method string, sources ...any) object {
	return object{"value": indicators.Text(value), "unit": unit, "period": period, "basis": basis,
		"display": display(value, unit), "method": method, "sources": sources}
}

type span struct{ start, end string }

func inlineFacts(root *htmltree.Node, doc Document, form string, warnings *[]any) map[string]object {
	var nodes []*htmltree.Node
	root.Walk(func(n *htmltree.Node) { nodes = append(nodes, n) })
	contexts, units := map[string]span{}, map[string]string{}
	for _, n := range nodes {
		switch local(n.Name) {
		case "context":
			parts := map[string]string{}
			n.Walk(func(x *htmltree.Node) { parts[local(x.Name)] = x.Words() })
			if _, segment := parts["segment"]; segment {
				continue // business segments are not the consolidated result
			}
			if _, scenario := parts["scenario"]; scenario {
				continue
			}
			start, end := isoDate(parts["startdate"]), isoDate(parts["enddate"])
			if start != "" && end != "" {
				id, _ := n.Get("id")
				contexts[id] = span{start, end}
			}
		case "unit":
			var measures []string
			n.Walk(func(x *htmltree.Node) {
				if local(x.Name) == "measure" {
					text := x.Words()
					measures = append(measures, text[strings.LastIndex(text, ":")+1:])
				}
			})
			id, _ := n.Get("id")
			units[id] = strings.Join(measures, "/")
		}
	}
	ends := map[string]bool{}
	end := ""
	numbered := false
	for _, n := range nodes {
		if name, _ := n.Get("name"); strings.ToLower(name) == "dei:documentperiodenddate" {
			if day := isoDate(n.Words()); day != "" {
				ends[day], end = true, day
			}
		}
		numbered = numbered || local(n.Name) == "nonfraction"
	}
	if len(ends) != 1 {
		if numbered {
			*warnings = append(*warnings, "无法唯一确定财报封面期间，未自动选择历史/当期数字。")
		}
		return nil
	}
	targets := map[string]span{}
	for key, c := range contexts {
		from, _ := time.Parse(time.DateOnly, c.start)
		to, _ := time.Parse(time.DateOnly, c.end)
		days := int(to.Sub(from).Hours() / 24)
		valid := days >= 60 && days <= 120
		if form == "10-K" {
			valid = days >= 300 && days <= 400
		}
		if c.end == end && valid {
			targets[key] = c
		}
	}
	results := map[string]object{}
	for _, concept := range concepts {
		for _, tag := range concept.tags {
			var matches []object
			for _, n := range nodes {
				name, _ := n.Get("name")
				reference, _ := n.Get("contextref")
				period, wanted := targets[reference]
				_, named := n.Get("contextref")
				if local(n.Name) != "nonfraction" || strings.ToLower(name) != "us-gaap:"+strings.ToLower(tag) || !wanted || !named {
					continue
				}
				if slices.ContainsFunc(n.Attr, func(a html.Attribute) bool {
					return local(a.Key) == "nil" && (a.Val == "true" || a.Val == "1")
				}) {
					continue
				}
				unitRef, _ := n.Get("unitref")
				unit := units[unitRef]
				want := "USD"
				if concept.metric == "eps_diluted" {
					want = "USD/shares"
				}
				if unit != want {
					continue
				}
				format, _ := n.Get("format")
				scale, given := n.Get("scale")
				if !given {
					scale = "0"
				}
				sign, _ := n.Get("sign")
				value, err := number(htmltree.Normalize(textWithout(n, "exclude")), format, scale, sign)
				if err != nil {
					*warnings = append(*warnings, "未识别 "+tag+" 的数字格式，需人工核验。")
					continue
				}
				fact := newFact(value, unit, period.start+" 至 "+period.end, "GAAP", "disclosed", source(doc, n, n.Words()))
				fact["concept"], fact["context"], fact["scale"] = name, reference, scale
				matches = append(matches, fact)
			}
			if len(matches) == 0 {
				continue
			}
			same := true
			for _, m := range matches[1:] {
				same = same && m["value"] == matches[0]["value"] && m["unit"] == matches[0]["unit"] &&
					m["period"] == matches[0]["period"]
			}
			if same {
				results[concept.metric] = matches[0]
			} else {
				*warnings = append(*warnings, labels[concept.metric]+"存在相同期间的冲突值，未自动选取。")
			}
			break
		}
	}
	for _, margin := range [][2]string{{"gross_margin", "gross_profit"}, {"operating_margin", "operating_income"}} {
		a, b := results[margin[1]], results["revenue"]
		if a == nil || b == nil || a["period"] != b["period"] || a["unit"] != b["unit"] {
			continue
		}
		top := decimal.RequireFromString(a["value"].(string))
		bottom := decimal.RequireFromString(b["value"].(string))
		if bottom.Sign() <= 0 {
			continue
		}
		value := indicators.Mul(indicators.Div(top, bottom), indicators.Int(100))
		sources := append([]any{a["sources"].([]any)[0]}, b["sources"].([]any)...)
		fact := newFact(value, "%", a["period"].(string), "GAAP", "calculated", sources...)
		fact["formula"] = fmt.Sprintf("%s %s ÷ 营收 %s × 100", labels[margin[1]], a["display"], b["display"])
		results[margin[0]] = fact
	}
	return results
}

// textWithout is the node's text without the subtrees of the given local name (their surroundings stay).
func textWithout(n *htmltree.Node, excluded string) string {
	var b strings.Builder
	var write func(*htmltree.Node)
	write = func(node *htmltree.Node) {
		b.WriteString(node.Data)
		for _, child := range node.Children {
			if child.Name == "" || local(child.Name) != excluded {
				write(child)
			}
		}
	}
	write(n)
	return b.String()
}

// tableRows are the table's own rows, those of its sections included.
func tableRows(table *htmltree.Node) (rows []*htmltree.Node) {
	for _, child := range table.Elements("tr", "thead", "tbody", "tfoot") {
		if child.Name == "tr" {
			rows = append(rows, child)
		} else {
			rows = append(rows, child.Elements("tr")...)
		}
	}
	return rows
}

func extent(cell *htmltree.Node, key string) (int, error) {
	value, given := cell.Get(key)
	if !given {
		return 1, nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, fmt.Errorf("表格跨度无效: %q", value)
	}
	if n < 1 || n > 100 {
		return 0, errors.New("表格跨度过大")
	}
	return n, nil
}

// tableGrid expands colspan and rowspan before a number is tied to its column heading.
func tableGrid(table *htmltree.Node) ([][]string, error) {
	var grid [][]string
	pending := map[[2]int]string{}
	for index, row := range tableRows(table) {
		cells := map[int]string{}
		for at, text := range pending {
			if at[0] == index {
				cells[at[1]] = text
			}
		}
		column := 0
		for _, cell := range row.Elements("td", "th") {
			for {
				if _, taken := cells[column]; !taken {
					break
				}
				column++
			}
			width, err := extent(cell, "colspan")
			if err != nil {
				return nil, err
			}
			height, err := extent(cell, "rowspan")
			if err != nil {
				return nil, err
			}
			for delta := range width {
				cells[column+delta] = cell.Words()
				for future := 1; future < height; future++ {
					pending[[2]int{index + future, column + delta}] = cell.Words()
				}
			}
			column += width
		}
		size := 0
		for i := range cells {
			size = max(size, i+1)
		}
		line := make([]string, size)
		for i, text := range cells {
			line[i] = text
		}
		grid = append(grid, line)
	}
	return grid, nil
}

// joined collapses the copies a colspan made.
func joined(values []string) string {
	var parts []string
	for _, v := range values {
		if v != "" && (len(parts) == 0 || v != parts[len(parts)-1]) {
			parts = append(parts, v)
		}
	}
	return strings.Join(parts, " ")
}

var (
	resultsTitle = regexp.MustCompile(`(?i)Quarterly Financial Results`)
	quarterName  = regexp.MustCompile(`(?i)^F?Q([1-4])[- ](\d{2}|\d{4})$`)
	nonGAAP      = regexp.MustCompile(`(?i)^Non-GAAP(?:\(\d+\))?$`)
	gaap         = regexp.MustCompile(`(?i)^GAAP(?:\(\d+\))?$`)
	rowMetrics   = map[string]string{"revenue": "revenue", "gross margin": "gross_profit",
		"operating income": "operating_income", "diluted earnings per share": "eps_diluted"}
)

type quarterColumns struct {
	year, quarter, start, end int
	period, basis             string
}

func tableFacts(root *htmltree.Node, doc Document) (map[string]object, error) {
	for _, table := range root.Find("table") {
		text := table.Words()
		if !resultsTitle.MatchString(text) || !strings.Contains(strings.ToLower(text), "in millions") {
			continue
		}
		grid, err := tableGrid(table)
		if err != nil {
			return nil, err
		}
		for index, header := range grid {
			var groups []quarterColumns
			for column := 0; column < len(header); {
				period := header[column]
				end := column + 1
				for end < len(header) && header[end] == period {
					end++
				}
				if found := quarterName.FindStringSubmatch(period); found != nil {
					year, _ := strconv.Atoi(found[2])
					if year < 100 {
						year += 2000
					}
					quarter, _ := strconv.Atoi(found[1])
					basis := ""
					for previous := index - 1; previous >= 0 && basis == ""; previous-- {
						cell := ""
						if column < len(grid[previous]) {
							cell = grid[previous][column]
						}
						switch {
						case nonGAAP.MatchString(cell):
							basis = "non-GAAP"
						case gaap.MatchString(cell):
							basis = "GAAP"
						}
					}
					if basis != "" {
						groups = append(groups, quarterColumns{year, quarter, column, end, period, basis})
					}
				}
				column = end
			}
			if len(groups) == 0 {
				continue
			}
			var year, quarter int
			for _, g := range groups {
				if g.year > year || g.year == year && g.quarter > quarter {
					year, quarter = g.year, g.quarter
				}
			}
			facts := map[string]object{}
			for _, g := range groups {
				if g.year != year || g.quarter != quarter {
					continue
				}
				previous := ""
				for _, row := range grid[index+1:] {
					label := ""
					if len(row) > 0 {
						label = strings.ToLower(row[0])
					}
					metric := rowMetrics[label]
					switch {
					case label == "percent of revenue":
						metric = map[string]string{"gross_profit": "gross_margin",
							"operating_income": "operating_margin"}[previous]
					case metric != "":
						previous = metric
					default:
						previous = ""
					}
					if metric == "" || g.basis != "GAAP" && metric != "eps_diluted" {
						continue
					}
					value := joined(row[min(g.start, len(row)):min(g.end, len(row))])
					unit, scale := "USD", "6"
					switch {
					case strings.HasSuffix(metric, "margin"):
						unit, scale = "%", "0"
					case metric == "eps_diluted":
						unit, scale = "USD/shares", "0"
					}
					parsed, err := number(value, "", scale, "")
					if err != nil {
						continue
					}
					key := metric
					if g.basis == "non-GAAP" {
						key = "eps_non_gaap"
					}
					quote := fmt.Sprintf("%s | %s | %s | %s (in millions, except per share amounts)", g.period, g.basis,
						row[0], value)
					facts[key] = newFact(parsed, unit, g.period, g.basis, "disclosed", source(doc, table, quote))
				}
			}
			if len(facts) > 0 {
				return facts, nil
			}
		}
	}
	return nil, nil
}

var (
	outlook      = regexp.MustCompile(`(?i)outlook|guidance`)
	outlookTopic = regexp.MustCompile(`(?i)revenue|earnings per share`)
	boilerplate  = regexp.MustCompile(`(?i)forward-looking|safe harbor|actual results.{0,50}differ`)
	expectation  = regexp.MustCompile(`(?i)\b(?:we|the company)\s+(?:currently\s+)?(?:expect|anticipate|forecast|project)\b`)
	guided       = regexp.MustCompile(`(?i)revenue|gross margin|earnings per share|capital expenditures`)
	amount       = regexp.MustCompile(`(?i)\$\s*\d|\d[\d,.]*\s*(?:billion|million|%|percent)`)
	hedged       = regexp.MustCompile(`(?i)may be unable|adversely|risk factor|laws|regulations`)
	topics       = regexp.MustCompile(`(?i)\bHBM\b|\bDRAM\b|\bNAND\b|SerDes|Neutron|launch|NASA|vehicles|deliveries`)
	events       = regexp.MustCompile(`(?i)achieved|began|launched|expect|ramp|increased|announced|anticipat|shift|produc|deliver`)
	risk         = regexp.MustCompile(`(?i)(?:could|may|might).{0,120}(?:adversely|material|delay|loss)`)
	progress     = regexp.MustCompile(`(?i)expect|anticipat|shift|increased|achieved`)
	digit        = regexp.MustCompile(`\d`)
)

func hidden(node *htmltree.Node) bool {
	for n := node; n != nil; n = n.Parent {
		style, _ := n.Get("style")
		if strings.Contains(strings.ToLower(strings.ReplaceAll(style, " ", "")), "display:none") {
			return true
		}
	}
	return false
}

func inTable(node *htmltree.Node) bool {
	for n := node.Parent; n != nil; n = n.Parent {
		if n.Name == "table" {
			return true
		}
	}
	return false
}

func excerpts(root *htmltree.Node, doc Document) map[string][]object {
	result := map[string][]object{"guidance": {}, "developments": {}, "risks": {}}
	for _, table := range root.Find("table") {
		text := table.Words()
		if utf8.RuneCountInString(text) >= 6000 || !outlook.MatchString(text) || !outlookTopic.MatchString(text) {
			continue
		}
		var lines []string
		for _, row := range table.Find("tr") {
			var cells []string
			for _, cell := range row.Elements("td", "th") {
				if words := cell.Words(); words != "" {
					cells = append(cells, words)
				}
			}
			if line := strings.Join(cells, " | "); line != "" {
				lines = append(lines, line)
			}
		}
		if len(lines) > 0 {
			result["guidance"] = append(result["guidance"], source(doc, table, strings.Join(lines, "\n")))
			break
		}
	}
	for _, node := range root.Find("p", "div", "li") {
		if len(node.Find("p", "div", "li", "table")) > 1 || inTable(node) || hidden(node) {
			continue // Find includes the node itself
		}
		text := node.Words()
		if n := utf8.RuneCountInString(text); n < 60 || n > 1800 || boilerplate.MatchString(text) {
			continue
		}
		if len(result["guidance"]) < 3 && expectation.MatchString(text) && guided.MatchString(text) &&
			amount.MatchString(text) && !hedged.MatchString(text) {
			result["guidance"] = append(result["guidance"], source(doc, node, text))
		}
		if len(result["developments"]) < 6 && topics.MatchString(text) && events.MatchString(text) {
			result["developments"] = append(result["developments"], source(doc, node, text))
		}
		if len(result["risks"]) < 3 && risk.MatchString(text) {
			result["risks"] = append(result["risks"], source(doc, node, text))
		}
	}
	return result
}

// Analyze reads a filing's documents, the primary one first.
func Analyze(form string, documents []Document) (map[string]any, error) {
	facts := map[string]any{}
	warnings := []any{}
	sources := []any{}
	quotes := map[string][]object{"guidance": {}, "developments": {}, "risks": {}}
	for i, doc := range documents {
		if htmltree.Normalize(doc.Text) == "" {
			return nil, fmt.Errorf("申报正文为空，不能生成分析报告: %s", doc.Path)
		}
		if doc.SHA256 == "" {
			doc.SHA256 = digest([]byte(doc.Text))
		}
		root := htmltree.Parse(doc.Text)
		for _, node := range root.Find("script", "style") {
			node.Remove()
		}
		sources = append(sources, object{"path": doc.Path, "url": doc.URL, "sha256": doc.SHA256})
		if i == 0 {
			for key, fact := range inlineFacts(root, doc, form, &warnings) {
				facts[key] = fact
			}
		}
		if form == "8-K" {
			found, err := tableFacts(root, doc)
			if err != nil {
				return nil, err
			}
			for key, fact := range found {
				if _, taken := facts[key]; !taken {
					facts[key] = fact
				}
			}
		}
		for key, items := range excerpts(root, doc) {
			for _, item := range items {
				if !slices.ContainsFunc(quotes[key], func(old object) bool { return old["quote"] == item["quote"] }) {
					quotes[key] = append(quotes[key], item)
				}
			}
		}
	}
	// Python sorts these descending and keeps equal ones in their order.
	primary := documents[0].Path
	rank := func(item object) int {
		quote := item["quote"].(string)
		score := 0
		if digit.MatchString(quote) {
			score += 4
		}
		if progress.MatchString(quote) {
			score += 2
		}
		if item["path"] != primary {
			score++
		}
		return score
	}
	slices.SortStableFunc(quotes["developments"], func(a, b object) int { return rank(b) - rank(a) })
	out := map[string]any{"version": version, "facts": facts, "warnings": warnings, "sources": sources}
	for _, key := range []string{"guidance", "developments", "risks"} {
		kept := []any{}
		for _, item := range quotes[key][:min(3, len(quotes[key]))] {
			kept = append(kept, item)
		}
		out[key] = kept
	}
	out["kind"] = "business_update"
	if len(facts) > 0 || form == "10-K" || form == "10-Q" {
		out["kind"] = "financial_results"
	}
	out["coverage"] = "financial_metrics_extracted"
	for _, key := range []string{"revenue", "gross_margin", "eps_diluted"} {
		if _, found := facts[key]; !found {
			out["coverage"] = "partial"
		}
	}
	return out, nil
}

func digest(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// decode is bytes.decode("utf-8", errors="replace"): one U+FFFD for each maximal invalid subpart, so a sequence cut
// short is one replacement, where Go's decoder would give one for each of its bytes.
func decode(content []byte) string {
	if utf8.Valid(content) {
		return string(content)
	}
	var b strings.Builder
	for len(content) > 0 {
		r, size := utf8.DecodeRune(content)
		if r == utf8.RuneError && size == 1 {
			size = subpart(content)
		}
		b.WriteRune(r)
		content = content[size:]
	}
	return b.String()
}

// subpart is how many bytes of an invalid sequence belong together: the lead byte and the continuations it could
// still have taken.
func subpart(content []byte) int {
	lead := content[0]
	var length int
	low, high := byte(0x80), byte(0xbf) // of the second byte
	switch {
	case lead >= 0xc2 && lead <= 0xdf:
		length = 2
	case lead >= 0xe0 && lead <= 0xef:
		length = 3
		if lead == 0xe0 {
			low = 0xa0
		}
		if lead == 0xed {
			high = 0x9f
		}
	case lead >= 0xf0 && lead <= 0xf4:
		length = 4
		if lead == 0xf0 {
			low = 0x90
		}
		if lead == 0xf4 {
			high = 0x8f
		}
	default:
		return 1
	}
	n := 1
	for n < length && n < len(content) && content[n] >= low && content[n] <= high {
		low, high = 0x80, 0xbf
		n++
	}
	return n
}

// AnalyzeFiles reads the files of one filing; hashes are of their bytes. A missing exhibit is an error, never an
// emptier report.
func AnalyzeFiles(form, path, url string, attachments []string, urls map[string]string) (map[string]any, error) {
	var documents []Document
	for _, file := range append([]string{path}, attachments...) {
		content, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		address := urls[file]
		if file == path {
			address = url
		}
		documents = append(documents, Document{Path: file, URL: address, Text: decode(content), SHA256: digest(content)})
	}
	return Analyze(form, documents)
}
