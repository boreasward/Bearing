package identity

import "regexp"

var toolTicker = regexp.MustCompile(`^[A-Z][A-Z0-9.\-]{0,9}$`)

// Ticker is toolsurface.validation.normalize_ticker: the symbol upper-cased and stripped; ok is false for anything that
// has not the shape of a ticker.
func Ticker(value string) (ticker string, ok bool) {
	ticker = NormalizeTicker(value)
	if !toolTicker.MatchString(ticker) {
		return "", false
	}
	return ticker, true
}
