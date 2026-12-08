package fred_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/fred"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func client(key string, transport roundTrip) *fred.Client {
	return &fred.Client{APIKey: key, Sleep: func(time.Duration) {}, HTTP: &http.Client{Transport: transport}}
}

func TestNoKeyNoRequest(t *testing.T) {
	c := client("", func(*http.Request) (*http.Response, error) {
		t.Error("nothing may be sent")
		return nil, errors.New("sent")
	})
	_, _, err := c.Series(context.Background(), "T10Y2Y", time.Now(), time.Now())
	if err == nil || err.Error() != "FRED 未配置：缺少环境变量 FRED_API_KEY" {
		t.Errorf("err = %v", err)
	}
}

// A transport error carries the whole URL, key included.
func TestTheKeyNeverReachesAnError(t *testing.T) {
	c := client("fixture-key", func(r *http.Request) (*http.Response, error) {
		return nil, errors.New("proxy refused " + r.URL.String())
	})
	_, _, err := c.Series(context.Background(), "T10Y2Y", time.Now(), time.Now())
	if err == nil || strings.Contains(err.Error(), "fixture-key") {
		t.Errorf("err = %v", err)
	}
	c = client("fixture-key", func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{},
			Body: io.NopCloser(strings.NewReader(`{"observations": [{"date": "bad", "value": "1"}]}`))}, nil
	})
	if _, _, err := c.Series(context.Background(), "T10Y2Y", time.Now(), time.Now()); err == nil {
		t.Error("an observation without a date was accepted")
	}
}
