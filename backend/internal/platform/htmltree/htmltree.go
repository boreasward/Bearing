// Package htmltree reads HTML the way libxml2's HTML parser does, which the Python code uses: tags as written (no
// implied tbody, no foster parenting), XHTML self-closing elements kept empty, a few elements closed by their
// successors, html and body implied. An HTML5 parser would give other trees, and so other texts and element paths.
package htmltree

import (
	"slices"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/net/html"
)

// Node is an element (Name set) or a piece of text. Names and attribute keys are lower case.
type Node struct {
	Name     string
	Data     string // of a text node
	Attr     []html.Attribute
	Parent   *Node
	Children []*Node
}

func (n *Node) add(child *Node) *Node {
	child.Parent = n
	n.Children = append(n.Children, child)
	return child
}

// Get returns an attribute; the first one of a repeated key counts.
func (n *Node) Get(key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

// Walk visits n and every element below it, in document order.
func (n *Node) Walk(visit func(*Node)) {
	if n.Name == "" {
		return
	}
	visit(n)
	for _, child := range n.Children {
		child.Walk(visit)
	}
}

// Find lists the elements named one of names, in document order, n included.
func (n *Node) Find(names ...string) (out []*Node) {
	n.Walk(func(e *Node) {
		if slices.Contains(names, e.Name) {
			out = append(out, e)
		}
	})
	return out
}

// Elements are the direct element children named one of names (all of them without names).
func (n *Node) Elements(names ...string) (out []*Node) {
	for _, child := range n.Children {
		if child.Name != "" && (len(names) == 0 || slices.Contains(names, child.Name)) {
			out = append(out, child)
		}
	}
	return out
}

// Text is lxml's text_content(): every piece of text below n.
func (n *Node) Text() string {
	var b strings.Builder
	var write func(*Node)
	write = func(node *Node) {
		b.WriteString(node.Data)
		for _, child := range node.Children {
			write(child)
		}
	}
	write(n)
	return b.String()
}

// Words is Python's " ".join(n.text_content().split()).
func (n *Node) Words() string { return Normalize(n.Text()) }

// Normalize collapses whitespace like Python's " ".join(text.split()).
func Normalize(text string) string {
	return strings.Join(strings.FieldsFunc(text, func(r rune) bool {
		return unicode.IsSpace(r) || r >= 0x1c && r <= 0x1f
	}), " ")
}

// Path is libxml2's getpath: an index only where siblings share the name.
func (n *Node) Path() string {
	if n.Parent == nil || n.Parent.Name == "" {
		return "/" + n.Name
	}
	same := n.Parent.Elements(n.Name)
	step := n.Name
	if len(same) > 1 {
		step += "[" + strconv.Itoa(slices.Index(same, n)+1) + "]"
	}
	return n.Parent.Path() + "/" + step
}

// Remove takes n out of the tree, leaving the text around it (lxml's drop_tree).
func (n *Node) Remove() {
	if n.Parent != nil {
		n.Parent.Children = slices.DeleteFunc(n.Parent.Children, func(c *Node) bool { return c == n })
		n.Parent = nil
	}
}

var (
	voidElements = []string{"area", "base", "br", "col", "embed", "hr", "img", "input", "link", "meta", "param",
		"source", "track", "wbr", "basefont", "frame", "isindex"}
	headElements = []string{"base", "link", "meta", "script", "style", "title"}
	blocks       = []string{"address", "blockquote", "center", "dd", "dir", "div", "dl", "dt", "fieldset", "form",
		"h1", "h2", "h3", "h4", "h5", "h6", "hr", "li", "menu", "ol", "p", "pre", "table", "ul"}
)

// closes reports whether starting name ends the open element, and where the search for such elements stops.
func closes(name, open string) (ends, stops bool) {
	switch {
	case open == "p" && slices.Contains(blocks, name):
		return true, false
	case name == "li":
		return open == "li", open == "ul" || open == "ol"
	case name == "tr":
		return open == "tr" || open == "td" || open == "th", open == "table"
	case name == "td" || name == "th":
		return open == "td" || open == "th", open == "tr" || open == "table"
	case name == "tbody" || name == "thead" || name == "tfoot":
		return slices.Contains([]string{"tr", "td", "th", "tbody", "thead", "tfoot"}, open), open == "table"
	case name == "option":
		return open == "option", open == "select"
	}
	return false, name != "p" && !slices.Contains(blocks, name) || slices.Contains(blocks, open) && open != "p"
}

type builder struct {
	root, head, body *Node
	open             []*Node // below body (or head)
}

func (b *builder) current() *Node {
	if len(b.open) > 0 {
		return b.open[len(b.open)-1]
	}
	if b.body != nil {
		return b.body
	}
	return b.root
}

func (b *builder) enterBody(attr []html.Attribute) {
	if b.body == nil {
		b.open = nil
		b.body = b.root.add(&Node{Name: "body"})
	}
	b.body.Attr = append(b.body.Attr, attr...)
}

func (b *builder) start(name string, attr []html.Attribute, empty bool) {
	switch name {
	case "html":
		b.root.Attr = append(b.root.Attr, attr...)
		return
	case "head":
		if b.head == nil && b.body == nil {
			b.head = b.root.add(&Node{Name: "head", Attr: attr})
		}
		return
	case "body":
		b.enterBody(attr)
		return
	}
	var parent *Node
	switch {
	case b.body == nil && slices.Contains(headElements, name):
		if b.head == nil {
			b.head = b.root.add(&Node{Name: "head"})
		}
		if parent = b.head; len(b.open) > 0 {
			parent = b.current()
		}
	default:
		b.enterBody(nil)
		for i := len(b.open) - 1; i >= 0; i-- {
			ends, stops := closes(name, b.open[i].Name)
			if ends {
				b.open = b.open[:i]
				continue
			}
			if stops {
				break
			}
		}
		parent = b.current()
	}
	node := parent.add(&Node{Name: name, Attr: attr})
	if !empty && !slices.Contains(voidElements, name) {
		b.open = append(b.open, node)
	}
}

func (b *builder) end(name string) {
	for i := len(b.open) - 1; i >= 0; i-- {
		if b.open[i].Name == name {
			b.open = b.open[:i]
			return
		}
	}
}

func (b *builder) text(data string) {
	if len(b.open) == 0 && b.body == nil {
		if strings.TrimSpace(data) == "" {
			return
		}
		b.start("p", nil, false) // libxml2 implies a paragraph for text outside any element
	}
	b.current().add(&Node{Data: data})
}

// Parse returns the html element of a document or fragment.
func Parse(content string) *Node {
	b := &builder{root: &Node{Name: "html"}}
	z := html.NewTokenizer(strings.NewReader(content))
	for {
		switch z.Next() {
		case html.ErrorToken: // the end; a string reader gives no other error
			return b.root
		case html.TextToken:
			b.text(string(z.Text()))
		case html.StartTagToken:
			token := z.Token()
			b.start(token.Data, token.Attr, false)
		case html.SelfClosingTagToken:
			z.NextIsNotRawText() // <script/> has no raw text to read
			token := z.Token()
			b.start(token.Data, token.Attr, true)
		case html.EndTagToken:
			name, _ := z.TagName()
			b.end(string(name))
		}
	}
}
