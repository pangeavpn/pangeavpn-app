package flow

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uitree"
)

// Display is CSS display, as far as a GtkBox can follow it.
type Display int

const (
	// Block is the default for anything not inline: children stack.
	Block Display = iota + 1
	// Flex lays children out along Dir.
	Flex
	// Grid places children in Cols equal columns.
	Grid
	// Inline flows as text inside its parent.
	Inline
)

// Align is align-items / align-self / justify-content.
type Align int

const (
	Stretch Align = iota // the zero value: CSS's default (stretch / flex-start)
	Start
	Center
	End
	Between  // justify-content: space-between
	Baseline // align-items: baseline (a row's items on their first baseline)
	// Fill is an explicit stretch across the parent (align-self: stretch,
	// or width: 100% in a column that centres its items).
	Fill
)

// Layout is what styles.css says about a box's layout. Zero fields are
// unset: a later rule fills them, the defaults apply.
type Layout struct {
	Display Display
	// Row is flex-direction: row (display: flex's default); Column says
	// column explicitly. Block is always a column.
	Row, Column bool
	Gap         int // gap, or column-gap in a row
	RowGap      int // grid row gap; Gap when zero
	Cols        int // grid-template-columns: repeat(Cols, 1fr)
	Align       Align
	Justify     Align
	Wrap        bool // flex-wrap: wrap

	// The item in its parent.
	Grow      bool  // flex: 1 (expand along the parent's main axis)
	AlignSelf Align // align-self, or margin: auto across the axis
	// MarginStartAuto is margin-inline-start: auto in a row (pushes the
	// item and those after it to the end).
	MarginStartAuto bool

	Width, MinWidth, MaxWidth int  // px
	Height, MinHeight         int  // px
	MaxHeight                 int  // px: a scroller's most before it scrolls
	Scroll                    bool // overflow-y: auto
	ScrollX                   bool // overflow-x: auto
	// Scrollbar is a scroller whose bar takes room beside the content, as
	// a ::-webkit-scrollbar does, rather than floating over it.
	Scrollbar bool

	// Text.
	TextAlign Align // text-align (Start, Center, End)
	NoWrap    bool  // white-space: nowrap; with Ellipsis, text-overflow
	Pre       bool  // white-space: pre-wrap: the text as written, wrapped
	Ellipsis  bool
	Upper     bool // text-transform: uppercase
	// StrongWeight is <strong>'s weight inside the text ("700").
	StrongWeight string

	// IconSize is an <svg>'s box (or, on a parent, its svgs').
	IconSize int
	// Radius is a hand-drawn widget's corner radius (a flag's).
	Radius float64
	// Hidden is display: none from a class rule.
	Hidden bool
	// Keep keeps an empty text element's box.
	Keep bool
	// HideEmpty is :empty { display: none }: a text element with no text
	// has no box (a block's margins would otherwise remain).
	HideEmpty bool
	// Special hands the element to a hand-drawn widget.
	Special string
	// Abs is position: absolute (or fixed) inside the parent: out of the
	// flow, at Inset "top,end,bottom,start" in px ("" for auto), measured
	// from the parent's border box (CSS's padding box plus its border).
	Abs   bool
	Inset string
	// MidY centres a positioned child across its parent (top: 50% with
	// translateY(-50%)).
	MidY bool
	// NoPointer is pointer-events: none: presses go to what lies beneath.
	NoPointer bool
	// FitWidth is a shrink-to-fit box (a flex item that does not grow, or
	// a grid column sized by its content): its text asks for its unwrapped
	// width, as a max-content box does, rather than taking its column's.
	FitWidth bool
	// InlineLine is a nowrap, overflow: hidden, text-overflow: ellipsis
	// line of inline parts (text, then inline-blocks): when they do not
	// all fit, the line clips where it overflows, so the later parts go
	// and the first ellipsises.
	InlineLine bool
	// HiddenHeight: the rule's display beats the [hidden] attribute (the
	// user-agent's display: none loses to an author rule), so a hidden
	// element still lays out, empty: a box this tall, its margins.
	HiddenHeight int
}

// Insets reads Inset: each side and whether it is set.
func (l Layout) Insets() (v [4]int, set [4]bool) {
	for i, p := range strings.SplitN(l.Inset, ",", 4) {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		n, err := strconv.Atoi(p)
		if err == nil {
			v[i], set[i] = n, true
		}
	}
	return
}

