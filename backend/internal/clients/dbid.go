package clients

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// probeTimeout bounds the questions asked before a run: they are answered from memory or by one small query.
const probeTimeout = 5 * time.Second

func probe(ctx context.Context, baseURL, path string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+path, nil)
	if err != nil {
		return nil, err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		return nil, &StatusError{Status: response.StatusCode, ContentType: response.Header.Get("Content-Type"), Body: body}
	}
	return body, nil
}

// Healthy asks the service at baseURL whether it answers.
func Healthy(ctx context.Context, baseURL string) error {
	_, err := probe(ctx, baseURL, "/internal/healthz")
	return err
}

// Fingerprint asks the service which database it is on (db.Fingerprint of its connection).
func Fingerprint(ctx context.Context, baseURL string) (string, error) {
	body, err := probe(ctx, baseURL, "/internal/dbid")
	if err != nil {
		return "", err
	}
	var out struct {
		Fingerprint string `json:"fingerprint"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.Fingerprint == "" {
		return "", fmt.Errorf("dbid: not a fingerprint: %.100s", body)
	}
	return out.Fingerprint, nil
}
