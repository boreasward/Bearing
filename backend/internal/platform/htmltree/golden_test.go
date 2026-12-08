package htmltree_test

import (
	"testing"

	"github.com/boreasward/Bearing/backend/internal/platform/golden"
	"github.com/boreasward/Bearing/backend/internal/platform/htmltree"
)

// The tree is lxml's: the same elements at the same paths with the same text.
func TestParseMatchesLxml(t *testing.T) {
	for _, c := range golden.Cases(t, "htmltree", "parse.") {
		t.Run(c.Name, func(t *testing.T) {
			var markup string
			c.Decode(t, &markup)
			elements := [][]string{}
			htmltree.Parse(markup).Walk(func(n *htmltree.Node) {
				elements = append(elements, []string{n.Path(), n.Text()})
			})
			c.Check(t, elements)
		})
	}
}

// Every pair of elements: which start tags close which open element.
func TestStartTagsCloseAsInLxml(t *testing.T) {
	c := golden.One(t, "htmltree", "closes.every_pair")
	var in struct{ Containers, Starts []string }
	c.Decode(t, &in)
	got := map[string][]string{}
	for _, open := range in.Containers {
		closing := []string{}
		for _, name := range in.Starts {
			root := htmltree.Parse("<html><body><zz><" + open + ">a<" + name + ">b</body></html>")
			found := root.Find(name)
			if len(found) > 0 && found[len(found)-1].Parent.Name != open {
				closing = append(closing, name)
			}
		}
		got[open] = closing
	}
	c.Check(t, got)
}
