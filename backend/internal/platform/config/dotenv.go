package config

import (
	"regexp"
	"strings"
)

// The grammar follows python-dotenv's parser (the Python services call load_dotenv): an optional "export " prefix, an
// unquoted or single-quoted key, "=", then a single-quoted, double-quoted or unquoted value. In an unquoted value only
// whitespace followed by # starts a comment, so "p$W0RD#x" stays literal. A bare $VAR is never expanded; ${VAR} and
// ${VAR:-default} are (python-dotenv's interpolate=True), looking first at the process environment, then at the
// variables the file defined earlier.
var (
	reMultilineSpace = regexp.MustCompile(`^\s*`)
	reExport         = regexp.MustCompile(`^(?:export[^\S\r\n]+)?`)
	reSpace          = regexp.MustCompile(`^[^\S\r\n]*`)
	reUnquotedKey    = regexp.MustCompile(`^([^=\#\s]+)`)
	reSingleKey      = regexp.MustCompile(`^'([^']+)'`)
	reEqual          = regexp.MustCompile(`^=[^\S\r\n]*`)
	reSingleValue    = regexp.MustCompile(`^'((?:\\'|[^'])*)'`)
	reDoubleValue    = regexp.MustCompile(`^"((?:\\"|[^"])*)"`)
	reUnquotedValue  = regexp.MustCompile(`^([^\r\n]*)`)
	reTrailComment   = regexp.MustCompile(`\s+#.*`)
	reComment        = regexp.MustCompile(`^(?:[^\S\r\n]*#[^\r\n]*)?`)
	reEndOfLine      = regexp.MustCompile(`^[^\S\r\n]*(?:\r\n|\n|\r|$)`)
	reRestOfLine     = regexp.MustCompile(`^[^\r\n]*`)
	reSingleEscape   = regexp.MustCompile(`\\[\\']`)
	reDoubleEscape   = regexp.MustCompile(`\\[\\'"abfnrtv]`)
	reVariable       = regexp.MustCompile(`\$\{([^}:]*)(?::-([^}]*))?\}`)
)

var doubleEscapes = map[byte]string{
	'\\': `\`, '\'': `'`, '"': `"`, 'a': "\a", 'b': "\b", 'f': "\f", 'n': "\n", 'r': "\r", 't': "\t", 'v': "\v",
}

// parseDotenv returns the variables src defines. lookup reads the process environment; it may be nil. A malformed
// line is skipped, as python-dotenv does. The lines are resolved in order, so a reference to a repeated key sees the
// value it had at that line; a key last written without "=" defines nothing.
func parseDotenv(src string, lookup func(string) (string, bool)) map[string]string {
	values := map[string]*string{} // nil: written without "="
	expand := func(raw string) string {
		return reVariable.ReplaceAllStringFunc(raw, func(match string) string {
			parts := reVariable.FindStringSubmatch(match)
			name, fallback := parts[1], parts[2]
			if lookup != nil {
				if v, found := lookup(name); found {
					return v
				}
			}
			if v, found := values[name]; found {
				if v == nil {
					return ""
				}
				return *v
			}
			return fallback
		})
	}
	rest := src
	for rest != "" {
		var key, value string
		var hasKey, hasValue bool
		key, value, hasKey, hasValue, rest, _ = parseBinding(rest)
		switch {
		case !hasKey:
		case hasValue:
			expanded := expand(value)
			values[key] = &expanded
		default:
			values[key] = nil
		}
	}

	resolved := map[string]string{}
	for key, value := range values {
		if value != nil {
			resolved[key] = *value
		}
	}
	return resolved
}

// parseBinding reads one line (or one quoted multi-line value). It returns what is left of src.
func parseBinding(src string) (key, value string, hasKey, hasValue bool, rest string, ok bool) {
	cut := func(re *regexp.Regexp, s string) (string, string) {
		m := re.FindString(s)
		return m, s[len(m):]
	}
	_, s := cut(reMultilineSpace, src)
	if s == "" {
		return "", "", false, false, "", true
	}
	_, s = cut(reExport, s)
	// key
	switch {
	case strings.HasPrefix(s, "#"):
		_, s = cut(reRestOfLine, s)
		return "", "", false, false, s, true
	case strings.HasPrefix(s, "'"):
		m := reSingleKey.FindStringSubmatch(s)
		if m == nil {
			return skipLine(s)
		}
		key, s = m[1], s[len(m[0]):]
	default:
		m := reUnquotedKey.FindStringSubmatch(s)
		if m == nil {
			return skipLine(s)
		}
		key, s = m[1], s[len(m[0]):]
	}
	_, s = cut(reSpace, s)
	if strings.HasPrefix(s, "=") {
		_, s = cut(reEqual, s)
		var good bool
		value, s, good = parseValue(s)
		if !good {
			return skipLine(s)
		}
		hasValue = true
	}
	_, s = cut(reComment, s)
	end := reEndOfLine.FindString(s)
	if end == "" && s != "" {
		return skipLine(s)
	}
	return key, value, true, hasValue, s[len(end):], true
}

func skipLine(s string) (string, string, bool, bool, string, bool) {
	line := reRestOfLine.FindString(s)
	return "", "", false, false, s[len(line):], false
}

func parseValue(s string) (value, rest string, ok bool) {
	switch {
	case strings.HasPrefix(s, "'"):
		m := reSingleValue.FindStringSubmatch(s)
		if m == nil {
			return "", s, false
		}
		return reSingleEscape.ReplaceAllStringFunc(m[1], func(e string) string { return e[1:] }), s[len(m[0]):], true
	case strings.HasPrefix(s, `"`):
		m := reDoubleValue.FindStringSubmatch(s)
		if m == nil {
			return "", s, false
		}
		decoded := reDoubleEscape.ReplaceAllStringFunc(m[1], func(e string) string { return doubleEscapes[e[1]] })
		return decoded, s[len(m[0]):], true
	case s == "" || s[0] == '\n' || s[0] == '\r':
		return "", s, true
	}
	m := reUnquotedValue.FindStringSubmatch(s)
	return strings.TrimRight(reTrailComment.ReplaceAllString(m[1], ""), " \t\r\n\f\v"), s[len(m[0]):], true
}