func (l Layout) sig() string {
	return fmt.Sprintf("%d%v%v%d%d%d%v%v%v%v%d%d%d%d%d%v%v%v%s%d%v%v%d",
		l.Display, l.Row, l.Column, l.Cols, l.Align, l.Justify, l.Wrap, l.Grow, l.AlignSelf != 0, l.MarginStartAuto,
		l.Width, l.MaxWidth, l.Height, l.Gap, l.RowGap, l.Scroll, l.ScrollX, l.Scrollbar, l.Special, l.IconSize, l.NoPointer,
		l.InlineLine, l.HiddenHeight)
}

// IsRow reports children laid side by side.
func (l Layout) IsRow() bool {
	return l.Display == Flex && !l.Column || l.Row
}

// merge lays o's set fields over l.
func (l *Layout) merge(o Layout) {
	if o.Display != 0 {
		l.Display = o.Display
	}
	if o.Row {
		l.Row, l.Column = true, false
	}
	if o.Column {
		l.Column, l.Row = true, false
	}
	set := func(dst *int, v int) {
		if v != 0 {
			*dst = v
		}
	}
	set(&l.Gap, o.Gap)
	set(&l.RowGap, o.RowGap)
	set(&l.Cols, o.Cols)
	set(&l.Width, o.Width)
	set(&l.MinWidth, o.MinWidth)
	set(&l.MaxWidth, o.MaxWidth)
	set(&l.Height, o.Height)
	set(&l.MinHeight, o.MinHeight)
	set(&l.MaxHeight, o.MaxHeight)
	set(&l.IconSize, o.IconSize)
	if o.Radius != 0 {
		l.Radius = o.Radius
	}
	if o.Align != 0 {
		l.Align = o.Align
	}
	if o.Justify != 0 {
		l.Justify = o.Justify
	}
	if o.AlignSelf != 0 {
		l.AlignSelf = o.AlignSelf
	}
	if o.TextAlign != 0 {
		l.TextAlign = o.TextAlign
	}
	l.Wrap = l.Wrap || o.Wrap
	l.Grow = l.Grow || o.Grow
	l.MarginStartAuto = l.MarginStartAuto || o.MarginStartAuto
	l.Scroll = l.Scroll || o.Scroll
	l.ScrollX = l.ScrollX || o.ScrollX
	l.Scrollbar = l.Scrollbar || o.Scrollbar
	l.NoWrap = l.NoWrap || o.NoWrap
	l.Pre = l.Pre || o.Pre
	l.Ellipsis = l.Ellipsis || o.Ellipsis
	l.Upper = l.Upper || o.Upper
	l.Hidden = l.Hidden || o.Hidden
	l.Keep = l.Keep || o.Keep
	l.HideEmpty = l.HideEmpty || o.HideEmpty
	if o.StrongWeight != "" {
		l.StrongWeight = o.StrongWeight
	}
	if o.Special != "" {
		l.Special = o.Special
	}
	l.Abs = l.Abs || o.Abs
	l.MidY = l.MidY || o.MidY
	l.NoPointer = l.NoPointer || o.NoPointer
	l.FitWidth = l.FitWidth || o.FitWidth
	l.InlineLine = l.InlineLine || o.InlineLine
	if o.HiddenHeight != 0 {
		l.HiddenHeight = o.HiddenHeight
	}
	if o.Inset != "" {
		l.Inset = o.Inset
	}
}

// Rule is a selector and the layout it gives.
type Rule struct {
	Sel string
	L   Layout
	sel selector
}

var rules []Rule

// Register adds rules; later rules win over earlier ones of the same or
// lower specificity, as in CSS. The screens' rule files call it from init.
func Register(rs ...Rule) {
	for _, r := range rs {
		s, err := parseSelector(r.Sel)
		if err != nil {
			panic(fmt.Sprintf("flow: rule %q: %v", r.Sel, err))
		}
		r.sel = s
		rules = append(rules, r)
	}
}

