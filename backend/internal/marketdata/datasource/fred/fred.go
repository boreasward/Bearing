// Package fred reads FRED observations (data/adapters/fred.py). The API key comes only from the configuration and
// never appears in an error.
package fred

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

const observationsURL = "https://api.stlouisfed.org/fred/series/observations"

// ErrNotConfigured: without a key no request is made and nothing is stored.
var ErrNotConfigured = errors.New("FRED 未配置：缺少环境变量 FRED_API_KEY")

// Client reads one series. HTTP nil means a client of the fetch policy.
type Client struct {
	APIKey string
	HTTP   *http.Client
	Sleep  func(time.Duration)
}

// Observation is one published value.
type Observation struct {
	Date  time.Time
	Value decimal.Decimal
}

func (c *Client) redact(text string) string {
	for _, secret := range []string{c.APIKey, url.QueryEscape(c.APIKey)} {
		text = strings.ReplaceAll(text, secret, "***")
	}
	return text
}

// Series returns the observations in [start, end], oldest first, without the "." and unreadable values.
func (c *Client) Series(ctx context.Context, series string, start, end time.Time) ([]Observation, []httpx.Attempt, error) {
	if c.APIKey == "" {
		return nil, nil, ErrNotConfigured
	}
	var answer map[string]json.RawMessage
	attempts, err := httpx.GetJSON(ctx, observationsURL, &answer, httpx.Request{
		Params: url.Values{"series_id": {series}, "api_key": {c.APIKey}, "file_type": {"json"},
			"observation_start": {start.Format(time.DateOnly)}, "observation_end": {end.Format(time.DateOnly)}},
		Target: series, Sleep: c.Sleep, Redact: c.redact, Client: c.HTTP,
	})
	var failure *httpx.Error
	if errors.As(err, &failure) {
		status := "None"
		if failure.Status != 0 {
			status = fmt.Sprint(failure.Status)
		}
		return nil, attempts, &httpx.Error{Message: c.redact("FRED 请求失败：HTTP " + status + " " + failure.Error()),
			Kind: failure.Kind, Status: failure.Status, Attempts: failure.Attempts, Target: series}
	}
	if err != nil {
		return nil, attempts, errors.New(c.redact(err.Error()))
	}
	var observations []struct {
		Date  string  `json:"date"`
		Value *string `json:"value"`
	}
	raw, found := answer["observations"]
	if !found || json.Unmarshal(raw, &observations) != nil {
		return nil, attempts, errors.New("FRED 响应缺少 observations：" + series)
	}
	out := []Observation{}
	for _, o := range observations {
		if o.Value == nil || *o.Value == "." {
			continue
		}
		value, err := decimal.NewFromString(strings.TrimSpace(*o.Value))
		if err != nil {
			continue
		}
		day, err := time.Parse(time.DateOnly, o.Date)
		if err != nil {
			return nil, attempts, fmt.Errorf("Invalid isoformat string: '%s'", o.Date)
		}
		out = append(out, Observation{Date: day, Value: value})
	}
	slices.SortStableFunc(out, func(a, b Observation) int { return a.Date.Compare(b.Date) })
	return out, attempts, nil
}
