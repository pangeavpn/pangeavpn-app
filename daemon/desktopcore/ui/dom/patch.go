package dom

import (
	"slices"
	"strconv"
)

// Request is something index.ts did through a browser API that only the
// shell can do: move focus, select text, scroll, write the clipboard. Kind
// names it; NID is the node it concerns (0 for none). The ui package
// documents every kind.
type Request struct {
	Kind string         `json:"kind"`
	NID  int64          `json:"nid,omitempty"`
	Key  string         `json:"key,omitempty"`
	Data map[string]any `json:"data,omitempty"`
}

// Request queues a shell request; Flush hands it out.
func (d *Document) Request(r Request) { d.requests = append(d.requests, r) }

// NodeJSON is one node as the shells see it. Elements carry everything a
// renderer needs to draw them; an <svg> carries its inner markup instead of
// child nodes. Text nodes have tag "#text".
type NodeJSON struct {
	NID int64 `json:"nid"`
	// Key is stable across re-renders: the id, or the parent's key plus a
	// data-key (region, transport, accent…), or plus the tag and position.
	Key      string            `json:"key"`
	Tag      string            `json:"tag"`
	NS       string            `json:"ns,omitempty"`
	Text     string            `json:"text,omitempty"`
	ID       string            `json:"id,omitempty"`
	Classes  []string          `json:"classes,omitempty"`
	Attrs    map[string]string `json:"attrs,omitempty"`
	Style    map[string]string `json:"style,omitempty"`
	Hidden   bool              `json:"hidden,omitempty"`
	Disabled bool              `json:"disabled,omitempty"`
	Value    *string           `json:"value,omitempty"`
	Checked  *bool             `json:"checked,omitempty"`
	SVG      *string           `json:"svg,omitempty"`
	Children []int64           `json:"children,omitempty"`
}

// Patch is what changed since the last Flush: every changed or newly
// attached node in full (children as nid lists), the nids the shells can
// drop, and the requests queued meanwhile.
type Patch struct {
	Rev      int64      `json:"rev"`
	Root     int64      `json:"root"`
	Nodes    []NodeJSON `json:"nodes,omitempty"`
	Removed  []int64    `json:"removed,omitempty"`
	Requests []Request  `json:"requests,omitempty"`
}

// Empty reports a patch with nothing in it.
func (p *Patch) Empty() bool {
	return len(p.Nodes) == 0 && len(p.Removed) == 0 && len(p.Requests) == 0
}

// keyPart is the stable discriminator a dynamic row carries.
var keyAttrs = []string{"data-key", "data-value", "data-accent", "data-style", "data-device-id", "data-settings-target", "data-hub-method"}

// Key is the node's stable key.
func (n *Node) Key() string {
	if n == n.doc.Root {
		return ""
	}
	if n.Kind == ElementNode {
		if id := n.Attr("id"); id != "" {
			return "#" + id
		}
	}
	parent := ""
	if n.parent != nil {
		parent = n.parent.Key()
	}
	if n.Kind == ElementNode {
		for _, a := range keyAttrs {
			if v, ok := n.GetAttribute(a); ok {
				return parent + "/" + n.Tag + "[" + a + "=" + v + "]"
			}
		}
	}
	idx := 0
	if n.parent != nil {
		for _, s := range n.parent.children {
			if s == n {
				break
			}
			if s.Tag == n.Tag {
				idx++
			}
		}
	}
	return parent + "/" + n.Tag + ":" + strconv.Itoa(idx)
}

