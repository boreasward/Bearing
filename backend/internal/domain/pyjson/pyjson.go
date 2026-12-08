// Package pyjson writes JSON and date texts the way CPython does, for the content hashes both implementations must
// compute alike (us_research_observations.content_hash, news_items.content_hash) and the jsonb both must store alike.
package pyjson

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
)

// Decode reads JSON keeping each number's literal, which decides whether Python would hold an int or a float.
func Decode(data []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	err := decoder.Decode(&value)
	return value, err
}

// Dumps is json.dumps(value, ensure_ascii=False, sort_keys=True, allow_nan=False). A Go struct is written as the dict
// its json tags describe, a float64 keeps its point, a decimal.Decimal is a Python Decimal (normalised text, as
// core/dbutil does), a time.Time an aware datetime, and a type with its own MarshalJSON keeps that form.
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
	case decimal.Decimal:
		quote(b, v.String())
	case time.Time:
		quote(b, Isoformat(v))
	default:
		return w.reflected(reflect.ValueOf(value))
	}
	return nil
}

// reflected writes any other Go value, with encoding/json's rules for tags, omitempty, nil slices and nil maps.
func (w *writer) reflected(v reflect.Value) error {
	if kind := v.Kind(); (kind == reflect.Pointer || kind == reflect.Slice || kind == reflect.Map) && v.IsNil() {
		w.WriteString("null")
		return nil
	}
	if v.Kind() == reflect.Pointer {
		return w.write(v.Elem().Interface())
	}
	if marshaler, ok := v.Interface().(json.Marshaler); ok {
		data, err := marshaler.MarshalJSON()
		if err != nil {
			return err
		}
		decoded, err := Decode(data)
		if err != nil {
			return err
		}
		return w.write(decoded)
	}
	switch v.Kind() {
	case reflect.Bool:
		return w.write(v.Bool())
	case reflect.String:
		return w.write(v.String())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return w.write(v.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		w.WriteString(strconv.FormatUint(v.Uint(), 10))
		return nil
	case reflect.Float32, reflect.Float64:
		return w.write(v.Float())
	case reflect.Slice, reflect.Array:
		items := make([]any, v.Len())
		for i := range items {
			items[i] = element(v.Index(i))
		}
		return list(w, items)
	case reflect.Map:
		if v.Type().Key().Kind() != reflect.String {
			break
		}
		object := map[string]any{}
		for _, key := range v.MapKeys() {
			object[key.String()] = element(v.MapIndex(key))
		}
		return w.write(object)
	case reflect.Struct:
		if !hasExported(v.Type()) {
			break // an opaque value, which writing as {} would silently lose
		}
		object := map[string]any{}
		fields(v, object)
		return w.write(object)
	}
	return fmt.Errorf("pyjson: cannot write %s", v.Type())
}

// element keeps a nil slice or map null inside a container: write's own []any, []string and map cases would make it
// empty.
func element(v reflect.Value) any {
	if kind := v.Kind(); (kind == reflect.Slice || kind == reflect.Map) && v.IsNil() {
		return nil
	}
	return v.Interface()
}

func hasExported(t reflect.Type) bool {
	for _, field := range reflect.VisibleFields(t) {
		if field.IsExported() {
			return true
		}
	}
	return false
}

// fields adds the exported fields of a struct, those of an embedded struct included, under their json names.
func fields(v reflect.Value, into map[string]any) {
	for i := range v.NumField() {
		field := v.Type().Field(i)
		name, options, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name == "-" && options == "" {
			continue
		}
		if field.Anonymous && name == "" && field.Type.Kind() == reflect.Struct {
			fields(v.Field(i), into)
			continue
		}
		if !field.IsExported() || strings.Contains(options, "omitempty") && empty(v.Field(i)) {
			continue
		}
		if name == "" {
			name = field.Name
		}
		into[name] = element(v.Field(i))
	}
}

// empty is encoding/json's omitempty test.
func empty(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Array, reflect.Map, reflect.Slice, reflect.String:
		return v.Len() == 0
	case reflect.Struct:
		return false
	}
	return v.IsZero()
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
	skip := 0
	for i, r := range s {
		if skip > 0 {
			skip--
			continue
		}
		if r == utf8.RuneError && surrogateAt(s, i) != 0 { // kept: Python fails where the text is encoded
			b.WriteString(s[i : i+3])
			skip = 2
			continue
		}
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

// Isoformat is datetime.isoformat() of an aware datetime.
func Isoformat(t time.Time) string { return basis.Isoformat(t) }

// Str is str(datetime) of an aware datetime.
func Str(t time.Time) string { return strings.Replace(basis.Isoformat(t), "T", " ", 1) }
