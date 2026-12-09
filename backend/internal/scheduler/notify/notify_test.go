package notify

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

// the only address these tests may send to
const fake = "127.0.0.1:8799"

const token = "SECRETtoken-123"
const signalsURL = "http://" + fake + "/api/webhooks/111/" + token

func TestChunkGolden(t *testing.T) {
	cases := golden.Cases(t, "notify", "chunk.")
	if len(cases) < 10 {
		t.Fatalf("%d cases", len(cases))
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			var in struct {
				Text  string
				Limit int
			}
			var want []string
			c.Decode(t, &in)
			if err := json.Unmarshal(c.Output, &want); err != nil {
				t.Fatal(err)
			}
			if got := Chunk(in.Text, in.Limit); !slices.Equal(got, want) {
				t.Errorf("%d parts %.80q, want %d parts %.80q", len(got), got, len(want), want)
			}
		})
	}
}

func TestRenderDiscordGolden(t *testing.T) {
	for _, c := range golden.Cases(t, "notify", "render_discord.") {
		t.Run(c.Name, func(t *testing.T) {
			var in Notification
			c.Decode(t, &in)
			got, err := json.Marshal(RenderDiscord(in))
			if err != nil {
				t.Fatal(err)
			}
			diffs, err := golden.Compare(c.Output, got)
			if err != nil || len(diffs) != 0 {
				t.Errorf("%v %v", diffs, err)
			}
		})
	}
}

type hit struct {
	path, body, contentType string
}

// server is the fake Discord: it answers what answer says for the n-th request, counted from 1.
func server(t *testing.T, answer func(n int, w http.ResponseWriter)) *[]hit {
	t.Helper()
	listener, err := net.Listen("tcp", fake)
	if err != nil {
		t.Fatalf("the fake Discord needs %s: %v", fake, err)
	}
	var mutex sync.Mutex
	var hits []hit
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mutex.Lock()
		hits = append(hits, hit{r.URL.Path, string(body), r.Header.Get("Content-Type")})
		n := len(hits)
		mutex.Unlock()
		answer(n, w)
	}))
	_ = s.Listener.Close()
	s.Listener = listener
	s.Start()
	t.Cleanup(s.Close)
	return &hits
}

// sender is NewDiscord with every connection checked: anything but the loopback fails the test.
func sender(t *testing.T, w Webhooks, slept *[]time.Duration) Sender {
	t.Helper()
	s := NewDiscord(w, func(d time.Duration) { *slept = append(*slept, d) })
	transport := s.(*discord).client.Transport.(*http.Transport)
	dial := transport.DialContext
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if host, _, _ := net.SplitHostPort(address); host != "127.0.0.1" {
			t.Errorf("a request went to %s", address)
		}
		return dial(ctx, network, address)
	}
	return s
}

func send(s Sender, content string) error {
	return s.Send(context.Background(), Signals, map[string]any{"content": content})
}

func TestDiscordRetryPolicy(t *testing.T) {
	t.Run("200 and 204 are success", func(t *testing.T) {
		hits := server(t, func(n int, w http.ResponseWriter) {
			if n == 2 {
				w.WriteHeader(http.StatusNoContent)
			}
		})
		var slept []time.Duration
		s := sender(t, Webhooks{Signals: signalsURL}, &slept)
		if err := send(s, "一"); err != nil {
			t.Fatal(err)
		}
		if err := send(s, "二"); err != nil {
			t.Fatal(err)
		}
		var body map[string]string
		if err := json.Unmarshal([]byte((*hits)[0].body), &body); err != nil || body["content"] != "一" ||
			(*hits)[0].contentType != "application/json" || (*hits)[0].path != "/api/webhooks/111/"+token {
			t.Errorf("%+v %v", (*hits)[0], err)
		}
		if len(*hits) != 2 || len(slept) != 0 {
			t.Errorf("%d requests, slept %v", len(*hits), slept)
		}
	})
	t.Run("429 is retried and Retry-After is capped by the backoff", func(t *testing.T) {
		hits := server(t, func(_ int, w http.ResponseWriter) {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusTooManyRequests)
		})
		var slept []time.Duration
		err := send(sender(t, Webhooks{Signals: signalsURL}, &slept), "x")
		if err == nil || len(*hits) != 3 || !slices.Equal(slept, []time.Duration{2 * time.Second, 8 * time.Second}) {
			t.Errorf("%v: %d requests, slept %v", err, len(*hits), slept)
		}
		clean(t, err)
	})
	t.Run("a 5xx is not sent again", func(t *testing.T) {
		hits := server(t, func(_ int, w http.ResponseWriter) {
			http.Error(w, "boom at "+signalsURL, http.StatusInternalServerError)
		})
		var slept []time.Duration
		err := send(sender(t, Webhooks{Signals: signalsURL}, &slept), "x")
		if err == nil || !strings.Contains(err.Error(), "Discord send failed: 500") || len(*hits) != 1 || len(slept) != 0 {
			t.Errorf("%v: %d requests, slept %v", err, len(*hits), slept)
		}
		clean(t, err)
	})
	t.Run("an answer that does not come is not asked for again", func(t *testing.T) {
		release := make(chan struct{})
		hits := server(t, func(int, http.ResponseWriter) { <-release })
		t.Cleanup(func() { close(release) })
		defer func(was time.Duration) { totalTimeout = was }(totalTimeout)
		totalTimeout = 200 * time.Millisecond
		var slept []time.Duration
		err := send(sender(t, Webhooks{Signals: signalsURL}, &slept), "x")
		if err == nil || len(*hits) != 1 || len(slept) != 0 {
			t.Errorf("%v: %d requests, slept %v", err, len(*hits), slept)
		}
		clean(t, err)
	})
	t.Run("a connection that was never made is retried", func(t *testing.T) {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		address := listener.Addr().String()
		_ = listener.Close()
		var slept []time.Duration
		err = send(sender(t, Webhooks{Signals: "http://" + address + "/api/webhooks/111/" + token}, &slept), "x")
		if err == nil || !slices.Equal(slept, []time.Duration{2 * time.Second, 8 * time.Second}) {
			t.Errorf("%v, slept %v", err, slept)
		}
		clean(t, err)
	})
	t.Run("a channel without an address is an error", func(t *testing.T) {
		var slept []time.Duration
		if err := send(sender(t, Webhooks{}, &slept), "x"); err == nil || len(slept) != 0 {
			t.Errorf("%v %v", err, slept)
		}
	})
}

