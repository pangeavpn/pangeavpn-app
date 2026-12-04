// Package uitree is the shell's copy of the presenter's element tree
// (daemon/desktopcore/ui): snapshots replace it, patches carry changed
// nodes in full and the nids that left. Views read it by element id, as
// index.ts read the DOM, and hold no state of their own.
//
// It has no GTK dependency, so it builds and tests anywhere.
package uitree

import (
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/dom"
)

// Node is one element or text node as dom.NodeJSON sends it. Text nodes
// have tag "#text". A Node is immutable: a patch that changes it replaces
// it with a new Node.
type Node struct {
	dom.NodeJSON
	doc     *Document
	classes map[string]struct{}
}

// IsText reports a text node.
func (n *Node) IsText() bool { return n.Tag == "#text" }

// Has reports classList.contains(cls).
func (n *Node) Has(cls string) bool {
	_, ok := n.classes[cls]
	return ok
}

// Attr is getAttribute(name), "" when absent.
func (n *Node) Attr(name string) string { return n.Attrs[name] }

// HasAttr reports hasAttribute(name).
func (n *Node) HasAttr(name string) bool {
	_, ok := n.Attrs[name]
	return ok
}

// CSS is style.getPropertyValue(prop) for an inline style, "" when unset.
func (n *Node) CSS(prop string) string { return n.Style[prop] }

// ValueOr is the form control's value, or def when the node has none.
func (n *Node) ValueOr(def string) string {
	if n.Value == nil {
		return def
	}
	return *n.Value
}

// IsChecked is a checkbox's or radio's checked state.
func (n *Node) IsChecked() bool { return n.Checked != nil && *n.Checked }

// Parent is the parent element, nil for the root or a node the document
// no longer holds.
func (n *Node) Parent() *Node {
	if n.doc == nil {
		return nil
	}
	return n.doc.ParentOf(n.NID)
}

// Children are the child nodes the document holds, in order.
func (n *Node) Children() []*Node {
	if n.doc == nil {
		return nil
	}
	out := make([]*Node, 0, len(n.NodeJSON.Children))
	for _, nid := range n.NodeJSON.Children {
		if c := n.doc.ByNID(nid); c != nil {
			out = append(out, c)
		}
	}
	return out
}

// Elements are the child elements, text nodes skipped.
func (n *Node) Elements() []*Node {
	var out []*Node
	for _, c := range n.Children() {
		if !c.IsText() {
			out = append(out, c)
		}
	}
	return out
}

// TextContent is Node.textContent: every descendant text node, in order.
func (n *Node) TextContent() string {
	if n.IsText() {
		return n.Text
	}
	var b strings.Builder
	n.appendText(&b)
	return b.String()
}

func (n *Node) appendText(b *strings.Builder) {
	for _, c := range n.Children() {
		if c.IsText() {
			b.WriteString(c.Text)
		} else {
			c.appendText(b)
		}
	}
}

// Text is the trimmed text content, which is what a label shows once
// HTML collapses the whitespace around it.
func (n *Node) TrimmedText() string { return CollapseSpace(n.TextContent()) }

// HiddenInTree reports the hidden attribute on n or an ancestor.
func (n *Node) HiddenInTree() bool {
	for x := n; x != nil; x = x.Parent() {
		if x.Hidden {
			return true
		}
	}
	return false
}

// Find is the first descendant element matching, depth first.
func (n *Node) Find(match func(*Node) bool) *Node {
	for _, c := range n.Elements() {
		if match(c) {
			return c
		}
		if hit := c.Find(match); hit != nil {
			return hit
		}
	}
	return nil
}

// FindClass is querySelector(".cls") under n.
func (n *Node) FindClass(cls string) *Node {
	return n.Find(func(x *Node) bool { return x.Has(cls) })
}

// FindTag is querySelector(tag) under n.
func (n *Node) FindTag(tag string) *Node {
	return n.Find(func(x *Node) bool { return x.Tag == tag })
}

// FindAll is every descendant element matching, in document order.
func (n *Node) FindAll(match func(*Node) bool) []*Node {
	var out []*Node
	for _, c := range n.Elements() {
		if match(c) {
			out = append(out, c)
		}
		out = append(out, c.FindAll(match)...)
	}
	return out
}

