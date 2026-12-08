// Package golden reads the one-case-per-file answers the scripts of scripts/contracts took from the Python functions
// (contracts/golden, and the cases of the other contracts directories), and compares them with what Go computes. It is
// a test helper.
//
// The rule: strings are equal verbatim (every Decimal is a string), numbers within a relative 1e-9 (the Python value
// was a float), and null, booleans, key sets and array lengths exactly.
package golden

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
)

const (
	relative = 1e-9
	tiny     = 1e-12 // two numbers both smaller than this are equal
)

// Case is one golden file.
type Case struct {
	Source string          `json:"source"`
	Name   string          `json:"case"`
	Input  json.RawMessage `json:"input"`
	Output json.RawMessage `json:"output"`
	// Error is what Python raised; such a case has no Output.
	Error string `json:"error"`
	// FictionalAccount declares that the account data in the case is made up.
	FictionalAccount bool `json:"fictional_account"`
}

// Dir is contracts/golden of the repository.
func Dir(t testing.TB) string {
	t.Helper()
	root, err := config.RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(root, "contracts", "golden")
}

// Cases reads the cases of contracts/golden/<module> whose name starts with prefix ("" is all of them), sorted by
// name; none at all fails the test.
func Cases(t testing.TB, module, prefix string) []Case {
	t.Helper()
	return read(t, filepath.Join(Dir(t), module), prefix)
}

// One reads one case of contracts/golden/<module>; a missing one fails the test.
func One(t testing.TB, module, name string) Case {
	t.Helper()
	return one(t, filepath.Join(Dir(t), module), name)
}

// ContractCases is Cases for contracts/<directory>, beside contracts/golden.
func ContractCases(t testing.TB, directory, prefix string) []Case {
	t.Helper()
	return read(t, filepath.Join(Dir(t), "..", directory), prefix)
}

// ContractOne is One for contracts/<directory>.
func ContractOne(t testing.TB, directory, name string) Case {
	t.Helper()
	return one(t, filepath.Join(Dir(t), "..", directory), name)
}

func read(t testing.TB, directory, prefix string) []Case {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(directory, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []Case
	for _, path := range paths {
		if strings.HasPrefix(filepath.Base(path), prefix) {
			cases = append(cases, parse(t, path))
		}
	}
	if len(cases) == 0 {
		t.Fatalf("no golden case %s* in %s", prefix, directory)
	}
	return cases
}

func one(t testing.TB, directory, name string) Case {
	t.Helper()
	return parse(t, filepath.Join(directory, name+".json"))
}

func parse(t testing.TB, path string) Case {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var c Case
	if err := json.Unmarshal(data, &c); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return c
}

// Decode reads the case's input.
func (c Case) Decode(t testing.TB, into any) {
	t.Helper()
	if err := json.Unmarshal(c.Input, into); err != nil {
		t.Fatalf("%s: input: %v", c.Name, err)
	}
}

// Check fails the test when got, written as JSON, differs from the case's output.
func (c Case) Check(t testing.TB, got any) {
	t.Helper()
	if c.Error != "" {
		t.Errorf("%s: Python raised %q, Go returned a result", c.Name, c.Error)
		return
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("%s: %v", c.Name, err)
	}
	diffs, err := Compare(c.Output, data)
	if err != nil {
		t.Fatalf("%s: %v", c.Name, err)
	}
	for i, diff := range diffs {
		if i == 10 {
			t.Errorf("%s: %d differences in total", c.Name, len(diffs))
			break
		}
		t.Errorf("%s: %s", c.Name, diff)
	}
}

// CheckExact is Check with numbers compared exactly instead of to a relative 1e-9, for the cases of the execution
// packages: their numbers are counts, and their amounts are strings.
func (c Case) CheckExact(t testing.TB, got any) {
	t.Helper()
	if c.Error != "" {
		t.Errorf("%s: Python raised %q, Go returned a result", c.Name, c.Error)
		return
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("%s: %v", c.Name, err)
	}
	if err := contracttest.Exact(c.Output, data); err != nil {
		t.Errorf("%s:\n%v", c.Name, err)
	}
}

// Compare lists where got differs from want, by path.
func Compare(want, got json.RawMessage) ([]string, error) {
	parse := func(data json.RawMessage) (any, error) {
		var value any
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.UseNumber()
		err := decoder.Decode(&value)
		return value, err
	}
	a, err := parse(want)
	if err != nil {
		return nil, fmt.Errorf("want: %w", err)
	}
	b, err := parse(got)
	if err != nil {
		return nil, fmt.Errorf("got: %w", err)
	}
	var diffs []string
	walk("$", a, b, &diffs)
	return diffs, nil
}

func walk(path string, want, got any, diffs *[]string) {
	differ := func() {
		show := func(v any) string {
			data, err := json.Marshal(v)
			if err != nil || len(data) > 200 {
				return fmt.Sprintf("%.200v", v)
			}
			return string(data)
		}
		*diffs = append(*diffs, fmt.Sprintf("%s: want %s, got %s", path, show(want), show(got)))
	}
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			differ()
			return
		}
		var keys []string
		for k := range w {
			keys = append(keys, k)
		}
		for k := range g {
			if _, found := w[k]; !found {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		for _, k := range keys {
			wv, inWant := w[k]
			gv, inGot := g[k]
			switch {
			case !inWant:
				*diffs = append(*diffs, fmt.Sprintf("%s.%s: unexpected key", path, k))
			case !inGot:
				*diffs = append(*diffs, fmt.Sprintf("%s.%s: missing", path, k))
			default:
				walk(path+"."+k, wv, gv, diffs)
			}
		}
	case []any:
		g, ok := got.([]any)
		if !ok {
			differ()
			return
		}
		if len(w) != len(g) {
			*diffs = append(*diffs, fmt.Sprintf("%s: want %d items, got %d", path, len(w), len(g)))
		}
		for i := range min(len(w), len(g)) {
			walk(fmt.Sprintf("%s[%d]", path, i), w[i], g[i], diffs)
		}
	case json.Number:
		g, ok := got.(json.Number)
		if !ok || !close(w, g) {
			differ()
		}
	default: // string, bool, nil
		if want != got {
			differ()
		}
	}
}

func close(want, got json.Number) bool {
	if want == got {
		return true
	}
	a, errA := want.Float64()
	b, errB := got.Float64()
	if errA != nil || errB != nil {
		return false
	}
	largest := math.Max(math.Abs(a), math.Abs(b))
	return a == b || largest < tiny || math.Abs(a-b) <= relative*largest
}