// JSON describes n for the shells.
func (n *Node) JSON() NodeJSON {
	j := NodeJSON{NID: n.NID, Key: n.Key(), Tag: n.Tag, NS: n.NS}
	if n.Kind == TextNode {
		j.Text = n.data
		return j
	}
	j.ID = n.Attr("id")
	j.Classes = n.ClassList()
	for _, a := range n.attrs {
		if a.Name == "class" || a.Name == "style" || a.Name == "id" {
			continue
		}
		if j.Attrs == nil {
			j.Attrs = map[string]string{}
		}
		j.Attrs[a.Name] = a.Value
	}
	for _, s := range n.style {
		if j.Style == nil {
			j.Style = map[string]string{}
		}
		j.Style[s.Prop] = s.Value
	}
	j.Hidden = n.Hidden()
	j.Disabled = n.Disabled()
	switch n.Tag {
	case "input", "select", "textarea":
		v := n.Value()
		j.Value = &v
	}
	if n.Tag == "input" && (n.Type() == "checkbox" || n.Type() == "radio") {
		c := n.checked
		j.Checked = &c
	}
	if n.NS == SVG && n.Tag == "svg" {
		m := n.InnerMarkup()
		j.SVG = &m
		return j
	}
	for _, c := range n.children {
		j.Children = append(j.Children, c.NID)
	}
	return j
}

// shellTree is every node the shells hold: the <html> subtree minus <head>
// and <script>, and nothing below an <svg>.
func (d *Document) shellTree(fn func(*Node)) {
	html := d.DocumentElement()
	if html == nil {
		return
	}
	var visit func(*Node)
	visit = func(n *Node) {
		if n.Kind == ElementNode && (n.Tag == "head" || n.Tag == "script") {
			return
		}
		fn(n)
		if n.NS == SVG && n.Tag == "svg" {
			return
		}
		for _, c := range n.children {
			visit(c)
		}
	}
	visit(html)
}

// Snapshot is the whole tree as a patch that replaces whatever a shell held.
func (d *Document) Snapshot() Patch {
	p := Patch{Rev: d.rev}
	if html := d.DocumentElement(); html != nil {
		p.Root = html.NID
	}
	clear(d.sent)
	d.shellTree(func(n *Node) {
		p.Nodes = append(p.Nodes, n.JSON())
		d.sent[n.NID] = struct{}{}
	})
	return p
}

// Flush returns the changes since the last Flush or Snapshot and clears them.
func (d *Document) Flush() Patch {
	p := Patch{}
	if html := d.DocumentElement(); html != nil {
		p.Root = html.NID
	}
	// Any change inside an <svg> re-sends the <svg>.
	changed := map[*Node]struct{}{}
	mark := func(n *Node) {
		for x := n.parent; x != nil; x = x.parent {
			if x.NS == SVG && x.Tag == "svg" {
				n = x
			}
		}
		changed[n] = struct{}{}
	}
	for n := range d.dirty {
		mark(n)
	}
	for n := range d.childList {
		mark(n)
	}
	inTree := map[int64]*Node{}
	d.shellTree(func(n *Node) { inTree[n.NID] = n })
	// Nodes the shells have never seen are new: send them whole.
	for nid, n := range inTree {
		if _, ok := d.sent[nid]; !ok {
			changed[n] = struct{}{}
		}
	}
	var nodes []*Node
	for n := range changed {
		if _, ok := inTree[n.NID]; ok {
			nodes = append(nodes, n)
		}
	}
	slices.SortFunc(nodes, func(a, b *Node) int { return int(a.NID - b.NID) })
	for _, n := range nodes {
		p.Nodes = append(p.Nodes, n.JSON())
		d.sent[n.NID] = struct{}{}
	}
	for nid := range d.sent {
		if _, ok := inTree[nid]; !ok {
			p.Removed = append(p.Removed, nid)
			delete(d.sent, nid)
		}
	}
	slices.Sort(p.Removed)
	p.Requests = d.requests
	d.requests = nil
	// Nodes that left the tree for good can be forgotten.
	for n := range d.detached {
		if !n.IsConnected() && n.parent == nil {
			n.forget()
		}
	}
	d.clearMarks()
	if !p.Empty() {
		d.rev++
	}
	p.Rev = d.rev
	return p
}

// forget drops a detached subtree from the nid index. index.ts keeps Go
// references to some detached nodes (the login screen) and re-attaches
// them; InsertBefore registers a subtree again when that happens.
func (n *Node) forget() {
	n.walk(func(x *Node) bool {
		delete(x.doc.byNID, x.NID)
		return true
	})
}