// SVGMarkup is an <svg> element as standalone markup: its attributes and
// inner markup. Empty for any other node.
func (n *Node) SVGMarkup() string {
	if n.SVG == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("<svg")
	for _, k := range []string{"viewBox", "fill", "stroke", "stroke-width", "stroke-linecap", "stroke-linejoin"} {
		if v, ok := n.Attrs[k]; ok {
			b.WriteString(" " + k + `="` + escapeAttr(v) + `"`)
		}
	}
	b.WriteString(">")
	b.WriteString(*n.SVG)
	b.WriteString("</svg>")
	return b.String()
}

func escapeAttr(s string) string {
	return strings.NewReplacer(`&`, "&amp;", `"`, "&quot;", `<`, "&lt;").Replace(s)
}

// CollapseSpace is HTML's white-space: normal for one line of text: runs of
// whitespace become one space, and the ends are trimmed.
func CollapseSpace(s string) string { return strings.Join(strings.Fields(s), " ") }

// Change is what one snapshot or patch did, for views that refresh
// selectively.
type Change struct {
	Replaced bool
	Nodes    []*Node
	Removed  []int64
	Requests []dom.Request
}

// Document is the shell's copy of the tree. It is not safe for concurrent
// use: keep it on the UI thread.
type Document struct {
	nodes   map[int64]*Node
	parents map[int64]int64
	ids     map[string]int64
	rev     int64
	root    int64
}

// New returns an empty document.
func New() *Document {
	return &Document{nodes: map[int64]*Node{}, parents: map[int64]int64{}, ids: map[string]int64{}}
}

// Rev is the revision of the last snapshot or patch applied.
func (d *Document) Rev() int64 { return d.rev }

// Len is the number of nodes held.
func (d *Document) Len() int { return len(d.nodes) }

// ByNID is the node with that nid, or nil.
func (d *Document) ByNID(nid int64) *Node { return d.nodes[nid] }

// Get is document.getElementById(id), or nil.
func (d *Document) Get(id string) *Node {
	if nid, ok := d.ids[id]; ok {
		return d.nodes[nid]
	}
	return nil
}

// ParentOf is the parent of nid, or nil.
func (d *Document) ParentOf(nid int64) *Node {
	if p, ok := d.parents[nid]; ok {
		return d.nodes[p]
	}
	return nil
}

// Root is <html>.
func (d *Document) Root() *Node { return d.nodes[d.root] }

// Body is <body>, which carries data-state, data-theme and data-offline.
func (d *Document) Body() *Node {
	if r := d.Root(); r != nil {
		for _, c := range r.Elements() {
			if c.Tag == "body" {
				return c
			}
		}
	}
	return nil
}

// Stale reports a patch that is older than what the document holds: one
// queued before the snapshot that replaced it. It must be dropped.
func (d *Document) Stale(p dom.Patch) bool { return p.Rev <= d.rev }

// Gap reports a patch that skips a revision: the core dropped one (its
// event queue overflowed), so the shell must ask for a snapshot.
func (d *Document) Gap(p dom.Patch) bool { return p.Rev > d.rev+1 }

// Apply applies a snapshot (replace) or a patch.
func (d *Document) Apply(p dom.Patch, replace bool) Change {
	if replace {
		clear(d.nodes)
		clear(d.parents)
		clear(d.ids)
	}
	d.rev = p.Rev
	if p.Root != 0 {
		d.root = p.Root
	}
	ch := Change{Replaced: replace, Requests: p.Requests}
	for _, nid := range p.Removed {
		if old, ok := d.nodes[nid]; ok {
			delete(d.nodes, nid)
			if old.ID != "" && d.ids[old.ID] == nid {
				delete(d.ids, old.ID)
			}
		}
		delete(d.parents, nid)
		ch.Removed = append(ch.Removed, nid)
	}
	for _, j := range p.Nodes {
		n := &Node{NodeJSON: j, doc: d, classes: make(map[string]struct{}, len(j.Classes))}
		for _, c := range j.Classes {
			n.classes[c] = struct{}{}
		}
		if old, ok := d.nodes[j.NID]; ok && old.ID != "" && old.ID != j.ID && d.ids[old.ID] == j.NID {
			delete(d.ids, old.ID)
		}
		d.nodes[j.NID] = n
		if j.ID != "" {
			d.ids[j.ID] = j.NID
		}
		for _, c := range j.Children {
			d.parents[c] = j.NID
		}
		ch.Nodes = append(ch.Nodes, n)
	}
	return ch
}
