package filinganalysis_test

import (
	"testing"

	"github.com/boreasward/Bearing/backend/internal/marketdata/filinganalysis"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
)

func TestAnalyzeMatchesPython(t *testing.T) {
	for _, c := range golden.Cases(t, "adapters/filing_analysis", "") {
		t.Run(c.Name, func(t *testing.T) {
			var in struct {
				Form        string                    `json:"form"`
				Path        string                    `json:"path"`
				URL         string                    `json:"url"`
				Text        string                    `json:"text"`
				Attachments []filinganalysis.Document `json:"attachments"`
			}
			c.Decode(t, &in)
			documents := append([]filinganalysis.Document{{Path: in.Path, URL: in.URL, Text: in.Text}}, in.Attachments...)
			got, err := filinganalysis.Analyze(in.Form, documents)
			if err != nil {
				c.Check(t, map[string]any{"error": err.Error()})
				return
			}
			c.Check(t, got)
		})
	}
}

// The hashes are of the files' bytes, whatever the text decoding did to them, and a missing exhibit is an error.
func TestAnalyzeFiles(t *testing.T) {
	dir := t.TempDir()
	primary := dir + "/main.htm"
	write(t, primary, "<html><body><div>caf\xe9 announced a Neutron launch update that it now expects to occur in 2027.</div></body></html>")
	got, err := filinganalysis.AnalyzeFiles("8-K", primary, "https://www.sec.gov/x", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	source := got["sources"].([]any)[0].(map[string]any)
	quote := got["developments"].([]any)[0].(map[string]any)
	if source["sha256"] != quote["sha256"] || source["sha256"] != hashOf(t, primary) {
		t.Errorf("hashes: %v %v", source["sha256"], quote["sha256"])
	}
	if _, err := filinganalysis.AnalyzeFiles("8-K", primary, "", []string{dir + "/missing.htm"}, nil); err == nil {
		t.Error("a missing exhibit was ignored")
	}
}
