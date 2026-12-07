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
