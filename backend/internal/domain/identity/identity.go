// Package identity is the US security identity shared by both services (data/identity.py).
package identity

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

var (
	usTicker  = regexp.MustCompile(`^[A-Z][A-Z0-9]{0,9}(?:[.-][A-Z])?$`)
	foreign   = []string{".SH", ".SZ", ".BJ", ".HK"}
	errTicker = errors.New("Invalid US stock ticker")
	errMarket = errors.New("Non-US stock identity")
)

// Strip is str.strip() without arguments: Python also counts the information separators U+001C–U+001F as blanks.
func Strip(value string) string {
	return strings.TrimFunc(value, func(r rune) bool { return unicode.IsSpace(r) || r >= 0x1c && r <= 0x1f })
}

// NormalizeTicker is value.strip().upper(), what every entrance does to a ticker before it looks at its shape.
func NormalizeTicker(value string) string {
	value = Strip(value)
	var out strings.Builder
	out.Grow(len(value))
	for _, r := range value {
		if full, found := fullUpper[r]; found {
			out.WriteString(full)
		} else {
			out.WriteRune(unicode.ToUpper(r))
		}
	}
	return out.String()
}

// Scope is toolsurface.reads.scope_tickers: the tickers of the open and pending plans as they come, then those with a
// buy signal on the day that are not among them.
func Scope(planTickers, buySignalTickers []string) []string {
	scope := append([]string{}, planTickers...)
	for _, ticker := range buySignalTickers {
		if !slices.Contains(scope, ticker) {
			scope = append(scope, ticker)
		}
	}
	return scope
}

// InScope is toolsurface.validation.in_scope: a brief only writes about its scope, a chat about whatever the user names.
func InScope(mode, ticker string, scope []string) bool {
	return mode == "chat" || slices.Contains(scope, ticker)
}

// StockID is stock_id(): the security_id of us_research_observations.
func StockID(ticker string) (string, error) {
	ticker = NormalizeTicker(ticker)
	if !usTicker.MatchString(ticker) {
		return "", errTicker
	}
	for _, suffix := range foreign {
		if strings.HasSuffix(ticker, suffix) {
			return "", errMarket
		}
	}
	return "US:stock:" + ticker, nil
}
