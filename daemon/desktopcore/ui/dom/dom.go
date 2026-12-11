// Package dom is the small slice of the browser DOM that the desktop
// renderer (apps/desktop/src/renderer/index.ts) touches, so its logic ports
// to Go nearly line by line: elements with ids, classes, attributes, text,
// the form properties (value, checked, select's selected option), inline
// style, child lists, event dispatch with bubbling, and focus.
//
// It is not a browser. There is no layout, so anything index.ts measured
// (getBoundingClientRect, offsetTop, scrollHeight) becomes a request to the
// shell or an event from it; see the ui package. Every mutation marks the
// node dirty, and Document.Flush turns the marks into a patch the native
// shells apply to their own view trees.
package dom

import (
	"slices"
	"strings"
)

// Kind is a node's type.
type Kind uint8

const (
	DocumentNode Kind = iota
	ElementNode
	TextNode
)

// SVG is the namespace of SVG elements (x/net/html's spelling).
const SVG = "svg"

// Attr is one attribute, in insertion order as the browser keeps them.
type Attr struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// StyleDecl is one inline style declaration, property in kebab case.
type StyleDecl struct {
	Prop  string `json:"prop"`
	Value string `json:"value"`
}

// Node is a document, element or text node.
type Node struct {
	doc  *Document
	NID  int64
	Kind Kind
	// Tag is the local name: lower case for HTML, as written for SVG ("svg", "path").
	Tag string
	// NS is "" for HTML and SVG for SVG elements.
	NS string
	// data is a text node's text.
	data string

	attrs []Attr
	style []StyleDecl

	parent   *Node
	children []*Node

	// Form state that lives in properties, not attributes.
	value    string
	checked  bool
	selected bool // <option> selectedness

	listeners map[string][]*listener
}

type listener struct {
	fn   func(*Event)
	once bool
	gone bool
}

// Document owns the tree, the focus and the pending patch.
type Document struct {
	Root    *Node // the document node; its element child is <html>
	nextNID int64
	byNID   map[int64]*Node

	active *Node

	// Mutation tracking for Flush.
	dirty     map[*Node]struct{}
	childList map[*Node]struct{}
	detached  map[*Node]struct{}
	requests  []Request
	rev       int64
	// sent is every node the shells hold, so Flush can report removals.
	sent map[int64]struct{}
}

// NewDocument returns an empty document (no <html> yet).
func NewDocument() *Document {
	d := &Document{
		byNID:     map[int64]*Node{},
		dirty:     map[*Node]struct{}{},
		childList: map[*Node]struct{}{},
		detached:  map[*Node]struct{}{},
		sent:      map[int64]struct{}{},
	}
	d.Root = d.newNode(DocumentNode, "#document", "")
	return d
}

func (d *Document) newNode(kind Kind, tag, ns string) *Node {
	d.nextNID++
	n := &Node{doc: d, NID: d.nextNID, Kind: kind, Tag: tag, NS: ns}
	d.byNID[n.NID] = n
	return n
}

// CreateElement is document.createElement (HTML namespace, lower-cased tag).
func (d *Document) CreateElement(tag string) *Node {
	return d.newNode(ElementNode, strings.ToLower(tag), "")
}

// CreateElementNS is document.createElementNS for the SVG namespace.
func (d *Document) CreateElementNS(ns, tag string) *Node {
	return d.newNode(ElementNode, tag, ns)
}

// CreateTextNode is document.createTextNode.
func (d *Document) CreateTextNode(text string) *Node {
	n := d.newNode(TextNode, "#text", "")
	n.data = text
	return n
}

// ByNID finds a node by its id number, attached or not.
func (d *Document) ByNID(nid int64) *Node { return d.byNID[nid] }

// DocumentElement is <html>.
func (d *Document) DocumentElement() *Node {
	for _, c := range d.Root.children {
		if c.Kind == ElementNode {
			return c
		}
	}
	return nil
}

// Body is <body>.
func (d *Document) Body() *Node {
	html := d.DocumentElement()
	if html == nil {
		return nil
	}
	for _, c := range html.children {
		if c.Kind == ElementNode && c.Tag == "body" {
			return c
		}
	}
	return nil
}

// GetElementByID is document.getElementById: the first attached element in
// tree order with that id, or nil.
func (d *Document) GetElementByID(id string) *Node {
	if id == "" {
		return nil
	}
	var found *Node
	d.Root.walk(func(n *Node) bool {
		if found != nil {
			return false
		}
		if n.Kind == ElementNode && n.Attr("id") == id {
			found = n
			return false
		}
		return true
	})
	return found
}

