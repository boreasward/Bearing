// What Python's json module says about a file it cannot parse: the pages hand that text to the user, so the Go side
// walks the text the way json.decoder does (3.11) and stops where it stops.
package config

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// DecodeError is json.JSONDecodeError of the configuration file; Error is str() of it. The pages answer it as a 400.
type DecodeError struct{ Message string }

func (e *DecodeError) Error() string { return e.Message }

// Fault is a failure Python does not turn into a refusal (OSError reading the file, TypeError on a document that is not
// a mapping): the pages answer 500.
type Fault struct{ Err error }

func (f *Fault) Error() string { return f.Err.Error() }

// Unwrap gives the cause.
func (f *Fault) Unwrap() error { return f.Err }

// syntaxError is the DecodeError json.loads would raise for text, nil for a document it accepts.
func syntaxError(text string) *DecodeError {
	s := &scanner{text: []rune(text)}
	if strings.HasPrefix(text, "\ufeff") {
		return s.fail("Unexpected UTF-8 BOM (decode using utf-8-sig)", 0)
	}
	end, err := s.value(s.space(0))
	if err != nil {
		return err
	}
	if end = s.space(end); end != len(s.text) {
		return s.fail("Extra data", end)
	}
	return nil
}

type scanner struct{ text []rune }

func (s *scanner) fail(message string, at int) *DecodeError {
	line, column := 1, at+1
	for i := range min(at, len(s.text)) {
		if s.text[i] == '\n' {
			line, column = line+1, at-i
		}
	}
	return &DecodeError{Message: fmt.Sprintf("%s: line %d column %d (char %d)", message, line, column, at)}
}

// at is the character at i, utf8.RuneError past the end.
func (s *scanner) at(i int) rune {
	if i < len(s.text) {
		return s.text[i]
	}
	return utf8.RuneError
}

func (s *scanner) space(i int) int {
	for i < len(s.text) && strings.ContainsRune(" \t\n\r", s.text[i]) {
		i++
	}
	return i
}

func (s *scanner) word(i int, word string) bool {
	return i+len(word) <= len(s.text) && string(s.text[i:i+len(word)]) == word
}

func (s *scanner) digits(i int) int {
	for s.at(i) >= '0' && s.at(i) <= '9' {
		i++
	}
	return i
}

// number is the end of the number starting at i, i itself when there is none.
func (s *scanner) number(i int) int {
	end := i
	if s.at(end) == '-' {
		end++
	}
	switch {
	case s.at(end) == '0':
		end++
	case s.at(end) >= '1' && s.at(end) <= '9':
		end = s.digits(end)
	default:
		return i
	}
	if s.at(end) == '.' && s.digits(end+1) > end+1 {
		end = s.digits(end + 1)
	}
	if s.at(end) == 'e' || s.at(end) == 'E' {
		exponent := end + 1
		if s.at(exponent) == '+' || s.at(exponent) == '-' {
			exponent++
		}
		if s.digits(exponent) > exponent {
			end = s.digits(exponent)
		}
	}
	return end
}

// value reads one value starting at i and returns where it ends.
func (s *scanner) value(i int) (int, *DecodeError) {
	switch s.at(i) {
	case '"':
		return s.str(i + 1)
	case '{':
		return s.object(i + 1)
	case '[':
		return s.array(i + 1)
	}
	for _, word := range []string{"null", "true", "false", "NaN", "Infinity", "-Infinity"} {
		if s.word(i, word) {
			return i + len(word), nil
		}
	}
	if end := s.number(i); end > i {
		return end, nil
	}
	return i, s.fail("Expecting value", i)
}

// str reads the string whose opening quote is at start-1.
func (s *scanner) str(start int) (int, *DecodeError) {
	begin := start - 1
	for i := start; i < len(s.text); i++ {
		switch c := s.text[i]; {
		case c == '"':
			return i + 1, nil
		case c <= 0x1f:
			return i, s.fail("Invalid control character at", i)
		case c == '\\':
			if i+1 >= len(s.text) {
				return i, s.fail("Unterminated string starting at", begin)
			}
			escape := s.text[i+1]
			if escape != 'u' {
				if !strings.ContainsRune(`"\/bfnrt`, escape) {
					return i, s.fail(`Invalid \escape`, i)
				}
				i++
				continue
			}
			for k := i + 2; k < i+6; k++ {
				if !strings.ContainsRune("0123456789abcdefABCDEF", s.at(k)) {
					return i, s.fail(`Invalid \uXXXX escape`, i+1)
				}
			}
			i += 5
		}
	}
	return len(s.text), s.fail("Unterminated string starting at", begin)
}

func (s *scanner) object(i int) (int, *DecodeError) {
	const wantKey = "Expecting property name enclosed in double quotes"
	i = s.space(i)
	if s.at(i) == '}' {
		return i + 1, nil
	}
	for {
		if s.at(i) != '"' {
			return i, s.fail(wantKey, i)
		}
		end, err := s.str(i + 1)
		if err != nil {
			return end, err
		}
		if end = s.space(end); s.at(end) != ':' {
			return end, s.fail("Expecting ':' delimiter", end)
		}
		if end, err = s.value(s.space(end + 1)); err != nil {
			return end, err
		}
		switch end = s.space(end); s.at(end) {
		case '}':
			return end + 1, nil
		case ',':
			i = s.space(end + 1)
		default:
			return end, s.fail("Expecting ',' delimiter", end)
		}
	}
}

func (s *scanner) array(i int) (int, *DecodeError) {
	i = s.space(i)
	if s.at(i) == ']' {
		return i + 1, nil
	}
	for {
		end, err := s.value(i)
		if err != nil {
			return end, err
		}
		switch end = s.space(end); s.at(end) {
		case ']':
			return end + 1, nil
		case ',':
			i = s.space(end + 1)
		default:
			return end, s.fail("Expecting ',' delimiter", end)
		}
	}
}
