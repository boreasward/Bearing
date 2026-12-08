package pyjson_test

import (
	"testing"

	"github.com/boreasward/Bearing/backend/internal/domain/pyjson"
)

func TestLoneSurrogatesAreKept(t *testing.T) {
	for _, tc := range []struct {
		text, want, failure string
		length              int
	}{
		{`"x\ud800"`, "x\xed\xa0\x80", `'utf-8' codec can't encode character '\ud800' in position 1: surrogates not allowed`, 2},
		{`"长\udfffy\ud800"`, "长\xed\xbf\xbfy\xed\xa0\x80", `'utf-8' codec can't encode character '\udfff' in position 1: surrogates not allowed`, 4},
		{`"\ud800\udbff\ud800x"`, "\xed\xa0\x80\xed\xaf\xbf\xed\xa0\x80x", `'utf-8' codec can't encode characters in position 0-2: surrogates not allowed`, 4},
		{`"😀 \\ud800 A"`, "😀 \\ud800 A", "", 10},
		{`"퟿"`, "퟿", "", 1},
	} {
		value, err := pyjson.DecodeKeepingSurrogates([]byte(tc.text))
		got, _ := value.(string)
		if err != nil || got != tc.want {
			t.Errorf("%s: %q %v", tc.text, got, err)
			continue
		}
		failure := ""
		if err := pyjson.Encodable(got); err != nil {
			failure = err.Error()
		}
		if failure != tc.failure || pyjson.RuneCount(got) != tc.length {
			t.Errorf("%s: %q, %d characters", tc.text, failure, pyjson.RuneCount(got))
		}
		// written back, the string still holds them: the failure comes where the text is encoded
		written, err := pyjson.Dumps([]string{got})
		if err != nil || (pyjson.Encodable(written) == nil) != (tc.failure == "") {
			t.Errorf("%s written %q %v", tc.text, written, err)
		}
	}
	if got := pyjson.Printable("a\xed\xa0\x80b"); got != "a�b" {
		t.Errorf("printable %q", got)
	}
}