// QuerySelector is document.querySelector.
func (d *Document) QuerySelector(sel string) *Node { return d.Root.QuerySelector(sel) }

// QuerySelectorAll is document.querySelectorAll.
func (d *Document) QuerySelectorAll(sel string) []*Node { return d.Root.QuerySelectorAll(sel) }

// walk visits n and its descendants in tree order; fn returns false to skip
// a node's children.
func (n *Node) walk(fn func(*Node) bool) {
	if !fn(n) {
		return
	}
	for _, c := range slices.Clone(n.children) {
		c.walk(fn)
	}
}

// Doc is the node's document.
func (n *Node) Doc() *Document { return n.doc }

// ── Tree ───────────────────────────────────────────────────────

// Parent is parentNode.
func (n *Node) Parent() *Node { return n.parent }

// ParentElement is parentElement.
func (n *Node) ParentElement() *Node {
	if n.parent != nil && n.parent.Kind == ElementNode {
		return n.parent
	}
	return nil
}

// ChildNodes is childNodes (a copy).
func (n *Node) ChildNodes() []*Node { return slices.Clone(n.children) }

// Children is children: element children only.
func (n *Node) Children() []*Node {
	var out []*Node
	for _, c := range n.children {
		if c.Kind == ElementNode {
			out = append(out, c)
		}
	}
	return out
}

// Contains is Node.contains (inclusive).
func (n *Node) Contains(other *Node) bool {
	for x := other; x != nil; x = x.parent {
		if x == n {
			return true
		}
	}
	return false
}

// IsConnected reports whether the node is in the document.
func (n *Node) IsConnected() bool {
	for x := n; x != nil; x = x.parent {
		if x == n.doc.Root {
			return true
		}
	}
	return false
}

func (n *Node) detach() {
	p := n.parent
	if p == nil {
		return
	}
	i := slices.Index(p.children, n)
	if i >= 0 {
		p.children = slices.Delete(p.children, i, i+1)
	}
	n.parent = nil
	n.doc.childList[p] = struct{}{}
	n.doc.detached[n] = struct{}{}
	if p.Tag == "select" && n.Tag == "option" {
		p.resetSelectedness()
	}
}

// toNodes converts Append-style arguments: *Node or string (a text node).
func (n *Node) toNodes(items []any) []*Node {
	out := make([]*Node, 0, len(items))
	for _, it := range items {
		switch v := it.(type) {
		case *Node:
			if v != nil {
				out = append(out, v)
			}
		case string:
			out = append(out, n.doc.CreateTextNode(v))
		case []*Node:
			for _, x := range v {
				if x != nil {
					out = append(out, x)
				}
			}
		}
	}
	return out
}

// InsertBefore is insertBefore; ref nil appends.
func (n *Node) InsertBefore(child, ref *Node) *Node {
	if child == ref {
		return child
	}
	child.detach()
	i := len(n.children)
	if ref != nil {
		if j := slices.Index(n.children, ref); j >= 0 {
			i = j
		}
	}
	n.children = slices.Insert(n.children, i, child)
	child.parent = n
	n.doc.childList[n] = struct{}{}
	child.walk(func(x *Node) bool {
		x.doc.byNID[x.NID] = x
		return true
	})
	if n.Tag == "select" && child.Tag == "option" {
		if child.selected {
			for _, o := range n.options() {
				if o != child {
					o.selected = false
				}
			}
		}
		n.resetSelectedness()
	}
	return child
}

// AppendChild is appendChild.
func (n *Node) AppendChild(child *Node) *Node { return n.InsertBefore(child, nil) }

// Append is append(...nodes): *Node, string (text) or []*Node.
func (n *Node) Append(items ...any) {
	for _, c := range n.toNodes(items) {
		n.InsertBefore(c, nil)
	}
}

// Prepend is prepend(...nodes).
func (n *Node) Prepend(items ...any) {
	var first *Node
	if len(n.children) > 0 {
		first = n.children[0]
	}
	for _, c := range n.toNodes(items) {
		n.InsertBefore(c, first)
	}
}

