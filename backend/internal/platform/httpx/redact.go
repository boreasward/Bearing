package httpx

import (
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
)

// reasonMax is how many characters of a failure reason are stored.
const reasonMax = 300

var webhook = regexp.MustCompile(`/api/webhooks/\d+/[\w-]+`)

var configured struct {
	sync.RWMutex
	keys map[string]bool
}

// Secret makes every later SanitizeReason scrub the value, in the forms it can take in a text: as it is and as it is
// written in a query string. Python's keys are all in the process environment; one that came from .env is not.
func Secret(value string) {
	if value == "" {
		return
	}
	configured.Lock()
	defer configured.Unlock()
	if configured.keys == nil {
		configured.keys = map[string]bool{}
	}
	configured.keys[value], configured.keys[url.QueryEscape(value)] = true, true
}

// SanitizeReason replaces the FRED key and keeps the first 300 characters (core/redact.py sanitize_reason).
func SanitizeReason(text string) string {
	if key := os.Getenv("FRED_API_KEY"); key != "" {
		text = strings.ReplaceAll(text, key, "***")
	}
	configured.RLock()
	defer configured.RUnlock()
	for key := range configured.keys {
		text = strings.ReplaceAll(text, key, "***")
	}
	return truncate(text, reasonMax)
}

func clean(text string) string {
	return SanitizeReason(webhook.ReplaceAllString(text, "/api/webhooks/<redacted>"))
}

// truncate keeps the first n characters, as slicing a Python string does.
func truncate(text string, n int) string {
	count := 0
	for i := range text {
		if count == n {
			return text[:i]
		}
		count++
	}
	return text
}
