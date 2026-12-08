package golden

import (
	"encoding/json"
	"testing"
)

func differs(t *testing.T, want, got string) []string {
	t.Helper()
	diffs, err := Compare(json.RawMessage(want), json.RawMessage(got))
	if err != nil {
		t.Fatal(err)
	}
	return diffs
}

func TestCompareAcceptsTheSameValue(t *testing.T) {
	for want, got := range map[string]string{
		`{"a":"1.500000","b":[1.5,null,true]}`: `{"b":[1.5,null,true],"a":"1.500000"}`,
		`100.0`:                                `100`,
		`0.1000000000000`:                      `0.10000000000000001`,
		`123456.789`:                           `123456.78900001`, // within a relative 1e-9
		`0.0`:                                  `1e-13`,           // both too small to compare relatively
	} {
		if diffs := differs(t, want, got); len(diffs) != 0 {
			t.Errorf("%s vs %s: %v", want, got, diffs)
		}
	}
}

// A changed value must fail the golden test: strings verbatim, numbers beyond 1e-9, and the shape exactly.
func TestCompareRejectsAnyChange(t *testing.T) {
	for want, got := range map[string]string{
		`{"price":"1.50"}`:   `{"price":"1.5"}`,
		`{"price":"1.00"}`:   `{"price":"1.01"}`,
		`{"price":"1.5"}`:    `{"price":1.5}`,
		`1.000000001`:        `1.000000003`,
		`123456.789`:         `123456.7892`,
		`0.0`:                `1e-9`,
		`{"a":null}`:         `{"a":0}`,
		`{"a":null,"b":1}`:   `{"b":1}`,
		`{"b":1}`:            `{"a":null,"b":1}`,
		`[1,2]`:              `[1,2,3]`,
		`[1,2,3]`:            `[1,3,2]`,
		`true`:               `false`,
		`null`:               `{}`,
		`{"deep":[{"x":1}]}`: `{"deep":[{"x":2}]}`,
	} {
		if diffs := differs(t, want, got); len(diffs) == 0 {
			t.Errorf("%s vs %s: accepted", want, got)
		}
	}
}

func TestDifferencesNameThePath(t *testing.T) {
	diffs := differs(t, `{"a":[{"b":"1"}]}`, `{"a":[{"b":"2"}]}`)
	if len(diffs) != 1 || diffs[0] != `$.a[0].b: want "1", got "2"` {
		t.Errorf("diffs = %q", diffs)
	}
}

func TestCasesReadsTheExportedFiles(t *testing.T) {
	cases := Cases(t, "calendar", "")
	if len(cases) < 3 || len(Cases(t, "calendar", "calendar.closed_weekdays.")) != 2 {
		t.Fatalf("%d cases", len(cases))
	}
	one := One(t, "calendar", "calendar.add_trading_days")
	if one.Source != "investment_assistant.data.calendar.add_trading_days" || len(one.Input) == 0 || len(one.Output) == 0 ||
		one.Error != "" || one.FictionalAccount {
		t.Errorf("%+v", one.Source)
	}
	if made := Cases(t, "account", "build.")[0]; !made.FictionalAccount {
		t.Errorf("%s does not declare its account", made.Name)
	}
}

type fatalRecorder struct {
	testing.TB
	fatal bool
}

func (f *fatalRecorder) Fatalf(string, ...any) { f.fatal = true }
func (f *fatalRecorder) Helper()               {}

// A test whose golden files are gone must fail, not pass on nothing.
func TestCasesFailsWithoutFiles(t *testing.T) {
	for _, directory := range []string{t.TempDir(), "absent"} {
		probe := &fatalRecorder{TB: t}
		read(probe, directory, "")
		if !probe.fatal {
			t.Errorf("%s: read nothing and passed", directory)
		}
	}
}
