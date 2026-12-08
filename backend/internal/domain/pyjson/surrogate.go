package pyjson

// A Python str can hold half a surrogate pair (json.loads makes one of a lone \ud800 escape). It has no UTF-8 form, so
// Python fails where such a string is encoded: as a parameter of a statement, or in an answer. A Go string carries it as
// the three bytes the half would take (ED A0..BF 80..BF), which are not valid UTF-8, until it reaches the same places.

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// surrogateAt is the surrogate written at s[i:], or 0.
func surrogateAt(s string, i int) rune {
	if i+2 < len(s) && s[i] == 0xed && s[i+1] >= 0xa0 && s[i+1] <= 0xbf && s[i+2]&0xc0 == 0x80 {
		return 0xd000 | rune(s[i+1]&0x3f)<<6 | rune(s[i+2]&0x3f)
	}
	return 0
}

// characters walks s as Python counts it: a surrogate is one character.
func characters(s string, each func(index, at int, surrogate rune)) (count int) {
	for at := 0; at < len(s); count++ {
		surrogate, size := surrogateAt(s, at), 3
		if surrogate == 0 {
			_, size = utf8.DecodeRuneInString(s[at:])
		}
		if each != nil {
			each(count, at, surrogate)
		}
		at += size
	}
	return count
}

// RuneCount is len(s) of the Python str.
func RuneCount(s string) int { return characters(s, nil) }

// Encodable is nil when s.encode("utf-8") would succeed, else its UnicodeEncodeError: the first run of surrogates.
func Encodable(s string) error {
	if !strings.Contains(s, "\xed") {
		return nil
	}
	first, last, char := -1, -1, rune(0)
	characters(s, func(index, _ int, surrogate rune) {
		switch {
		case surrogate == 0:
		case first < 0:
			first, last, char = index, index, surrogate
		case index == last+1:
			last = index
		}
	})
	switch {
	case first < 0:
		return nil
	case first == last:
		return fmt.Errorf("'utf-8' codec can't encode character '\\u%04x' in position %d: surrogates not allowed", char, first)
	}
	return errors.New("'utf-8' codec can't encode characters in position " + strconv.Itoa(first) + "-" +
		strconv.Itoa(last) + ": surrogates not allowed")
}

// Printable is s with each surrogate as U+FFFD, for a message that has to be sent although it quotes one.
func Printable(s string) string {
	if Encodable(s) == nil {
		return s
	}
	var out strings.Builder
	characters(s, func(_, at int, surrogate rune) {
		if surrogate != 0 {
			out.WriteRune(utf8.RuneError)
			return
		}
		_, size := utf8.DecodeRuneInString(s[at:])
		out.WriteString(s[at : at+size])
	})
	return out.String()
}

// mark stands for a lone surrogate while encoding/json, which would replace it, reads the document: a noncharacter and
// the four digits of the escape.
const mark = '﷐'

// DecodeKeepingSurrogates is Decode that keeps a lone surrogate escape as the surrogate.
func DecodeKeepingSurrogates(data []byte) (any, error) {
	marked, found := markLone(data)
	value, err := Decode(marked)
	if !found {
		return value, err
	}
	return unmark(value), err
}

// markLone rewrites the escapes of surrogates that are not half of a pair. A backslash only occurs inside a string of a
// JSON document.
func markLone(data []byte) ([]byte, bool) {
	escape := func(i int) (rune, bool) {
		if i+6 > len(data) || data[i] != '\\' || data[i+1] != 'u' {
			return 0, false
		}
		code, err := strconv.ParseUint(string(data[i+2:i+6]), 16, 32)
		return rune(code), err == nil
	}
	var out []byte
	copied := 0
	for i := 0; i < len(data); {
		if data[i] != '\\' {
			i++
			continue
		}
		code, ok := escape(i)
		switch {
		case !ok:
			i += 2 // another escape, its second character included
		case code < 0xd800 || code > 0xdfff:
			i += 6
		default:
			if low, ok := escape(i + 6); code < 0xdc00 && ok && low >= 0xdc00 && low <= 0xdfff {
				i += 12
				continue
			}
			out = utf8.AppendRune(append(out, data[copied:i]...), mark)
			out = append(out, data[i+2:i+6]...)
			i += 6
			copied = i
		}
	}
	if copied == 0 {
		return data, false
	}
	return append(out, data[copied:]...), true
}

func unmark(value any) any {
	switch v := value.(type) {
	case string:
		parts := strings.Split(v, string(mark))
		out := []byte(parts[0])
		for _, part := range parts[1:] {
			if len(part) >= 4 {
				if code, err := strconv.ParseUint(part[:4], 16, 32); err == nil && code >= 0xd800 && code <= 0xdfff {
					out = append(out, 0xed, 0x80|byte(code>>6&0x3f), 0x80|byte(code&0x3f))
					out = append(out, part[4:]...)
					continue
				}
			}
			out = append(utf8.AppendRune(out, mark), part...) // the noncharacter was the caller's own
		}
		return string(out)
	case []any:
		for i := range v {
			v[i] = unmark(v[i])
		}
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			out[unmark(key).(string)] = unmark(item)
		}
		return out
	}
	return value
}
