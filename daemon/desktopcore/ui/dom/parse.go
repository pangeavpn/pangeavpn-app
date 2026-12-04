package dom

import (
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Parse builds a document from HTML source with the HTML5 parsing
// algorithm, as the browser parsed index.html. Comments and the doctype are
// dropped; whitespace text nodes are kept, as the browser keeps them.
func Parse(source string) (*Document, error) {
	root, err := html.Parse(strings.NewReader(source))
	if err != nil {
		return nil, err
	}
	d := NewDocument()
	for c := root.FirstChild; c != nil; c = c.NextSibling {
		if n := d.convert(c); n != nil {
			d.Root.appendRaw(n)
		}
	}
	d.clearMarks()
	return d, nil
}

// appendRaw links a freshly built child without touching selectedness or
// the patch marks (the parser's own tree is authoritative).
func (n *Node) appendRaw(c *Node) {
	c.parent = n
	n.children = append(n.children, c)
}

func (d *Document) convert(h *html.Node) *Node {
	switch h.Type {
	case html.TextNode:
		return d.CreateTextNode(h.Data)
	case html.ElementNode:
		ns := ""
		if h.Namespace == "svg" {
			ns = SVG
		}
		n := d.newNode(ElementNode, h.Data, ns)
		for _, a := range h.Attr {
			name := a.Key
			if a.Namespace != "" {
				name = a.Namespace + ":" + a.Key
			}
			n.attrs = append(n.attrs, Attr{name, a.Val})
		}
		if v, ok := n.GetAttribute("style"); ok {
			n.style = parseStyle(v)
		}
		if n.Tag == "input" {
			n.value = n.Attr("value")
			n.checked = n.HasAttribute("checked")
		}
		if n.Tag == "option" {
			n.selected = n.HasAttribute("selected")
		}
		for c := h.FirstChild; c != nil; c = c.NextSibling {
			if k := d.convert(c); k != nil {
				n.appendRaw(k)
			}
		}
		if n.Tag == "select" {
			n.resetSelectedness()
		}
		return n
	}
	return nil
}

func (d *Document) clearMarks() {
	clear(d.dirty)
	clear(d.childList)
	clear(d.detached)
}

// SetInnerHTML is el.innerHTML = markup, parsed as a fragment in the
// element's context (so markup set on an <svg> is SVG).
func (n *Node) SetInnerHTML(markup string) {
	ctx := &html.Node{Type: html.ElementNode, Data: n.Tag, DataAtom: atom.Lookup([]byte(n.Tag))}
	if n.NS == SVG {
		ctx.Namespace = "svg"
		ctx.DataAtom = 0
		if n.Tag == "svg" {
			ctx.DataAtom = atom.Svg
		}
	}
	nodes, err := html.ParseFragment(strings.NewReader(markup), ctx)
	var built []any
	if err == nil {
		for _, h := range nodes {
			if c := n.doc.convert(h); c != nil {
				built = append(built, c)
			}
		}
	}
	n.ReplaceChildren(built...)
}

// InnerMarkup serialises an element's children the way the shells and the
// parity harness read SVG: elements as <tag a="v">…</tag> with attributes
// sorted by name and values raw, text as is.
func (n *Node) InnerMarkup() string {
	var b strings.Builder
	for _, c := range n.children {
		c.writeCanon(&b)
	}
	return b.String()
}

func (n *Node) writeCanon(b *strings.Builder) {
	if n.Kind == TextNode {
		b.WriteString(n.data)
		return
	}
	b.WriteString("<" + n.Tag)
	for _, a := range sortedAttrs(n.attrs) {
		b.WriteString(" " + a.Name + `="` + a.Value + `"`)
	}
	b.WriteString(">")
	for _, c := range n.children {
		c.writeCanon(b)
	}
	b.WriteString("</" + n.Tag + ">")
}

func sortedAttrs(attrs []Attr) []Attr {
	out := append([]Attr(nil), attrs...)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].Name < out[j-1].Name; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}
