package clients

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHealth(t *testing.T) {
	for name, c := range map[string]struct {
		body string
		base *string
	}{
		"with the runtime directory": {`{"status":"ok","runtime_base":"/x/rt"}`, ptr("/x/rt")},
		"without the field":          {`{"status":"ok"}`, nil},
		"null":                       {`{"status":"ok","runtime_base":null}`, nil},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(c.body)) }))
			defer server.Close()
			got, err := Health(context.Background(), server.URL)
			if err != nil || got.Status != "ok" || (got.RuntimeBase == nil) != (c.base == nil) ||
				(c.base != nil && *got.RuntimeBase != *c.base) {
				t.Errorf("%+v %v", got, err)
			}
			if Healthy(context.Background(), server.URL) != nil {
				t.Error("Healthy fails on a healthy service")
			}
		})
	}
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) }))
	defer down.Close()
	if _, err := Health(context.Background(), down.URL); err == nil {
		t.Error("a 503 is healthy")
	}
	if Healthy(context.Background(), down.URL) == nil {
		t.Error("Healthy passes a 503")
	}
}

func ptr(s string) *string { return &s }
