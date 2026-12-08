package yahoo

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/wnjoon/go-yfinance/pkg/client"
	"github.com/wnjoon/go-yfinance/pkg/models"
)

const quoteSummaryURL = "https://query2.finance.yahoo.com/v10/finance/quoteSummary/"

// parseCalendar reads the earnings dates of a calendarEvents answer. A date is a number or {"raw": number}.
func parseCalendar(body string) (*models.Calendar, error) {
	var answer struct {
		QuoteSummary *struct {
			Result []struct {
				CalendarEvents *struct {
					Earnings struct {
						EarningsDate []json.RawMessage `json:"earningsDate"`
					} `json:"earnings"`
				} `json:"calendarEvents"`
			} `json:"result"`
		} `json:"quoteSummary"`
	}
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		return nil, client.WrapInvalidResponseError(err)
	}
	switch {
	case answer.QuoteSummary == nil:
		return nil, fmt.Errorf("invalid response: missing quoteSummary")
	case len(answer.QuoteSummary.Result) == 0:
		return nil, fmt.Errorf("invalid response: missing result")
	case answer.QuoteSummary.Result[0].CalendarEvents == nil:
		return nil, fmt.Errorf("calendarEvents not found")
	}
	calendar := &models.Calendar{}
	for _, value := range answer.QuoteSummary.Result[0].CalendarEvents.Earnings.EarningsDate {
		if stamp := timestamp(value); stamp > 0 {
			calendar.EarningsDate = append(calendar.EarningsDate, time.Unix(int64(stamp), 0))
		}
	}
	return calendar, nil
}

func timestamp(value json.RawMessage) float64 {
	var number float64
	if json.Unmarshal(value, &number) == nil {
		return number
	}
	var wrapped struct {
		Raw float64 `json:"raw"`
	}
	if json.Unmarshal(value, &wrapped) == nil {
		return wrapped.Raw
	}
	return 0
}