// clean fails when an error repeats the webhook.
func clean(t *testing.T, err error) {
	t.Helper()
	if err != nil && strings.Contains(err.Error(), token) {
		t.Errorf("the error carries the webhook token: %v", err)
	}
}

func TestSendTextStopsAtTheFirstFailure(t *testing.T) {
	hits := server(t, func(n int, w http.ResponseWriter) {
		if n == 2 {
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	var slept []time.Duration
	err := SendText(context.Background(), sender(t, Webhooks{Signals: signalsURL}, &slept), Signals, strings.Repeat("a", 4000))
	if err == nil || len(*hits) != 2 {
		t.Errorf("%v: %d requests", err, len(*hits))
	}
}

func TestWebhooksPrecedence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"notify": {"webhooks": {"signals": "http://configured", "other": 5}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadAssistant(path)
	if err != nil {
		t.Fatal(err)
	}
	environment := map[string]string{
		"DISCORD_WEBHOOK_SIGNALS": "http://env-signals", "DISCORD_WEBHOOK_EARNINGS": "http://env-earnings",
		"HTTPS_PROXY": "http://upper:1", "no_proxy": "example.test", "HTTP_PROXY": "http://plain:2", "https_proxy": "http://lower:3",
	}
	w := WebhooksFrom(cfg, environment)
	if w.Signals != "http://configured" || w.Earnings != "http://env-earnings" {
		t.Errorf("%+v", w)
	}
	// as requests reads the proxies: the lower-case name wins
	if got := proxyOf(t, w, "https://discord.com/x"); got != "http://lower:3" {
		t.Errorf("https through %q", got)
	}
	if got := proxyOf(t, w, "http://discord.com/x"); got != "http://plain:2" {
		t.Errorf("http through %q", got)
	}
	if got := proxyOf(t, w, "https://example.test/x"); got != "" {
		t.Errorf("no_proxy host through %q", got)
	}
	empty := WebhooksFrom(config.DefaultAssistant(), environment)
	if empty.Signals != "http://env-signals" {
		t.Errorf("%+v", empty)
	}
	// with no proxy variable at all the system's settings are taken, as requests does on macOS
	before := httpx.System
	defer func() { httpx.System = before }()
	httpx.System = func() httpx.SystemSettings { return httpx.SystemSettings{HTTPS: "http://system:4"} }
	system := WebhooksFrom(config.DefaultAssistant(), map[string]string{"DISCORD_WEBHOOK_SIGNALS": "https://discord.com/x"})
	if got := proxyOf(t, system, "https://discord.com/x"); got != "http://system:4" {
		t.Errorf("https through %q", got)
	}
}

func proxyOf(t *testing.T, w Webhooks, address string) string {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, address, nil)
	if err != nil {
		t.Fatal(err)
	}
	proxy, err := w.Proxy(request)
	if err != nil {
		t.Fatal(err)
	}
	if proxy == nil {
		return ""
	}
	return proxy.String()
}

func TestSinksWriteSegments(t *testing.T) {
	text := strings.Repeat("甲", 1900) + "\n乙"
	path := filepath.Join(t.TempDir(), "sink", "push.jsonl")
	memory := &MemorySink{}
	for _, s := range []Sender{FileSink{Path: path}, memory} {
		if err := SendText(context.Background(), s, Signals, text); err != nil {
			t.Fatal(err)
		}
	}
	written, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"channel":"signals","content":"` + strings.Repeat("甲", 1900) + "\"}\n" + `{"channel":"signals","content":"乙"}` + "\n"
	if string(written) != want {
		t.Errorf("file %.100s…", written)
	}
	if len(memory.Messages) != 2 || memory.Messages[1] != (Message{Channel: Signals, Content: "乙"}) {
		t.Errorf("memory %d", len(memory.Messages))
	}
}
