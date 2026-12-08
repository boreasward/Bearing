package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"golang.org/x/net/http/httpproxy"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

// Webhooks is where the channels are and how they are reached. The addresses carry credentials: never log them.
type Webhooks struct {
	Signals, Earnings string
	Proxy             httpproxy.Config
}

// WebhooksFrom takes notify.webhooks of the configuration, else DISCORD_WEBHOOK_SIGNALS / DISCORD_WEBHOOK_EARNINGS.
// env reads the process environment with the repository's .env behind it, as Python's load_dotenv leaves it; the
// proxy variables are read from it too, the lower-case name first, as requests does.
func WebhooksFrom(cfg config.Assistant, env func(string) string) Webhooks {
	address := func(channel Channel, key string) string {
		if value := cfg.Webhooks[string(channel)]; value != "" {
			return value
		}
		return env(key)
	}
	first := func(keys ...string) string {
		for _, key := range keys {
			if value := env(key); value != "" {
				return value
			}
		}
		return ""
	}
	return Webhooks{
		Signals:  address(Signals, "DISCORD_WEBHOOK_SIGNALS"),
		Earnings: address(Earnings, "DISCORD_WEBHOOK_EARNINGS"),
		Proxy: httpproxy.Config{
			HTTPProxy:  first("http_proxy", "HTTP_PROXY", "all_proxy", "ALL_PROXY"),
			HTTPSProxy: first("https_proxy", "HTTPS_PROXY", "all_proxy", "ALL_PROXY"),
			NoProxy:    first("no_proxy", "NO_PROXY"),
		},
	}
}

// totalTimeout is how long one attempt may take; fetch-1's 30 s.
var totalTimeout = httpx.Default().Total

type discord struct {
	addresses map[Channel]string
	policy    httpx.Policy
	client    *http.Client
	sleep     func(time.Duration)
}

// NewDiscord posts to the webhooks under fetch-1 with retry_post=False: a push is not idempotent, so it is sent again
// only when the connection was never made or Discord answered 429. A nil sleep waits for real.
func NewDiscord(w Webhooks, sleep func(time.Duration)) Sender {
	policy := httpx.Default()
	policy.Total, policy.UnsentOnly = totalTimeout, true
	client := httpx.NewClient(policy)
	proxy := w.Proxy.ProxyFunc()
	client.Transport.(*http.Transport).Proxy = func(r *http.Request) (*url.URL, error) { return proxy(r.URL) }
	for _, address := range []string{w.Signals, w.Earnings} {
		if parsed, err := url.Parse(address); err == nil && len(parsed.Path) > 1 {
			httpx.Secret(address) // whatever is stored or logged from here on
		}
	}
	return &discord{addresses: map[Channel]string{Signals: w.Signals, Earnings: w.Earnings}, policy: policy,
		client: client, sleep: sleep}
}

// Send posts one message. 200 and 204 are success. The error never repeats the address.
func (d *discord) Send(ctx context.Context, channel Channel, payload map[string]any) error {
	address := d.addresses[channel]
	if address == "" {
		return fmt.Errorf("no webhook is configured for the %s channel", channel)
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = httpx.Fetch(ctx, "discord:"+string(channel), func() (struct{}, error) {
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(body))
		if err != nil { // the text of this one repeats the address
			return struct{}{}, httpx.NewError("the webhook address cannot be used", httpx.Other)
		}
		request.Header.Set("Content-Type", "application/json")
		response, err := d.client.Do(request)
		if err != nil {
			return struct{}{}, err
		}
		defer response.Body.Close()
		if response.StatusCode == http.StatusOK || response.StatusCode == http.StatusNoContent {
			return struct{}{}, nil
		}
		answered, _ := io.ReadAll(io.LimitReader(response.Body, 2048))
		return struct{}{}, httpx.StatusError(response.StatusCode,
			fmt.Sprintf("Discord send failed: %d %s", response.StatusCode, answered), response.Header.Get("Retry-After"))
	}, d.policy, d.sleep)
	return err
}
