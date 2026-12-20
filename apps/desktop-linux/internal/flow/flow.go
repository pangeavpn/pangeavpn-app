// Package flow turns a subtree of the presenter's element tree into the
// widget plan the GTK shell builds for the screens it draws generically
// (settings, the server picker, modals, toasts, the full-screen states):
// what each element becomes (a box, a label, a button, a field, a switch,
// an icon), and how a box lays its children out. GTK CSS styles widgets by
// class but has no layout, so the layout that styles.css gives a class
// (display, flex-direction, gap, alignment, widths, scrolling) is restated
// here as rules (rules_*.go), and everything else (padding, borders,
// colours, type) stays in the stylesheet under the same class names.
//
// It has no GTK dependency, so it builds and tests anywhere.
package flow

import (
	"encoding/json"
	"html"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uitree"
)

// Kind is what an element becomes.
type Kind int

const (
	// Box is a container: a GtkBox (or GtkGrid with Cols).
	Box Kind = iota
	// Text is a label of inline runs.
	Text
	// Button is a <button> or a block-level <a>; its content is Runs (a
	// text button) or Children.
	Button
	// Entry is a text <input> or <textarea>.
	Entry
	// Check is a checkbox or radio <input>.
	Check
	// Icon is an <svg>.
	Icon
	// Select is a <select>, drawn as its chosen option.
	Select
	// Special is a widget the shell draws by hand (Item.Special names it).
	Special
	// Image is an <img>: Item.Src is its source, a data: URL.
	Image
)

func (k Kind) String() string {
	return [...]string{"box", "text", "button", "entry", "check", "icon", "select", "special", "image"}[k]
}

// Run is a piece of inline text.
type Run struct {
	Text   string
	Strong bool
	Mono   bool
	// Link is an <a>'s nid: a click on the run clicks it.
	Link int64
}

// Item is one element's plan.
type Item struct {
	NID     int64
	ID      string
	Tag     string
	Kind    Kind
	Special string
	// Classes are the element's classes, then state classes the
	// stylesheet keys on: aria-current, aria-pressed, aria-expanded,
	// aria-selected, aria-checked, checked, has-checked (a checked
	// <input> child), and data-<name>-<value>.
	Classes []string
	Layout  Layout

	Runs  []Run // Text, and a Button whose content is inline
	Title string
	// Disabled is the element's own disabled state.
	Disabled bool

	// Entry, Check and Select.
	Value       string
	Placeholder string
	MaxLength   int
	Checked     bool
	InputType   string
	Options     []Option

	// Icon: the <svg> as standalone markup.
	SVG string
	// Image: the <img>'s src.
	Src string
	// Style is the element's inline style (a progress fill's width).
	Style map[string]string
	// Fill is a special's fill fraction, 0..1: its first child element's
	// inline width in percent (.load-bar > .load-fill style="width: 20%").
	Fill float64

	Children []Item
}

// Option is a <select>'s <option>.
type Option struct {
	Value, Label string
}

// Sig is what fixes an item's widget: a change rebuilds it rather than
// updating it in place.
func (it *Item) Sig() string {
	s := it.Kind.String() + "|" + it.Special + "|" + it.Layout.sig()
	if it.Kind == Button && (len(it.Children) > 0 || it.Runs == nil) {
		// A button of boxes, not a line of text.
		s += "|boxed"
	}
	for i := range it.Children {
		if it.Children[i].Layout.Abs {
			// Positioned children: the box sits in an overlay.
			s += "|abs"
			break
		}
	}
	return s
}

// Has reports a class.
func (it *Item) Has(cls string) bool {
	for _, c := range it.Classes {
		if c == cls {
			return true
		}
	}
	return false
}

// Plain is the runs' text.
func (it *Item) Plain() string {
	var b strings.Builder
	for _, r := range it.Runs {
		b.WriteString(r.Text)
	}
	return b.String()
}

// Find is the first item (it or below) with the id or class.
func (it *Item) Find(sel string) *Item {
	if (strings.HasPrefix(sel, "#") && it.ID == sel[1:]) || (strings.HasPrefix(sel, ".") && it.Has(sel[1:])) {
		return it
	}
	for i := range it.Children {
		if f := it.Children[i].Find(sel); f != nil {
			return f
		}
	}
	return nil
}

// inlineTags flow as text inside a block unless a rule makes them blocks.
var inlineTags = map[string]bool{
	"span": true, "strong": true, "b": true, "em": true, "i": true, "a": true,
	"code": true, "br": true, "small": true, "kbd": true, "#text": true,
}

// Build plans n and the elements under it. It returns false when n is not
// rendered (hidden, display: none, or a rule hides it).
func Build(n *uitree.Node) (Item, bool) {
	return build(n, nil, inherited{})
}

