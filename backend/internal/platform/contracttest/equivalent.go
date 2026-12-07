package contracttest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var uuidShape = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// Normalize applies to a decoded response the same blanking rules as scripts/contracts/export_http.py: a string under
// a key that ends in _at (or is generated_at or now) becomes "<ts>", a string that is a UUID becomes "<uuid>", and the
// text of a FastAPI validation error is cut at its first blank line (what follows is a Python source path).
func Normalize(value any, key string) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for name, item := range v {
			out[name] = Normalize(item, name)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = Normalize(item, key)
		}
		return out
	case string:
		if key == "error" && strings.HasPrefix(v, "invalid request:") {
			before, _, _ := strings.Cut(v, "\n\n")
			return before
		}
		if strings.HasSuffix(key, "_at") || key == "generated_at" || key == "now" {
			return "<ts>"
		}
		if uuidShape.MatchString(v) {
			return "<uuid>"
		}
	}
	return value
}

func decode(data []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	if decoder.More() {
		return nil, fmt.Errorf("trailing data after the JSON value")
	}
	return value, nil
}

// Equivalent returns nil when got means what want means, else a description of the first differences. want is the
// body of a snapshot, got the body of a response; both are normalised first. Objects must have the same keys;
// strings, booleans and null must be identical; numbers are equal when their values are (1.50 and 1.5 are);
// arrays must have the same length and order. A string where the snapshot has a number (or the reverse) is a
// difference.
func Equivalent(want, got []byte) error { return diff(want, got, Normalize) }

// Exact is Equivalent without the blanking of timestamps and UUIDs: golden files are compared with it.
func Exact(want, got []byte) error {
	return diff(want, got, func(value any, _ string) any { return value })
}

func diff(want, got []byte, normalize func(any, string) any) error {
	w, err := decode(want)
	if err != nil {
		return fmt.Errorf("snapshot body: %w", err)
	}
	g, err := decode(got)
	if err != nil {
		return fmt.Errorf("response body: %w (%q)", err, truncate(string(got)))
	}
	var diffs []string
	compare(normalize(w, ""), normalize(g, ""), "$", &diffs)
	if len(diffs) == 0 {
		return nil
	}
	const most = 12
	more := ""
	if len(diffs) > most {
		more = fmt.Sprintf("\n… and %d more", len(diffs)-most)
		diffs = diffs[:most]
	}
	return fmt.Errorf("%s%s", strings.Join(diffs, "\n"), more)
}

func compare(want, got any, path string, diffs *[]string) {
	add := func(format string, args ...any) { *diffs = append(*diffs, path+": "+fmt.Sprintf(format, args...)) }
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			add("want an object, got %s", describe(got))
			return
		}
		keys := make([]string, 0, len(w))
		for key := range w {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			if _, present := g[key]; !present {
				add("missing key %q", key)
				continue
			}
			compare(w[key], g[key], path+"."+key, diffs)
		}
		var extra []string
		for key := range g {
			if _, present := w[key]; !present {
				extra = append(extra, key)
			}
		}
		sort.Strings(extra)
		for _, key := range extra {
			add("unexpected key %q", key)
		}
	case []any:
		g, ok := got.([]any)
		if !ok {
			add("want an array, got %s", describe(got))
			return
		}
		if len(w) != len(g) {
			add("want %d elements, got %d", len(w), len(g))
			return
		}
		for i := range w {
			compare(w[i], g[i], fmt.Sprintf("%s[%d]", path, i), diffs)
		}
	case json.Number:
		g, ok := got.(json.Number)
		if !ok {
			add("want the number %s, got %s", w, describe(got))
			return
		}
		a, okA := new(big.Rat).SetString(w.String())
		b, okB := new(big.Rat).SetString(g.String())
		if !okA || !okB || a.Cmp(b) != 0 {
			add("want %s, got %s", w, g)
		}
	case string:
		g, ok := got.(string)
		if !ok {
			add("want the string %q, got %s", truncate(w), describe(got))
		} else if g != w {
			add("want %q, got %q", truncate(w), truncate(g))
		}
	case bool:
		if g, ok := got.(bool); !ok || g != w {
			add("want %v, got %s", w, describe(got))
		}
	case nil:
		if got != nil {
			add("want null, got %s", describe(got))
		}
	}
}

func describe(value any) string {
	switch v := value.(type) {
	case nil:
		return "null"
	case string:
		return fmt.Sprintf("the string %q", truncate(v))
	case json.Number:
		return "the number " + v.String()
	case bool:
		return fmt.Sprintf("%v", v)
	case []any:
		return fmt.Sprintf("an array of %d", len(v))
	case map[string]any:
		return "an object"
	}
	return fmt.Sprintf("%T", value)
}

func truncate(s string) string {
	if len(s) > 120 {
		return s[:120] + "…"
	}
	return s
}

// AssertEquivalent fails the test unless the response (status and body) equals the snapshot.
func AssertEquivalent(t testing.TB, want Snap, status int, body []byte) {
	t.Helper()
	if status != want.Status {
		t.Errorf("%s: status %d, want %d; body %s", want.Name, status, want.Status, truncate(string(body)))
		return
	}
	if err := Equivalent(want.Body, body); err != nil {
		t.Errorf("%s (%s %s) differs from the snapshot:\n%v", want.Name, want.Request.Method, want.Target(), err)
	}
}
