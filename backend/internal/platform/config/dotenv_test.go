package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestParseDotenv(t *testing.T) {
	env := map[string]string{"HOME": "/home/x", "FROM_ENV": "e"}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	cases := []struct {
		name, src string
		want      map[string]string
	}{
		{"bare dollar is literal", "B=p$W0RD#x\nC=\"q$HOME\"\nD='r$HOME'\nE=$HOME", map[string]string{
			"B": "p$W0RD#x", "C": "q$HOME", "D": "r$HOME", "E": "$HOME"}},
		{"comment only after whitespace", "A=foo #c\nB=foo#c\nC=  spaced  # c\nD=#not", map[string]string{
			"A": "foo", "B": "foo#c", "C": "spaced", "D": "#not"}},
		{"export prefix and comment lines", "# hi\nexport A=1\n\n  B = 2\n", map[string]string{"A": "1", "B": "2"}},
		{"quoted keeps inner hash and spaces", `A="x # y"` + "\n" + `B='a b'  # tail`, map[string]string{
			"A": "x # y", "B": "a b"}},
		{"double quote escapes", `A="a\nb\t\"c\"\\"`, map[string]string{"A": "a\nb\t\"c\"\\"}},
		{"single quote escapes", `A='it\'s \\ \n'`, map[string]string{"A": `it's \ \n`}},
		{"multiline quoted", "A=\"l1\nl2\"\nB=2", map[string]string{"A": "l1\nl2", "B": "2"}},
		{"braced interpolation", "A=${HOME}/x\nB=${NOPE:-dflt}\nC=${NOPE}\nD=${A}!", map[string]string{
			"A": "/home/x/x", "B": "dflt", "C": "", "D": "/home/x/x!"}},
		{"process environment wins over earlier file lines", "FROM_ENV=file\nA=${FROM_ENV}", map[string]string{
			"FROM_ENV": "file", "A": "e"}},
		{"last definition wins", "A=1\nA=2", map[string]string{"A": "2"}},
		{"key without equals defines nothing", "A\nB=1", map[string]string{"B": "1"}},
		{"empty value", "A=\nB=''\nC=\"\"", map[string]string{"A": "", "B": "", "C": ""}},
		{"malformed lines are skipped", "=x\nA=\"unterminated\nB=2", map[string]string{"B": "2"}},
		{"crlf", "A=1\r\nB=2\r\n", map[string]string{"A": "1", "B": "2"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := parseDotenv(c.src, lookup); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %#v\nwant %#v", got, c.want)
			}
		})
	}
}

// What `env -i python -c 'from dotenv import dotenv_values; print(dict(dotenv_values(f)))'` gives for the same file:
// python-dotenv resolves the lines in order, so a reference sees the value the key had at that line.
func TestDotenvDuplicateKeyExpandsInOrder(t *testing.T) {
	got := parseDotenv("A=1\nB=${A}\nA=2\nC=${A}\nD=1\nD\nE=${D:-x}\n", nil)
	// D is last written without "=", which defines nothing, and a reference to it is empty rather than the fallback
	if want := (map[string]string{"A": "2", "B": "1", "C": "2", "E": ""}); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v\nwant %#v", got, want)
	}
}

// Variables is os.environ after load_dotenv: the process wins, even with a variable set to nothing.
func TestVariablesPutTheProcessOverTheFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(file, []byte("IA_FROM_FILE=1\nIA_BOTH=file\nhttps_proxy=http://file:1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("IA_BOTH", "process")
	t.Setenv("https_proxy", "")
	got, err := Variables(file)
	if err != nil {
		t.Fatal(err)
	}
	proxy, set := got["https_proxy"]
	if got["IA_FROM_FILE"] != "1" || got["IA_BOTH"] != "process" || !set || proxy != "" || got["PATH"] != os.Getenv("PATH") {
		t.Errorf("%q %q %q %v", got["IA_FROM_FILE"], got["IA_BOTH"], proxy, set)
	}
}
