package service_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/portfolio/service"
)

// testdata/isoformat.json holds [text, datetime.fromisoformat(text).isoformat() or null, date.fromisoformat(...)] as
// Python 3.11 answers.
func TestIsoformatParsingMatchesPython(t *testing.T) {
	data, err := os.ReadFile("testdata/isoformat.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases [][]*string
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	text := func(s *string) string {
		if s == nil {
			return "<rejected>"
		}
		return *s
	}
	failed := 0
	for _, c := range cases {
		in := *c[0]
		var datetime, date *string
		if parsed, aware, ok := service.ParseDatetime(in); ok {
			out := basis.Isoformat(parsed)
			if !aware {
				out = out[:len(out)-len("+00:00")]
			}
			datetime = &out
		}
		if parsed, ok := service.ParseDate(in); ok {
			out := parsed.Format("2006-01-02")
			date = &out
		}
		if text(datetime) != text(c[1]) || text(date) != text(c[2]) {
			failed++
			if failed <= 25 {
				t.Errorf("%q: datetime %s (want %s), date %s (want %s)", in, text(datetime), text(c[1]), text(date), text(c[2]))
			}
		}
	}
	if failed > 0 {
		t.Errorf("%d of %d cases differ", failed, len(cases))
	}
}