// ReplaceChildren is replaceChildren(...nodes). Replacing the children
// with the children it already has, in the order it has them, changes
// nothing and marks nothing: the page does this on every status poll (an
// empty element emptied again), and each mark is a patch the shells would
// redraw for.
func (n *Node) ReplaceChildren(items ...any) {
	nodes := n.toNodes(items)
	if slices.Equal(n.children, nodes) {
		return
	}
	for _, c := range slices.Clone(n.children) {
		if !slices.Contains(nodes, c) {
			c.detach()
		}
	}
	for _, c := range nodes {
		c.detach()
	}
	for _, c := range nodes {
		n.InsertBefore(c, nil)
	}
	n.doc.childList[n] = struct{}{}
}

// Remove is ChildNode.remove.
func (n *Node) Remove() { n.detach() }

// ── Attributes ─────────────────────────────────────────────────

// GetAttribute returns the attribute's value and whether it is present.
func (n *Node) GetAttribute(name string) (string, bool) {
	for _, a := range n.attrs {
		if a.Name == name {
			return a.Value, true
		}
	}
	return "", false
}

// Attr is getAttribute with "" for absent.
func (n *Node) Attr(name string) string {
	v, _ := n.GetAttribute(name)
	return v
}

// HasAttribute is hasAttribute.
func (n *Node) HasAttribute(name string) bool {
	_, ok := n.GetAttribute(name)
	return ok
}

// Attrs is the attribute list in order (a copy).
func (n *Node) Attrs() []Attr { return slices.Clone(n.attrs) }

// SetAttribute is setAttribute. HTML attribute names are lower-cased, as
// the browser does on an HTML element; SVG names keep their case.
func (n *Node) SetAttribute(name, value string) {
	if n.NS == "" {
		name = strings.ToLower(name)
	}
	if name == "style" {
		n.style = parseStyle(value)
	}
	for i, a := range n.attrs {
		if a.Name == name {
			if a.Value != value {
				n.attrs[i].Value = value
				n.markDirty()
			}
			return
		}
	}
	n.attrs = append(n.attrs, Attr{name, value})
	n.markDirty()
}

// RemoveAttribute is removeAttribute.
func (n *Node) RemoveAttribute(name string) {
	if n.NS == "" {
		name = strings.ToLower(name)
	}
	for i, a := range n.attrs {
		if a.Name == name {
			n.attrs = slices.Delete(n.attrs, i, i+1)
			if name == "style" {
				n.style = nil
			}
			n.markDirty()
			return
		}
	}
}

// setBoolAttr reflects a boolean IDL attribute (hidden, disabled, inert, readOnly).
func (n *Node) setBoolAttr(name string, on bool) {
	if on {
		if !n.HasAttribute(name) {
			n.SetAttribute(name, "")
		}
	} else {
		n.RemoveAttribute(name)
	}
}

// ID is the id attribute.
func (n *Node) ID() string { return n.Attr("id") }

// SetID sets the id attribute.
func (n *Node) SetID(id string) { n.SetAttribute("id", id) }

// Hidden is the hidden attribute.
func (n *Node) Hidden() bool { return n.HasAttribute("hidden") }

// SetHidden sets el.hidden.
func (n *Node) SetHidden(on bool) { n.setBoolAttr("hidden", on) }

// Disabled is the disabled attribute.
func (n *Node) Disabled() bool { return n.HasAttribute("disabled") }

// SetDisabled sets el.disabled.
func (n *Node) SetDisabled(on bool) { n.setBoolAttr("disabled", on) }

// SetInert sets el.inert.
func (n *Node) SetInert(on bool) { n.setBoolAttr("inert", on) }

// SetReadOnly sets input.readOnly.
func (n *Node) SetReadOnly(on bool) { n.setBoolAttr("readonly", on) }

// Title is the title attribute.
func (n *Node) Title() string { return n.Attr("title") }

// SetTitle sets el.title.
func (n *Node) SetTitle(v string) { n.SetAttribute("title", v) }

// SetType sets el.type (button.type = "button").
func (n *Node) SetType(v string) { n.SetAttribute("type", v) }

// Type is the type attribute, lower-cased, "text" for an input without one.
func (n *Node) Type() string {
	t := strings.ToLower(n.Attr("type"))
	if t == "" && n.Tag == "input" {
		return "text"
	}
	return t
}

// ── Classes ────────────────────────────────────────────────────

// ClassList is the class tokens in order.
func (n *Node) ClassList() []string { return strings.Fields(n.Attr("class")) }

// SetClassName is el.className = v.
func (n *Node) SetClassName(v string) { n.SetAttribute("class", v) }

// HasClass is classList.contains.
func (n *Node) HasClass(c string) bool { return slices.Contains(n.ClassList(), c) }

func (n *Node) setClasses(list []string) {
	n.SetAttribute("class", strings.Join(list, " "))
}

