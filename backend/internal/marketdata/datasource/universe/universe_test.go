package universe_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/identity"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/universe"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
)

func TestLoadMatchesPython(t *testing.T) {
	for _, c := range golden.Load(t, "adapters/universe") {
		t.Run(c.Name, func(t *testing.T) {
			var raw struct {
				File rawJSON `json:"file"`
			}
			c.Decode(t, &raw)
			path := filepath.Join(t.TempDir(), "u.json")
			if err := os.WriteFile(path, raw.File, 0o600); err != nil {
				t.Fatal(err)
			}
			loaded, err := universe.Load(path)
			if err != nil {
				text := strings.ReplaceAll(err.Error(), path, "<path>")
				// the detail of a missing key is the language's own wording
				if before, _, found := strings.Cut(text, " is malformed"); found {
					text = before + " is malformed"
				}
				c.Check(t, map[string]any{"error": text})
				return
			}
			c.Check(t, map[string]any{"name": loaded.Name, "as_of": loaded.AsOf.Format(time.DateOnly),
				"source": loaded.Source, "tickers": loaded.Tickers})
		})
	}
}

type rawJSON []byte

func (r *rawJSON) UnmarshalJSON(data []byte) error {
	*r = append((*r)[:0], data...)
	return nil
}

func TestUnreadableFile(t *testing.T) {
	_, err := universe.Load(filepath.Join(t.TempDir(), "absent.json"))
	if err == nil || !strings.HasPrefix(err.Error(), "cannot read universe file ") {
		t.Errorf("err = %v", err)
	}
}

// The repository's own range file loads, and every member is a security identity.
func TestRepositoryRange(t *testing.T) {
	root, err := config.RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := universe.Load(filepath.Join(root, universe.DefaultPath))
	if err != nil {
		t.Fatal(err)
	}
	for _, ticker := range loaded.Tickers {
		if _, err := identity.StockID(ticker); err != nil {
			t.Errorf("%s: %v", ticker, err)
		}
	}
}

// The ticker check here must agree with identity.StockID, which a datasource may not import.
func TestTickerRuleAgreesWithIdentity(t *testing.T) {
	for _, ticker := range []string{"AAPL", " brk.b ", "BF-B", "A1", "", "1A", "TOOLONGTICKER", "600000.SH", "0700.HK",
		"A.HK", "A.SH", "ABC.H", "A B"} {
		_, want := identity.StockID(ticker)
		if got := universe.CheckTicker(ticker); (got == nil) != (want == nil) ||
			got != nil && got.Error() != want.Error() {
			t.Errorf("%q: %v, identity says %v", ticker, got, want)
		}
	}
}
