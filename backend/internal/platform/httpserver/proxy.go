package httpserver

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
)

// NewProxy forwards a request unchanged (method, path, query, headers including Authorization, body) to an upstream on
// this machine and streams the response back as it arrives. An upstream that cannot be reached is a 502
// {"error":"upstream_unavailable"}.
func NewProxy(target *url.URL) *httputil.ReverseProxy {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil // upstreams are on this machine; HTTP_PROXY is for outbound data sources
	transport.DisableCompression = true
	return &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			r.Out.URL.RawQuery = r.In.URL.RawQuery // as the client wrote it; the upstream parses it
		},
		Transport:     transport,
		FlushInterval: -1, // flush every write: SSE frames reach the browser one by one
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(err, context.Canceled) || errors.Is(r.Context().Err(), context.Canceled) {
				return // the client left before the upstream answered; nobody is listening
			}
			slog.Warn("upstream unavailable", "upstream", target.Redacted(), "path", r.URL.Path, "error", err)
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, `{"error":"upstream_unavailable"}`)
		},
	}
}
