package filinganalysis

import (
	"encoding/hex"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/platform/golden"
)

func TestDecodeMatchesPython(t *testing.T) {
	for _, c := range golden.Cases(t, "utf8_replace", "") {
		t.Run(c.Name, func(t *testing.T) {
			var given string
			c.Decode(t, &given)
			content, err := hex.DecodeString(given)
			if err != nil {
				t.Fatal(err)
			}
			c.Check(t, decode(content))
		})
	}
}
