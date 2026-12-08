package htmltree_test

// What libxml2's HTML parser (and so the Python code) makes of the same markup.

import (
	"testing"

	"github.com/boreasward/Bearing/backend/internal/platform/htmltree"
)

func paths(root *htmltree.Node, name string) (out []string) {
	for _, n := range root.Find(name) {
		out = append(out, n.Path()+"="+n.Text())
	}
	return out
}

func TestParseFollowsLibxml2(t *testing.T) {
	cases := []struct{ markup, name, want string }{
		// no implied tbody
		{`<table><tr><td>a</td></tr></table>`, "td", "/html/body/table/tr/td=a"},
		// an open <p> is closed by the next block, list items by the next item
		{`<body><p>one<p>two</body>`, "p", "/html/body/p[1]=one /html/body/p[2]=two"},
		{`<ul><li>a<li>b</ul>`, "li", "/html/body/ul/li[1]=a /html/body/ul/li[2]=b"},
		// XHTML self-closing elements stay empty
		{`<div><ix:nonFraction a="1"/><span>x</span><script/><b>y</b></div>`, "ix:nonfraction", "/html/body/div/ix:nonfraction="},
		{`<div><ix:nonFraction a="1"/><span>x</span><script/><b>y</b></div>`, "b", "/html/body/div/b=y"},
		// text outside any element is a paragraph; comments and processing instructions are not text
		{`<?xml version="1.0"?><html>Item<!-- no --> 2.02</html>`, "p", "/html/body/p=Item 2.02"},
		// head content stays in the head
		{`<html><head><title>t</title></head><body><div>d</div></body></html>`, "title", "/html/head/title=t"},
	}
	for _, c := range cases {
		got := ""
		for i, p := range paths(htmltree.Parse(c.markup), c.name) {
			if i > 0 {
				got += " "
			}
			got += p
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.markup, got, c.want)
		}
	}
}

func TestRemoveKeepsTheSurroundingText(t *testing.T) {
	root := htmltree.Parse(`<div>a<script>x</script>b</div>`)
	root.Find("script")[0].Remove()
	if got := root.Find("div")[0].Text(); got != "ab" {
		t.Errorf("got %q", got)
	}
}