// LayoutOf is the cascade of every rule that matches n, by specificity
// then order, over the tag's default.
func LayoutOf(n *uitree.Node) Layout {
	var l Layout
	switch n.Tag {
	case "div", "section", "nav", "aside", "header", "footer", "main", "ul", "ol", "li", "p", "h1", "h2", "h3", "h4", "form", "label", "fieldset", "dl", "dt", "dd":
		l.Display = Block
	}
	if s := n.CSS("display"); s != "" {
		switch s {
		case "flex", "inline-flex":
			l.Display = Flex
		case "grid":
			l.Display = Grid
		case "block":
			l.Display = Block
		}
	}
	best := make([]int, 0, 4)
	for i := range rules {
		if rules[i].sel.match(n) {
			best = append(best, i)
		}
	}
	// Stable by specificity: equal specificity keeps source order.
	for i := 1; i < len(best); i++ {
		for j := i; j > 0 && rules[best[j]].sel.spec < rules[best[j-1]].sel.spec; j-- {
			best[j], best[j-1] = best[j-1], best[j]
		}
	}
	for _, i := range best {
		l.merge(rules[i].L)
	}
	return l
}

// selector is a compound selector (tag, #id, .classes) with optional
// ancestors: ".a .b", ".a > .b".
type selector struct {
	parts []compound // last is the subject
	child []bool     // child[i]: parts[i] is the direct parent of parts[i+1]
	spec  int
}

type compound struct {
	tag     string
	id      string
	classes []string
	not     []string // :not(.x)
}

func parseSelector(s string) (selector, error) {
	var sel selector
	fields := strings.Fields(s)
	direct := false
	for _, f := range fields {
		if f == ">" {
			direct = true
			continue
		}
		c, err := parseCompound(f)
		if err != nil {
			return sel, err
		}
		if len(sel.parts) > 0 {
			sel.child = append(sel.child, direct)
		}
		direct = false
		sel.parts = append(sel.parts, c)
		if c.id != "" {
			sel.spec += 100
		}
		sel.spec += 10 * (len(c.classes) + len(c.not))
		if c.tag != "" {
			sel.spec++
		}
	}
	if len(sel.parts) == 0 {
		return sel, fmt.Errorf("empty selector")
	}
	return sel, nil
}

func parseCompound(s string) (compound, error) {
	var c compound
	for s != "" {
		// :disabled and :not(:disabled) are the one pseudo-class a rule
		// needs: the element's disabled state, kept as a reserved class.
		if rest, ok := strings.CutPrefix(s, ":not(:disabled)"); ok {
			c.not = append(c.not, disabledState)
			s = rest
			continue
		}
		if rest, ok := strings.CutPrefix(s, ":disabled"); ok {
			c.classes = append(c.classes, disabledState)
			s = rest
			continue
		}
		if rest, ok := strings.CutPrefix(s, ":not(."); ok {
			end := strings.IndexByte(rest, ')')
			if end < 0 {
				return c, fmt.Errorf("unclosed :not")
			}
			c.not = append(c.not, rest[:end])
			s = rest[end+1:]
			continue
		}
		i := 1
		for i < len(s) && s[i] != '.' && s[i] != '#' && s[i] != ':' {
			i++
		}
		tok := s[:i]
		switch tok[0] {
		case '.':
			c.classes = append(c.classes, tok[1:])
		case '#':
			c.id = tok[1:]
		case ':':
			return c, fmt.Errorf("unsupported %q", tok)
		default:
			c.tag = tok
		}
		s = s[i:]
	}
	return c, nil
}

// disabledState stands for :disabled among a compound's classes.
const disabledState = ":disabled"

// has is n.Has, with :disabled for the element's disabled state.
func has(n *uitree.Node, cl string) bool {
	if cl == disabledState {
		return n.Disabled
	}
	return n.Has(cl)
}

func (c compound) match(n *uitree.Node) bool {
	if n == nil || n.IsText() {
		return false
	}
	if c.tag != "" && c.tag != "*" && n.Tag != c.tag {
		return false
	}
	if c.id != "" && n.ID != c.id {
		return false
	}
	for _, cl := range c.classes {
		if !has(n, cl) {
			return false
		}
	}
	for _, cl := range c.not {
		if has(n, cl) {
			return false
		}
	}
	return true
}

func (s selector) match(n *uitree.Node) bool {
	last := len(s.parts) - 1
	if !s.parts[last].match(n) {
		return false
	}
	x := n.Parent()
	for i := last - 1; i >= 0; i-- {
		if s.child[i] {
			if !s.parts[i].match(x) {
				return false
			}
			x = x.Parent()
			continue
		}
		for x != nil && !s.parts[i].match(x) {
			x = x.Parent()
		}
		if x == nil {
			return false
		}
		x = x.Parent()
	}
	return true
}
