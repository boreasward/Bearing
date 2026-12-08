package brief_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/platform/golden"
	"github.com/boreasward/Bearing/backend/internal/research/facts/brief"
)

func TestDiscordLinesGolden(t *testing.T) {
	cases := golden.Cases(t, "brief_discord", "")
	if len(cases) < 5 {
		t.Fatalf("%d cases", len(cases))
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			var in struct {
				View      brief.View `json:"view"`
				BriefPath string     `json:"brief_path"`
			}
			c.Decode(t, &in)
			var want []string
			if err := json.Unmarshal(c.Output, &want); err != nil {
				t.Fatal(err)
			}
			if got := brief.DiscordLines(in.View, in.BriefPath); !slices.Equal(got, want) {
				t.Errorf("got  %q\nwant %q", got, want)
			}
		})
	}
}
