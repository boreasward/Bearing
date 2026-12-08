package brief_test

// The brief against what facts/brief.py, facts/exposure.py and core/texts.py print for the same views
// (contracts/brief, from test_v3_brief's sample and its variations): the text must be identical.

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
	"github.com/boreasward/Bearing/backend/internal/research/facts/brief"
)

func decode(t *testing.T, c golden.Case, into any) {
	t.Helper()
	if err := json.Unmarshal(c.Output, into); err != nil {
		t.Fatalf("%s: %v", c.Name, err)
	}
}

// same reports the first line where two texts part, then fails.
func same(t *testing.T, name, got, want string) {
	t.Helper()
	if got == want {
		return
	}
	a, b := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := range max(len(a), len(b)) {
		var x, y string
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			t.Errorf("%s line %d:\n got %q\nwant %q", name, i+1, x, y)
			return
		}
	}
	t.Errorf("%s: texts differ in their endings", name)
}

func TestRenderMatchesPython(t *testing.T) {
	cases := golden.Prefixed(t, golden.LoadContract(t, "brief"), "brief.render.")
	if len(cases) < 18 {
		t.Fatalf("only %d render cases", len(cases))
	}
	for _, c := range cases {
		var view brief.View
		c.Decode(t, &view)
		var want struct{ Draft, Final string }
		decode(t, c, &want)
		same(t, c.Name+" draft", brief.Render(view, false), want.Draft)
		same(t, c.Name+" final", brief.Render(view, true), want.Final)
	}
}

func TestErrorBrief(t *testing.T) {
	for _, c := range golden.Prefixed(t, golden.LoadContract(t, "brief"), "brief.error.") {
		var in struct {
			Session     indicators.Date `json:"session"`
			AsOf        time.Time       `json:"as_of"`
			Error       string          `json:"error"`
			HasHoldings bool            `json:"has_holdings"`
		}
		c.Decode(t, &in)
		var want string
		decode(t, c, &want)
		same(t, c.Name, brief.RenderError(in.Session.T(), in.AsOf, in.Error, in.HasHoldings), want)
	}
}

func TestTexts(t *testing.T) {
	c := golden.Named(t, golden.LoadContract(t, "brief"), "brief.texts")
	var values []string
	c.Decode(t, &values)
	got := []map[string]string{}
	for _, v := range values {
		d := decimal.RequireFromString(v)
		got = append(got, map[string]string{"price": brief.PriceText(d), "money": brief.MoneyText(d),
			"quantity": brief.QuantityText(d)})
	}
	c.Check(t, got)
}
