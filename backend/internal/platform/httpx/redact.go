package httpx

import (
	"os"
	"regexp"
	"strings"
)

// reasonMax is how many characters of a failure reason are stored.
const reasonMax = 300

var webhook = regexp.MustCompile(`/api/webhooks/\d+/[\w-]+`)

// SanitizeReason replaces the FRED key and keeps the first 300 characters (core/redact.py sanitize_reason).
func SanitizeReason(text string) string {
	if key := os.Getenv("FRED_API_KEY"); key != "" {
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