// AddClass is classList.add.
func (n *Node) AddClass(cs ...string) {
	list := n.ClassList()
	changed := false
	for _, c := range cs {
		if !slices.Contains(list, c) {
			list = append(list, c)
			changed = true
		}
	}
	if changed || !n.HasAttribute("class") {
		n.setClasses(list)
	}
}

// RemoveClass is classList.remove.
func (n *Node) RemoveClass(cs ...string) {
	if !n.HasAttribute("class") {
		return
	}
	list := n.ClassList()
	out := list[:0:0]
	for _, c := range list {
		if !slices.Contains(cs, c) {
			out = append(out, c)
		}
	}
	n.setClasses(out)
}

// ToggleClass is classList.toggle(c, force).
func (n *Node) ToggleClass(c string, force bool) {
	if force {
		n.AddClass(c)
	} else {
		n.RemoveClass(c)
	}
}

// FlipClass is classList.toggle(c) without force; it returns the new state.
func (n *Node) FlipClass(c string) bool {
	on := !n.HasClass(c)
	n.ToggleClass(c, on)
	return on
}

// ── Dataset ────────────────────────────────────────────────────

// dataAttr turns a dataset key into its attribute name: settingsTarget → data-settings-target.
func dataAttr(key string) string {
	var b strings.Builder
	b.WriteString("data-")
	for _, r := range key {
		if r >= 'A' && r <= 'Z' {
			b.WriteByte('-')
			b.WriteRune(r + ('a' - 'A'))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Data is el.dataset[key] and whether it is set.
func (n *Node) Data(key string) (string, bool) { return n.GetAttribute(dataAttr(key)) }

// DataOr is el.dataset[key] ?? "".
func (n *Node) DataOr(key string) string { return n.Attr(dataAttr(key)) }

// SetData is el.dataset[key] = v.
func (n *Node) SetData(key, v string) { n.SetAttribute(dataAttr(key), v) }

// DeleteData is delete el.dataset[key].
func (n *Node) DeleteData(key string) { n.RemoveAttribute(dataAttr(key)) }

// ── Text ───────────────────────────────────────────────────────

// IsText reports a text node.
func (n *Node) IsText() bool { return n.Kind == TextNode }

// TextData is a text node's data.
func (n *Node) TextData() string { return n.data }

// TextContent is textContent: the concatenated text of every descendant.
func (n *Node) TextContent() string {
	if n.Kind == TextNode {
		return n.data
	}
	var b strings.Builder
	n.walk(func(x *Node) bool {
		if x.Kind == TextNode {
			b.WriteString(x.data)
		}
		return true
	})
	return b.String()
}

// SetTextContent is el.textContent = s: one text node, or none for "".
func (n *Node) SetTextContent(s string) {
	if n.Kind == TextNode {
		if n.data != s {
			n.data = s
			n.markDirty()
		}
		return
	}
	// Setting identical text still replaces the node in a browser; keep the
	// node when nothing changes so patches stay small.
	if len(n.children) == 1 && n.children[0].Kind == TextNode {
		n.children[0].SetTextContent(s)
		if s == "" {
			n.ReplaceChildren()
		}
		return
	}
	if s == "" {
		n.ReplaceChildren()
		return
	}
	n.ReplaceChildren(n.doc.CreateTextNode(s))
}

func (n *Node) markDirty() {
	if n.doc != nil {
		n.doc.dirty[n] = struct{}{}
	}
}

// ── Form properties ────────────────────────────────────────────

// Value is el.value for input, textarea, select and option.
func (n *Node) Value() string {
	switch n.Tag {
	case "select":
		if o := n.SelectedOption(); o != nil {
			return o.Value()
		}
		return ""
	case "option":
		if v, ok := n.GetAttribute("value"); ok {
			return v
		}
		return collapseSpace(n.TextContent())
	}
	if n.checkable() {
		// Value mode "default/on": the attribute, else "on".
		if v, ok := n.GetAttribute("value"); ok {
			return v
		}
		return "on"
	}
	return n.value
}

func (n *Node) checkable() bool {
	if n.Tag != "input" {
		return false
	}
	t := n.Type()
	return t == "checkbox" || t == "radio"
}

// SetValue is el.value = v.
func (n *Node) SetValue(v string) {
	switch n.Tag {
	case "select":
		changed := false
		matched := false
		for _, o := range n.options() {
			want := !matched && o.Value() == v
			if want {
				matched = true
			}
			if o.selected != want {
				o.selected = want
				changed = true
			}
		}
		if changed {
			n.markDirty()
		}
		return
	case "option":
		n.SetAttribute("value", v)
		return
	}
	if n.checkable() {
		n.SetAttribute("value", v)
		return
	}
	if n.Tag == "input" && n.Type() == "number" && v != "" && !isValidFloat(v) {
		v = ""
	}
	if n.value != v {
		n.value = v
		n.markDirty()
	}
}

// Checked is input.checked.
func (n *Node) Checked() bool { return n.checked }

// SetChecked is input.checked = v.
func (n *Node) SetChecked(v bool) {
	if n.checked != v {
		n.checked = v
		n.markDirty()
	}
}

func (n *Node) options() []*Node {
	var out []*Node
	for _, c := range n.children {
		if c.Kind != ElementNode {
			continue
		}
		if c.Tag == "option" {
			out = append(out, c)
		} else if c.Tag == "optgroup" {
			for _, g := range c.children {
				if g.Tag == "option" {
					out = append(out, g)
				}
			}
		}
	}
	return out
}

// Options is select.options.
func (n *Node) Options() []*Node { return n.options() }

// SelectedOption is select.selectedOptions[0], or nil.
func (n *Node) SelectedOption() *Node {
	for _, o := range n.options() {
		if o.selected {
			return o
		}
	}
	return nil
}

// SelectedIndex is select.selectedIndex.
func (n *Node) SelectedIndex() int {
	for i, o := range n.options() {
		if o.selected {
			return i
		}
	}
	return -1
}

// resetSelectedness is the HTML "selectedness setting algorithm" for a
// single-select of display size 1: with nothing selected, the first
// enabled option becomes selected.
func (n *Node) resetSelectedness() {
	opts := n.options()
	for _, o := range opts {
		if o.selected {
			return
		}
	}
	for _, o := range opts {
		if !o.Disabled() {
			o.selected = true
			n.markDirty()
			return
		}
	}
}

// ── Inline style ───────────────────────────────────────────────

// StyleGet is el.style.getPropertyValue(prop) (kebab case).
func (n *Node) StyleGet(prop string) string {
	for _, d := range n.style {
		if d.Prop == prop {
			return d.Value
		}
	}
	return ""
}

// Style is the inline declarations in order (a copy).
func (n *Node) Style() []StyleDecl { return slices.Clone(n.style) }

// StyleSet is el.style.setProperty(prop, value); "" removes it, as
// assigning el.style.x = "" does.
func (n *Node) StyleSet(prop, value string) {
	i := slices.IndexFunc(n.style, func(d StyleDecl) bool { return d.Prop == prop })
	switch {
	case value == "" && i < 0:
		return
	case value == "":
		n.style = slices.Delete(n.style, i, i+1)
	case i >= 0:
		if n.style[i].Value == value {
			return
		}
		n.style[i].Value = value
	default:
		n.style = append(n.style, StyleDecl{prop, value})
	}
	n.syncStyleAttr()
}

func (n *Node) syncStyleAttr() {
	if len(n.style) == 0 {
		for i, a := range n.attrs {
			if a.Name == "style" {
				n.attrs[i].Value = ""
			}
		}
		n.markDirty()
		return
	}
	parts := make([]string, len(n.style))
	for i, d := range n.style {
		parts[i] = d.Prop + ": " + d.Value + ";"
	}
	text := strings.Join(parts, " ")
	for i, a := range n.attrs {
		if a.Name == "style" {
			n.attrs[i].Value = text
			n.markDirty()
			return
		}
	}
	n.attrs = append(n.attrs, Attr{"style", text})
	n.markDirty()
}

func parseStyle(text string) []StyleDecl {
	var out []StyleDecl
	for _, part := range strings.Split(text, ";") {
		name, value, ok := strings.Cut(part, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		value = strings.TrimSpace(value)
		if name != "" {
			out = append(out, StyleDecl{name, value})
		}
	}
	return out
}

// ── Helpers ────────────────────────────────────────────────────

func collapseSpace(s string) string { return strings.Join(strings.Fields(s), " ") }

func isValidFloat(s string) bool {
	if s == "" {
		return false
	}
	seenDigit := false
	for i, r := range s {
		switch {
		case r >= '0' && r <= '9':
			seenDigit = true
		case (r == '-' || r == '+') && i == 0:
		case r == '.' || r == 'e' || r == 'E':
		default:
			return false
		}
	}
	return seenDigit
}
