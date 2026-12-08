package htmltree

import "strings"

// autoClose is libxml2's htmlStartClose, read off lxml for every pair of elements (contracts/golden/htmltree,
// closes.every_pair): each of the open elements of a row is ended by the start of any of its closers.
var autoClose = [][2]string{
	{"a", "a fieldset table td th"},
	{"address", "dd dl dt form li ul"},
	{"b i", "center p td th"},
	{"big s small strike tt", "p"},
	{"caption", "col colgroup tbody tfoot thead tr"},
	{"colgroup", "colgroup tbody tfoot thead tr"},
	{"dd", "dt"},
	{"dir menu", "dd dl dt form ul"},
	{"dl", "form li"},
	{"dt", "dd dl"},
	{"font", "center td th"},
	{"form ol", "form"},
	{"h1 h2 h3 h4 h5 h6", "fieldset form li p table"},
	{"legend", "fieldset"},
	{"li", "li"},
	{"listing pre", "dd dl dt fieldset form li table ul"},
	{"option", "optgroup option"},
	{"p", "address blockquote caption center col colgroup dd dir div dl dt fieldset form frameset h1 h2 h3 h4 h5 h6 hr li listing menu ol p pre table tbody td tfoot th title tr ul xmp"},
	{"span", "td th"},
	{"tbody thead", "tbody tfoot"},
	{"td th", "tbody td tfoot th tr"},
	{"tfoot", "tbody"},
	{"tr", "tbody tfoot tr"},
	{"u", "p td th"},
	{"ul", "address form menu pre"},
}

var closersOf = func() map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for _, row := range autoClose {
		closers := map[string]bool{}
		for _, name := range strings.Fields(row[1]) {
			closers[name] = true
		}
		for _, open := range strings.Fields(row[0]) {
			out[open] = closers
		}
	}
	return out
}()

// endPriority is libxml2's htmlGetEndPriority: an end tag does not reach past an open element that ranks above it.
func endPriority(name string) int {
	switch name {
	case "div":
		return 150
	case "td", "th":
		return 160
	case "tr":
		return 170
	case "thead", "tbody", "tfoot":
		return 180
	case "table":
		return 190
	case "head", "body":
		return 200
	case "html":
		return 220
	}
	return 100
}