// inherited is what CSS passes down: text-align and text-transform.
type inherited struct {
	textAlign Align
	upper     bool
}

func build(n *uitree.Node, parent *uitree.Node, inh inherited) (Item, bool) {
	if n == nil || n.IsText() {
		return Item{}, false
	}
	l := LayoutOf(n)
	if l.TextAlign == 0 {
		l.TextAlign = inh.textAlign
	}
	l.Upper = l.Upper || inh.upper
	inh = inherited{textAlign: l.TextAlign, upper: l.Upper}
	if n.Hidden && l.HiddenHeight > 0 && n.CSS("display") != "none" && !l.Hidden {
		// [hidden] loses to the rule's display: the element lays out,
		// empty.
		return Item{NID: n.NID, ID: n.ID, Tag: n.Tag, Kind: Box, Layout: Layout{Height: l.HiddenHeight}}, true
	}
	if n.Hidden || n.CSS("display") == "none" || l.Hidden {
		return Item{}, false
	}
	if n.Tag == "input" && n.Attr("type") == "hidden" {
		return Item{}, false
	}
	it := Item{
		NID: n.NID, ID: n.ID, Tag: n.Tag, Layout: l,
		Classes: stateClasses(n), Title: n.Attr("title"), Disabled: n.Disabled,
		Style: n.Style,
	}
	if l.Class != "" {
		it.Classes = append(it.Classes, l.Class)
	}
	switch {
	case l.Special != "":
		it.Kind = Special
		it.Special = l.Special
		it.SVG = firstSVG(n)
		it.Runs = runsOf(n)
		it.Fill = fillOf(n)
		for _, c := range n.Elements() {
			if ci, ok := build(c, n, inh); ok {
				it.Children = append(it.Children, ci)
			}
		}
		return it, true
	case n.Tag == "svg":
		it.Kind = Icon
		it.SVG = n.SVGMarkup()
		if it.Layout.IconSize == 0 && it.Layout.Width == 0 {
			// No rule sizes it: the element's width attribute does.
			if w, err := strconv.Atoi(n.Attr("width")); err == nil && w > 0 {
				it.Layout.IconSize = w
			}
		}
		return it, true
	case n.Tag == "img":
		it.Kind = Image
		it.Src = n.Attr("src")
		if it.Layout.Width == 0 && it.Layout.Height == 0 {
			// No rule sizes it: its width and height attributes do.
			it.Layout.Width, _ = strconv.Atoi(n.Attr("width"))
			it.Layout.Height, _ = strconv.Atoi(n.Attr("height"))
		}
		return it, true
	case n.Tag == "input" && (n.Attr("type") == "checkbox" || n.Attr("type") == "radio"):
		it.Kind = Check
		it.Checked = n.IsChecked()
		it.InputType = n.Attr("type")
		it.Value = n.ValueOr("")
		return it, true
	case n.Tag == "input" || n.Tag == "textarea":
		it.Kind = Entry
		it.Value = n.ValueOr(n.Attr("value"))
		it.Placeholder = n.Attr("placeholder")
		it.InputType = n.Attr("type")
		if ml, err := strconv.Atoi(n.Attr("maxlength")); err == nil {
			it.MaxLength = ml
		}
		return it, true
	case n.Tag == "select":
		it.Kind = Select
		it.Value = n.ValueOr("")
		for _, o := range n.Elements() {
			if o.Tag == "option" {
				it.Options = append(it.Options, Option{Value: o.Attr("value"), Label: o.TrimmedText()})
			}
		}
		return it, true
	}
	clickable := n.Tag == "button" || (n.Tag == "a" && (parent == nil || !isTextBlock(parent)))
	if clickable {
		it.Kind = Button
	}
	before, hasBefore := pseudoItem(n, "before", inh)
	after, hasAfter := pseudoItem(n, "after", inh)
	if l.Display != Flex && l.Display != Grid && isTextBlock(n) {
		if !clickable {
			it.Kind = Text
		}
		it.Runs = runsOf(n)
		if l.Pre {
			// white-space: pre-wrap keeps the spaces and line breaks.
			it.Runs = nil
			if t := strings.TrimRight(n.TextContent(), "\n"); t != "" {
				it.Runs = []Run{{Text: t}}
			}
		}
		if hasBefore || hasAfter {
			return inlinePseudo(it, before, hasBefore, after, hasAfter), true
		}
		if it.Kind == Text && len(it.Runs) == 0 && l.HideEmpty {
			return it, false
		}
		if l.Display == 0 && it.Kind == Text && len(it.Runs) == 0 && !l.Keep {
			// An empty paragraph or span has no box (:empty and the like are
			// written as rules where the renderer keeps one).
			return it, it.Layout.MinHeight > 0
		}
		return it, true
	}
	for _, c := range n.Children() {
		if c.IsText() {
			if t := uitree.CollapseSpace(c.Text); t != "" {
				// Loose text between blocks: an anonymous label.
				it.Children = append(it.Children, Item{NID: -c.NID, Tag: "#text", Kind: Text, Runs: []Run{{Text: t}},
					Layout: Layout{TextAlign: inh.textAlign, Upper: inh.upper}})
			}
			continue
		}
		if ci, ok := build(c, n, inh); ok {
			it.Children = append(it.Children, ci)
		}
	}
	if hasBefore {
		it.Children = append([]Item{before}, it.Children...)
	}
	if hasAfter {
		it.Children = append(it.Children, after)
	}
	arrange(&it)
	return it, true
}

