package contracttest

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

// GoldenCase is one file of contracts/golden/<module>/.
type GoldenCase struct {
	Name string // the file name without .json
	Raw  json.RawMessage
}

// Decode reads the case into v. Numbers decode as json.Number when v holds interface values; Decimal amounts are
// strings in the files, so a field of type string stays exactly as exported.
func (c GoldenCase) Decode(t testing.TB, v any) {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(c.Raw))
	decoder.UseNumber()
	if err := decoder.Decode(v); err != nil {
		t.Fatalf("golden %s: %v", c.Name, err)
	}
}

// Golden reads every contracts/golden/<module>/*.json, sorted by name. A missing or empty directory fails the test: a
// golden test that finds nothing to compare must not pass.
func Golden(t testing.TB, module string) []GoldenCase {
	t.Helper()
	return readGolden(t, filepath.Join(Root(t), "contracts", "golden", module))
}

func readGolden(t testing.TB, dir string) []GoldenCase {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil || len(matches) == 0 {
		t.Fatalf("no golden files in %s (%v)", dir, err)
		return nil
	}
	sort.Strings(matches)
	cases := make([]GoldenCase, 0, len(matches))
	for _, match := range matches {
		data, err := os.ReadFile(match)
		if err != nil {
			t.Fatal(err)
		}
		if !json.Valid(data) {
			t.Fatalf("golden file %s is not valid JSON", match)
		}
		name := filepath.Base(match)
		cases = append(cases, GoldenCase{Name: name[:len(name)-len(".json")], Raw: data})
	}
	return cases
}

// Case is one entry of a golden file of the shape {"function": …, "cases": […]}: the arguments, and either what the
// Python function returned or the message it raised.
type Case struct {
	Name  string          `json:"name"`
	Args  json.RawMessage `json:"args"`
	Want  json.RawMessage `json:"want"`
	Error *string         `json:"error"`
}

// Cases reads contracts/golden/<module>/<function>.json. A missing file or a file without cases fails the test.
func Cases(t testing.TB, module, function string) []Case {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(Root(t), "contracts", "golden", module, function+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Function string `json:"function"`
		Cases    []Case `json:"cases"`
	}
	if err := json.Unmarshal(data, &file); err != nil || file.Function != function || len(file.Cases) == 0 {
		t.Fatalf("golden %s/%s: no cases (%v)", module, function, err)
	}
	return file.Cases
}

// Decode reads the arguments of the case into v.
func (c Case) Decode(t testing.TB, v any) {
	t.Helper()
	GoldenCase{Name: c.Name, Raw: c.Args}.Decode(t, v)
}

// Check compares got (marshalled to JSON) with what Python returned: the same keys, identical strings (so Decimal texts
// and datetimes are compared character by character) and equal numbers.
func (c Case) Check(t testing.TB, got any) {
	t.Helper()
	if c.Error != nil {
		t.Errorf("%s: Python raised %q, Go returned a result", c.Name, *c.Error)
		return
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("%s: %v", c.Name, err)
	}
	if err := Exact(c.Want, data); err != nil {
		t.Errorf("%s:\n%v", c.Name, err)
	}
}
