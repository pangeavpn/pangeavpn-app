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

	// Content is a pseudo-element's content: a rule whose selector ends in
	// ::before or ::after and sets it makes the box.
	Content Content
	// Order is a flex item's order: children are laid out by it, then
	// as written.
	Order int
	// Reverse is flex-direction: row-reverse.
	Reverse bool
	// NoGrow is flex: none over an earlier rule's flex: 1;
	// NoMarginAuto is a margin-inline-start that is no longer auto.
	NoGrow, NoMarginAuto bool
	// Tracks is a CSS grid's grid-template-columns: "auto 1fr auto", px
	// widths, or "fill 240" for repeat(auto-fill, minmax(240px, 1fr)).
	// Rows are auto, as many as the items need (grid.go).
	Tracks string
	// GridCol and GridRow place a grid item: "2", "1 / 3", "1 / -1"
	// (empty: auto-placed).
	GridCol, GridRow string
	// FullLine is flex-basis: 100% in a wrapping row: the item takes a
	// line of its own (as wide as MaxWidth allows).
	FullLine bool
	// MidX centres a positioned child along its parent (left: 50% and a
	// negative margin of half its width).
	MidX bool
	// Behind is z-index: -1: a positioned child drawn under its parent's
	// content (and its background, which the parent's own box draws).
	Behind bool
	// FracX and FracW place a positioned child by its parent's width:
	// left: FracX, width: FracW (fractions, so 130% is 1.3), its height
	// the width over Aspect (aspect-ratio), centred across with MidY.
	FracX, FracW, Aspect float64
	// ClipCircle is clip-path: circle(r) on a hand-drawn widget (a flag):
	// the circle of that radius at its centre. NoRing drops the flag's
	// hairline ring (box-shadow: none).
	ClipCircle float64
	NoRing     bool
	// Bleed is a hand-drawn widget's negative margin, margin: -V -H as
	// {V, H}: it takes that much less room than it draws.
	Bleed [2]int
	// Class is a CSS class the element takes while the rule matches, for
	// what GTK CSS cannot select (a :has() state).
	Class string
	// Clip is overflow: hidden: the box clips what it holds to its
	// rounded corners.
	Clip bool
}

// Content is CSS content: a string, a custom property of <html> holding
// one (var(--x), as index.ts writes them, quoted), or none. Zero is unset.
type Content struct {
	Set  bool
	Text string
	Var  string
	None bool
}

// Str is content: "s".
func Str(s string) Content { return Content{Set: true, Text: s} }

// Var is content: var(--name).
func Var(name string) Content { return Content{Set: true, Var: name} }

// NoContent is content: none.
var NoContent = Content{Set: true, None: true}

// Zero is an explicit 0 for a size or gap, which overrides an earlier
// rule's value where a plain 0 would leave it (0 is unset).
const Zero = -1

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
	return fmt.Sprintf("%d%v%v%d%d%d%v%v%v%v%d%d%d%d%d%v%v%v%s%d%v%v%d|%s",
		l.Display, l.Row, l.Column, l.Cols, l.Align, l.Justify, l.Wrap, l.Grow, l.AlignSelf != 0, l.MarginStartAuto,
		l.Width, l.MaxWidth, l.Height, l.Gap, l.RowGap, l.Scroll, l.ScrollX, l.Scrollbar, l.Special, l.IconSize, l.NoPointer,
		l.InlineLine, l.HiddenHeight, l.Tracks) + fmt.Sprintf("|%v|%v|%v|%v|%v", l.Radius, l.ClipCircle, l.NoRing, l.Bleed, l.Clip)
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
	if o.Content.Set {
		l.Content = o.Content
	}
	if o.Order != 0 {
		l.Order = o.Order
	}
	l.Reverse = l.Reverse || o.Reverse
	if o.NoGrow {
		l.Grow = false
	}
	if o.NoMarginAuto {
		l.MarginStartAuto = false
	}
	if o.Tracks != "" {
		l.Tracks = o.Tracks
	}
	if o.GridCol != "" {
		l.GridCol = o.GridCol
	}
	if o.GridRow != "" {
		l.GridRow = o.GridRow
	}
	l.FullLine = l.FullLine || o.FullLine
	l.MidX = l.MidX || o.MidX
	l.Behind = l.Behind || o.Behind
	if o.FracW != 0 {
		l.FracX, l.FracW = o.FracX, o.FracW
	}
	if o.Aspect != 0 {
		l.Aspect = o.Aspect
	}
	if o.ClipCircle != 0 {
		l.ClipCircle = o.ClipCircle
	}
	l.NoRing = l.NoRing || o.NoRing
	if o.Bleed != [2]int{} {
		l.Bleed = o.Bleed
	}
	if o.Class != "" {
		l.Class = o.Class
	}
	if o.Clip {
		l.Clip = true
	}
}

// zeroes turns the explicit zeros (Zero) a cascade left into 0.
func (l *Layout) zeroes() {
	for _, p := range []*int{&l.Gap, &l.RowGap, &l.Width, &l.MinWidth, &l.MaxWidth, &l.Height, &l.MinHeight, &l.MaxHeight, &l.Bleed[0], &l.Bleed[1]} {
		if *p == Zero {
			*p = 0
		}
	}
	if l.Radius == Zero {
		l.Radius = 0
	}
}

// Rule is a selector and the layout it gives.
type Rule struct {
	Sel string
	L   Layout
	sel selector
}

// rules are the elements' rules; pseudoRules the ::before and ::after
// ones, kept apart so an element is not matched against them thrice.
var rules, pseudoRules []Rule

// Register adds rules; later rules win over earlier ones of the same or
// lower specificity, as in CSS. The screens' rule files call it from init.
func Register(rs ...Rule) {
	for _, r := range rs {
		s, err := parseSelector(r.Sel)
		if err != nil {
			panic(fmt.Sprintf("flow: rule %q: %v", r.Sel, err))
		}
		r.sel = s
		if s.pseudo != "" {
			pseudoRules = append(pseudoRules, r)
		} else {
			rules = append(rules, r)
		}
	}
}

// LayoutOf is the cascade of every rule that matches n, by specificity
// then order, over the tag's default.
func LayoutOf(n *uitree.Node) Layout {
	l := cascade(n, "", tagDefault(n))
	l.zeroes()
	return l
}

// PseudoOf is the cascade for n's ::before ("before") or ::after
// ("after"): an inline box unless a rule says otherwise.
func PseudoOf(n *uitree.Node, which string) Layout {
	l := cascade(n, which, Layout{})
	l.zeroes()
	return l
}

func tagDefault(n *uitree.Node) Layout {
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
	return l
}

// cascade lays the rules for n (or its pseudo-element) over l.
func cascade(n *uitree.Node, pseudo string, l Layout) Layout {
	rules := rules
	if pseudo != "" {
		rules = pseudoRules
	}
	best := make([]int, 0, 4)
	for i := range rules {
		if rules[i].sel.pseudo == pseudo && rules[i].sel.match(n) {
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