// arrange applies order and flex-direction: row-reverse to the children.
func arrange(it *Item) {
	sort.SliceStable(it.Children, func(i, j int) bool { return it.Children[i].Layout.Order < it.Children[j].Layout.Order })
	if !it.Layout.Reverse {
		return
	}
	slices.Reverse(it.Children)
	// The items now run the other way: the main start is the far end.
	switch it.Layout.Justify {
	case Stretch, Start:
		it.Layout.Justify = End
	case End:
		it.Layout.Justify = Start
	}
}

// PseudoNID is the nid the plan gives an element's ::before (k 1),
// ::after (2) or the text beside them (3): negative, as no element's is,
// and apart from a loose text's (-its nid).
func PseudoNID(nid int64, k int) int64 { return -(1 << 52) - nid*4 - int64(k) }

// pseudoItem plans n's ::before or ::after: its content as a text, or an
// empty box (content: "") the stylesheet draws. The item carries the
// class pseudo-before (or -after) and, after the element's first class,
// x-before, so the stylesheet can name it (.region-row-before).
func pseudoItem(n *uitree.Node, which string, inh inherited) (Item, bool) {
	l := PseudoOf(n, which)
	if !l.Content.Set || l.Content.None || l.Hidden {
		return Item{}, false
	}
	text := l.Content.Text
	if l.Content.Var != "" {
		text = cssString(customProperty(n, l.Content.Var))
	}
	if l.TextAlign == 0 {
		l.TextAlign = inh.textAlign
	}
	l.Upper = l.Upper || inh.upper
	k := 1
	if which == "after" {
		k = 2
	}
	it := Item{NID: PseudoNID(n.NID, k), Tag: "::" + which, Kind: Box, Classes: []string{"pseudo-" + which}, Layout: l}
	if len(n.Classes) > 0 {
		it.Classes = append(it.Classes, n.Classes[0]+"-"+which)
	}
	if text != "" {
		it.Kind = Text
		it.Runs = []Run{{Text: text}}
	}
	return it, true
}

// inlinePseudo is a line of text with generated content before or after
// it: a row of the pieces on one baseline, the element's text between
// them with the element's text layout.
func inlinePseudo(it Item, before Item, hasBefore bool, after Item, hasAfter bool) Item {
	l := it.Layout
	text := Item{NID: PseudoNID(it.NID, 3), Tag: "#text", Kind: Text, Runs: it.Runs,
		Layout: Layout{TextAlign: l.TextAlign, Upper: l.Upper, NoWrap: l.NoWrap, Ellipsis: l.Ellipsis, Pre: l.Pre, StrongWeight: l.StrongWeight}}
	it.Runs = nil
	if it.Kind == Text {
		it.Kind = Box
	}
	it.Layout.Display, it.Layout.Row, it.Layout.Column = Flex, true, false
	if it.Layout.Align == 0 {
		it.Layout.Align = Baseline
	}
	if hasBefore {
		it.Children = append(it.Children, before)
	}
	if len(text.Runs) > 0 {
		it.Children = append(it.Children, text)
	}
	if hasAfter {
		it.Children = append(it.Children, after)
	}
	return it
}

// customProperty is var(name) as n inherits it: the nearest inline value
// up the tree (index.ts sets them on <html>).
func customProperty(n *uitree.Node, name string) string {
	for x := n; x != nil; x = x.Parent() {
		if v := x.CSS(name); v != "" {
			return v
		}
	}
	return ""
}

// cssString reads a CSS string value as index.ts writes one: JSON-quoted.
func cssString(v string) string {
	v = strings.TrimSpace(v)
	var s string
	if strings.HasPrefix(v, `"`) && json.Unmarshal([]byte(v), &s) == nil {
		return s
	}
	return strings.Trim(v, `"'`)
}

// isTextBlock reports an element whose content is all inline: text and
// inline elements that no rule turns into a box.
func isTextBlock(n *uitree.Node) bool {
	for _, c := range n.Children() {
		if c.IsText() {
			continue
		}
		if !inlineTags[c.Tag] {
			return false
		}
		if l := LayoutOf(c); l.Display != 0 && l.Display != Inline {
			return false
		}
		if !isTextBlock(c) {
			return false
		}
	}
	return true
}

