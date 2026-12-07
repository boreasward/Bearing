// Package nasdaq reads the next earnings date from Nasdaq's undocumented analyst endpoint
// (data/sources/nasdaq.py): the backup of the Yahoo calendar.
package nasdaq

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

const (
	baseURL = "https://api.nasdaq.com"
	// the endpoint answers browsers only
	userAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 " +
		"(KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36"
	accept = "application/json, text/plain, */*"
)

var (
	datePattern = regexp.MustCompile(`(?i)\b(Jan(?:uary)?|Feb(?:ruary)?|Mar(?:ch)?|Apr(?:il)?|May|Jun(?:e)?|` +
		`Jul(?:y)?|Aug(?:ust)?|Sep(?:tember)?|Oct(?:ober)?|Nov(?:ember)?|Dec(?:ember)?)\s+([0-9]{1,2}),\s+([0-9]{4})\b`)
	months = map[string]time.Month{"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6, "jul": 7, "aug": 8,
		"sep": 9, "oct": 10, "nov": 11, "dec": 12}
)

// Client asks Nasdaq; the zero value uses the real endpoint. It never retries.
type Client struct{ BaseURL string }

// EarningsDate is the earliest announced date on or after today, nil when the answer names none.
func (c *Client) EarningsDate(ctx context.Context, ticker string, today time.Time) (*time.Time, error) {
	ticker = strings.ToUpper(ticker)
	target := "earnings:" + ticker
	base := c.BaseURL
	if base == "" {
		base = baseURL
	}
	fail := func(message string, kind httpx.Kind, status int) error {
		return &httpx.Error{Message: message, Kind: kind, Status: status, Target: target}
	}
	client := httpx.NewClient(httpx.Once())
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	defer client.CloseIdleConnections()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/analyst/"+ticker+"/earnings-date", nil)
	if err != nil {
		return nil, fail("Nasdaq 请求失败", httpx.Other, 0)
	}
	request.Header.Set("User-Agent", userAgent)
	request.Header.Set("Accept", accept)
	response, err := client.Do(request)
	var body []byte
	if err == nil {
		defer response.Body.Close() //nolint:errcheck // read below
		body, err = io.ReadAll(response.Body)
	}
	if err != nil {
		kind, status := httpx.Classify(err)
		return nil, fail("Nasdaq 请求失败", kind, status)
	}
	if response.StatusCode != http.StatusOK {
		return nil, httpx.StatusError(response.StatusCode, fmt.Sprintf("Nasdaq HTTP %d", response.StatusCode),
			response.Header.Get("Retry-After"))
	}
	invalid := fail("Nasdaq 财报日 JSON 或日期无效", httpx.Parse, 0)
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil || payload == nil {
		return nil, invalid
	}
	if status, ok := payload["status"].(map[string]any); ok {
		if code, ok := status["rCode"].(float64); ok && code >= 400 && code == float64(int(code)) {
			return nil, httpx.StatusError(int(code), fmt.Sprintf("Nasdaq API %d", int(code)), "")
		}
	}
	announcement := ""
	if data := payload["data"]; data != nil {
		fields, ok := data.(map[string]any)
		if !ok {
			return nil, invalid
		}
		if text := fields["announcement"]; text != nil {
			if announcement, ok = text.(string); !ok {
				return nil, invalid
			}
		}
	}
	floor := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	var earliest *time.Time
	for _, match := range datePattern.FindAllStringSubmatch(announcement, -1) {
		month := months[strings.ToLower(match[1][:3])]
		day, _ := strconv.Atoi(match[2])
		year, _ := strconv.Atoi(match[3])
		value := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
		if value.Day() != day || value.Month() != month || year < 1 {
			return nil, invalid
		}
		if !value.Before(floor) && (earliest == nil || value.Before(*earliest)) {
			earliest = &value
		}
	}
	return earliest, nil
}
