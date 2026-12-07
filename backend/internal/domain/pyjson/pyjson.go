// Package pyjson writes JSON and date texts the way CPython does, for the content hashes both implementations must
// compute alike (us_research_observations.content_hash, news_items.content_hash).
package pyjson

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Decode reads JSON keeping each number's literal, which decides whether Python would hold an int or a float.
func Decode(data []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	err := decoder.Decode(&value)
	return value, err
}

// Dumps is json.dumps(value, ensure_ascii=False, sort_keys=True, allow_nan=False). It accepts nil, bool, string, int,
// int64, float64, json.Number, *string, *int and maps and slices of those.
func Dumps(value any) (string, error) {
	w := writer{item: ", ", key: ": "}
	err := w.write(value)
	return w.String(), err
}

// Compact is Dumps with separators=(',', ':').
func Compact(value any) (string, error) {
	w := writer{item: ",", key: ":"}
	err := w.write(value)
	return w.String(), err
}

type writer struct {
	strings.Builder
	item, key string // the separators
}

func (w *writer) write(value any) error {
	b := &w.Builder
	switch v := value.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		b.WriteString(strconv.FormatBool(v))
	case string:
		quote(b, v)
	case int:
		b.WriteString(strconv.Itoa(v))
	case int64:
		b.WriteString(strconv.FormatInt(v, 10))
	case float64:
		return float(b, v)
	case json.Number:
		return number(b, v.String())
	case *string:
		if v == nil {
			b.WriteString("null")
		} else {
			quote(b, *v)
		}
	case *int:
		if v == nil {
			b.WriteString("null")
		} else {
			b.WriteString(strconv.Itoa(*v))
		}
	case map[string]any:
		b.WriteByte('{')
		for i, key := range slices.Sorted(maps.Keys(v)) {
			if i > 0 {
				b.WriteString(w.item)
			}
			quote(b, key)
			b.WriteString(w.key)
			if err := w.write(v[key]); err != nil {
				return err
			}
		}
		b.WriteByte('}')
	case []any:
		return list(w, v)
	case []string:
		return list(w, v)
	case []map[string]any:
		return list(w, v)
	default:
		return fmt.Errorf("pyjson: cannot write %T", value)
	}
	return nil
}

func list[T any](w *writer, items []T) error {
	w.WriteByte('[')
	for i, item := range items {
		if i > 0 {
			w.WriteString(w.item)
		}
		if err := w.write(item); err != nil {
			return err
		}
	}
	w.WriteByte(']')
	return nil
}

// number writes a literal as Python would after parsing it: a literal without a point or exponent is an int.
func number(b *strings.Builder, literal string) error {
	if !strings.ContainsAny(literal, ".eE") {
		if literal == "-0" {
			literal = "0"
		}
		b.WriteString(literal)
		return nil
	}
	f, err := strconv.ParseFloat(literal, 64)
	if err != nil {
		return fmt.Errorf("pyjson: %w", err)
	}
	return float(b, f)
}

// float writes repr(float).
func float(b *strings.Builder, f float64) error {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return fmt.Errorf("pyjson: %v is not JSON", f)
	}
	scientific := strconv.FormatFloat(f, 'e', -1, 64)
	exponent, err := strconv.Atoi(scientific[strings.IndexByte(scientific, 'e')+1:])
	if err != nil {
		return err
	}
	if exponent < -4 || exponent >= 16 {
		b.WriteString(scientific) // Go and Python both write at least two exponent digits
		return nil
	}
	fixed := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.Contains(fixed, ".") {
		fixed += ".0"
	}
	b.WriteString(fixed)
	return nil
}

func quote(b *strings.Builder, s string) {
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			if r < 0x20 {
				fmt.Fprintf(b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
}

func layout(t time.Time, separator string) string {
	out := t.Format("2006-01-02" + separator + "15:04:05")
	if micros := t.Nanosecond() / 1000; micros != 0 {
		out += fmt.Sprintf(".%06d", micros)
	}
	return out + t.Format("-07:00")
}

// Isoformat is datetime.isoformat() of an aware datetime.
func Isoformat(t time.Time) string { return layout(t, "T") }

// Str is str(datetime) of an aware datetime.
func Str(t time.Time) string { return layout(t, " ") }