// runsOf is an element's inline content with HTML's whitespace collapsing.
func runsOf(n *uitree.Node) []Run {
	var raw []Run
	var walk func(x *uitree.Node, r Run)
	walk = func(x *uitree.Node, r Run) {
		for _, c := range x.Children() {
			switch {
			case c.IsText():
				rr := r
				rr.Text = c.Text
				raw = append(raw, rr)
			case c.Hidden || c.CSS("display") == "none" || LayoutOf(c).Hidden:
			case c.Tag == "br":
				rr := r
				rr.Text = "\n"
				raw = append(raw, rr)
			case c.Tag == "svg":
			default:
				rr := r
				rr.Strong = rr.Strong || c.Tag == "strong" || c.Tag == "b"
				rr.Mono = rr.Mono || c.Tag == "code" || c.Tag == "kbd"
				if c.Tag == "a" {
					rr.Link = c.NID
				}
				walk(c, rr)
			}
		}
	}
	walk(n, Run{})
	var out []Run
	prevSpace := true
	for _, r := range raw {
		var b strings.Builder
		for _, ch := range r.Text {
			if r.Text == "\n" {
				b.WriteRune('\n')
				prevSpace = true
				break
			}
			if unicode.IsSpace(ch) {
				if !prevSpace {
					b.WriteRune(' ')
				}
				prevSpace = true
				continue
			}
			b.WriteRune(ch)
			prevSpace = false
		}
		if b.Len() == 0 {
			continue
		}
		last := len(out) - 1
		if last >= 0 && out[last].Strong == r.Strong && out[last].Mono == r.Mono && out[last].Link == r.Link {
			out[last].Text += b.String()
		} else {
			r.Text = b.String()
			out = append(out, r)
		}
	}
	for len(out) > 0 {
		last := &out[len(out)-1]
		last.Text = strings.TrimRight(last.Text, " ")
		if last.Text != "" {
			break
		}
		out = out[:len(out)-1]
	}
	return out
}

// Markup is the runs as Pango markup: strong runs at weight, code in the
// monospace stack, links as <a href="nid:N">.
func Markup(runs []Run, strongWeight string, upper bool) string {
	var b strings.Builder
	for _, r := range runs {
		t := r.Text
		if upper {
			t = strings.ToUpper(t)
		}
		t = html.EscapeString(t)
		if r.Mono {
			t = `<span font_family="monospace">` + t + `</span>`
		}
		if r.Strong {
			t = `<span weight="` + strongWeight + `">` + t + `</span>`
		}
		if r.Link != 0 {
			t = `<a href="nid:` + strconv.FormatInt(r.Link, 10) + `">` + t + `</a>`
		}
		b.WriteString(t)
	}
	return b.String()
}

// LinkNID reads a Markup link's nid back.
func LinkNID(uri string) (int64, bool) {
	s, ok := strings.CutPrefix(uri, "nid:")
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil
}

// fillOf is the first child element's inline width as a fraction (0 when
// it has none in percent).
func fillOf(n *uitree.Node) float64 {
	for _, c := range n.Elements() {
		p, ok := strings.CutSuffix(strings.TrimSpace(c.CSS("width")), "%")
		if !ok {
			return 0
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil {
			return 0
		}
		return min(max(f/100, 0), 1)
	}
	return 0
}

func firstSVG(n *uitree.Node) string {
	if n.Tag == "svg" {
		return n.SVGMarkup()
	}
	if s := n.FindTag("svg"); s != nil {
		return s.SVGMarkup()
	}
	return ""
}

var safeClass = regexp.MustCompile(`^[A-Za-z0-9_-]{1,24}$`)

// stateClasses are the element's classes and the states the stylesheet
// keys on, since GTK CSS has no attribute selectors.
func stateClasses(n *uitree.Node) []string {
	out := append([]string(nil), n.Classes...)
	for _, a := range []string{"aria-current", "aria-pressed", "aria-expanded", "aria-selected", "aria-checked"} {
		if v := n.Attr(a); v != "" && v != "false" {
			out = append(out, a)
		}
	}
	if n.IsChecked() {
		out = append(out, "checked")
	}
	// :has(> input:checked), for a row whose switch carries its state.
	for _, c := range n.Elements() {
		if c.Tag == "input" && c.IsChecked() {
			out = append(out, "has-checked")
			break
		}
	}
	var data []string
	for k, v := range n.Attrs {
		if name, ok := strings.CutPrefix(k, "data-"); ok && safeClass.MatchString(name) && safeClass.MatchString(v) {
			data = append(data, "data-"+name+"-"+v)
		}
	}
	sort.Strings(data)
	return append(out, data...)
}
