// Package identity is the US security identity shared by both services (data/identity.py).
package identity

import (
	"errors"
	"regexp"
	"strings"
)

var (
	usTicker  = regexp.MustCompile(`^[A-Z][A-Z0-9]{0,9}(?:[.-][A-Z])?$`)
	foreign   = []string{".SH", ".SZ", ".BJ", ".HK"}
	errTicker = errors.New("Invalid US stock ticker")
	errMarket = errors.New("Non-US stock identity")
)

// StockID is stock_id(): the security_id of us_research_observations.
func StockID(ticker string) (string, error) {
	ticker = strings.ToUpper(strings.TrimSpace(ticker))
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
