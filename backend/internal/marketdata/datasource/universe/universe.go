// Package universe reads the screening range: a versioned, hand-maintained ticker list in config/universes/
// (data/adapters/universe.py). No network.
package universe

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"
)

// DefaultPath is the range file, relative to the repository root.
const DefaultPath = "config/universes/nasdaq100.json"

const (
	minTickers = 90
	maxTickers = 105
)

// The ticker rule of domain/identity, which a datasource may not import; a test holds the two together.
var (
	usTicker = regexp.MustCompile(`^[A-Z][A-Z0-9]{0,9}(?:[.-][A-Z])?$`)
	foreign  = []string{".SH", ".SZ", ".BJ", ".HK"}
)

// Range is one universe file.
type Range struct {
	Name    string
	AsOf    time.Time
	Source  string
	Tickers []string
}

// CheckTicker refuses anything that is not a US stock ticker.
func CheckTicker(ticker string) error {
	ticker = strings.ToUpper(strings.TrimSpace(ticker))
	if !usTicker.MatchString(ticker) {
		return errors.New("Invalid US stock ticker")
	}
	for _, suffix := range foreign {
		if strings.HasSuffix(ticker, suffix) {
			return errors.New("Non-US stock identity")
		}
	}
	return nil
}

// Load reads and validates the file at path.
func Load(path string) (Range, error) {
	content, err := os.ReadFile(path)
	var raw map[string]any
	if err == nil {
		err = json.Unmarshal(content, &raw)
	}
	if err != nil {
		return Range{}, fmt.Errorf("cannot read universe file %s: %w", path, err)
	}
	var out Range
	var asOf string
	for key, into := range map[string]*string{"name": &out.Name, "as_of": &asOf, "source": &out.Source} {
		value, found := raw[key]
		if !found {
			return Range{}, fmt.Errorf("universe file %s is malformed: %s", path, key)
		}
		*into = fmt.Sprint(value)
	}
	if out.AsOf, err = time.Parse(time.DateOnly, asOf); err != nil {
		return Range{}, fmt.Errorf("universe file %s is malformed: %w", path, err)
	}
	listed, found := raw["tickers"]
	if !found {
		return Range{}, fmt.Errorf("universe file %s is malformed: tickers", path)
	}
	items, ok := listed.([]any)
	if !ok || len(items) == 0 {
		return Range{}, fmt.Errorf("universe file %s: tickers must be a non-empty list", path)
	}
	seen := map[string]bool{}
	for _, item := range items {
		ticker := fmt.Sprint(item)
		if err := CheckTicker(ticker); err != nil {
			return Range{}, fmt.Errorf("universe %s: ticker '%s': %w", out.Name, ticker, err)
		}
		ticker = strings.ToUpper(strings.TrimSpace(ticker))
		if !seen[ticker] {
			seen[ticker] = true
			out.Tickers = append(out.Tickers, ticker)
		}
	}
	if n := len(out.Tickers); n < minTickers || n > maxTickers {
		return Range{}, fmt.Errorf("universe %s: %d tickers after dedup, need %d..%d", out.Name, n, minTickers, maxTickers)
	}
	return out, nil
}
