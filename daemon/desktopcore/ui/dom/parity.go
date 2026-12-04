package dom

import (
	"crypto/sha1"
	"encoding/hex"
	"strconv"
	"strings"
)

// Record is one element in a parity checkpoint, exactly as
// scripts/parity/dom-oracle.mjs records the Electron renderer's DOM.
type Record struct {
	Path    string            `json:"path"`
	Tag     string            `json:"tag"`
	ID      string            `json:"id,omitempty"`
	Cls     []string          `json:"cls,omitempty"`
	Attrs   map[string]string `json:"attrs,omitempty"`
	Style   map[string]string `json:"style,omitempty"`
	Text    string            `json:"text,omitempty"`
	Value   *string           `json:"value,omitempty"`
	Checked *bool             `json:"checked,omitempty"`
	SVG     string            `json:"svg,omitempty"`
}

// SVGHash is the oracle's hash of an <svg>'s inner markup.
func SVGHash(markup string) string {
	sum := sha1.Sum([]byte(markup))
	return hex.EncodeToString(sum[:])[:16]
}

// ParitySnapshot walks the tree the way the oracle does and returns the
// records and the path of the focused element.
func (d *Document) ParitySnapshot() (records []Record, focus string) {
	html := d.DocumentElement()
	active := d.ActiveElement()
	var visit func(n *Node, path string)
	visit = func(n *Node, path string) {
		if n == active {
			focus = path
		}
		r := Record{Path: path, Tag: n.Tag, ID: n.Attr("id"), Cls: n.ClassList()}
		for _, a := range n.attrs {
			if a.Name == "class" || a.Name == "style" || a.Name == "id" {
				continue
			}
			if r.Attrs == nil {
				r.Attrs = map[string]string{}
			}
			r.Attrs[a.Name] = a.Value
		}
		for _, s := range n.style {
			if r.Style == nil {
				r.Style = map[string]string{}
			}
			r.Style[s.Prop] = s.Value
		}
		var text strings.Builder
		for _, c := range n.children {
			if c.Kind == TextNode && strings.TrimSpace(c.data) != "" {
				text.WriteString(c.data)
			}
		}
		r.Text = text.String()
		switch n.Tag {
		case "input", "select", "textarea":
			v := n.Value()
			r.Value = &v
		}
		if n.Tag == "input" && (n.Type() == "checkbox" || n.Type() == "radio") {
			c := n.checked
			r.Checked = &c
		}
		if n.NS == SVG && n.Tag == "svg" {
			r.SVG = SVGHash(n.InnerMarkup())
			records = append(records, r)
			return
		}
		records = append(records, r)
		i := 0
		for _, c := range n.children {
			if c.Kind != ElementNode {
				continue
			}
			if c.Tag != "head" && c.Tag != "script" {
				child := path + ">" + c.Tag + "[" + strconv.Itoa(i) + "]"
				if id := c.Attr("id"); id != "" {
					child = "#" + id
				}
				visit(c, child)
			}
			i++
		}
	}
	if html != nil {
		visit(html, "html")
	}
	return records, focus
}
