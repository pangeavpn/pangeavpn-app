//go:build linux

package gtkui

import (
	"log"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/cairo"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/flow"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui"
)

// flowView builds GTK widgets from flow plans and keeps them in step with
// the presenter: each element's widget is kept by nid and updated in place
// while its kind and layout hold, so typing, scrolling and focus survive
// patches. Element classes become CSS classes and ids become widget names
// (the parity maps' names), so the stylesheet and --dump-layout see the
// renderer's vocabulary.
type flowView struct {
	s     *Shell
	nodes map[int64]*flowWidget
	gen   uint64
	// sent is the layout last reported to the presenter, by nid.
	sent       map[int64]ui.Geometry
	geomQueued bool
	// seenRows are the excluded-apps rows reported in view,
	// splitSectionIn whether the split tunnelling section is, seenWait
	// the frames waited for rows GTK had not laid out and seenTick a wait
	// queued (flowseen.go).
	seenRows       map[int64]bool
	splitSectionIn bool
	seenWait       int
	seenTick       bool
	// acc reads what each element says to assistive technology (a11y.go).
	acc accReader
}

// container is a box or grid a flow widget is packed in.
type container interface {
	gtk.Widgetter
	Remove(child gtk.Widgetter)
}

type flowWidget struct {
	sig  string
	seen uint64
	nid  int64

	outer gtk.Widgetter // what the parent packs: main, or its clamp/scroller
	main  *gtk.Widget   // carries the classes, name, tooltip
	frame *gtk.Widget   // the scroller of an overflow box, classes too (nil)
	inner container     // children go here (Box, Button with children)
	grid  *gtk.Grid
	lbl   *gtk.Label
	btn   *gtk.Button
	entry *gtk.Entry
	ic    *icon
	img   *picture
	flag  *flag
	knob  *gtk.Box
	spin  *spinner
	fill  *gtk.Box // a "bar" special's fill

	in   container    // where outer is packed, nil when not
	over *gtk.Overlay // holds the box and the positioned children
	// btnOver: over is a button's child, so its positioned children are
	// placed from the button's border box (positioned). pos are the
	// positioned children's layouts, by widget.
	btnOver bool
	pos     map[uintptr]flow.Layout
	// gridLM and wrapLM lay out a CSS grid (Tracks) and a wrapping row.
	gridLM  *gridLayout
	wrapLM  *wrapLayout
	kids    []int64
	id      string
	classes []string
	markup  string

	applying, pending bool

	// sw is the scroller of an overflow box (nil otherwise); wantTop is a
	// scrollTop its content was not yet tall enough for (-1: none).
	sw      *gtk.ScrolledWindow
	wantTop float64

	// acc is what the widget's accessible side was last told (a11y.go).
	acc flowAcc
}

func newFlowView(s *Shell) *flowView {
	return &flowView{s: s, nodes: map[int64]*flowWidget{}, sent: map[int64]ui.Geometry{}, seenRows: map[int64]bool{}}
}

// begin starts a pass; end drops the widgets of elements no longer drawn.
func (f *flowView) begin() { f.gen++ }

func (f *flowView) end() {
	for nid, w := range f.nodes {
		if w.seen != f.gen {
			f.detach(w)
			delete(f.nodes, nid)
		}
	}
	f.queueGeometry()
}

func (f *flowView) detach(w *flowWidget) {
	if w.in != nil {
		w.in.Remove(w.outer)
		w.in = nil
	}
}

// render returns the widget for it, built or updated.
func (f *flowView) render(it flow.Item) gtk.Widgetter {
	acc := f.accessible(it.NID)
	w := f.nodes[it.NID]
	// A widget takes its accessible role once, so another role is another
	// widget, as another kind is.
	if w == nil || w.sig != it.Sig() || w.acc.role != acc.Role {
		if w != nil {
			f.detach(w)
		}
		w = f.build(it)
		w.setRole(acc.Role)
		f.nodes[it.NID] = w
	}
	w.seen = f.gen
	f.update(w, it)
	w.accessible(acc)
	return w.outer
}

func xalign(a flow.Align) float32 {
	switch a {
	case flow.Center:
		return 0.5
	case flow.End:
		return 1
	}
	return 0
}

func (f *flowView) newLabel(it flow.Item) *gtk.Label {
	l := gtk.NewLabel("")
	l.SetXAlign(xalign(it.Layout.TextAlign))
	l.SetYAlign(0)
	switch {
	case it.Layout.Ellipsis:
		l.SetEllipsize(pango.EllipsizeEnd)
		l.SetSingleLineMode(true)
	case it.Layout.NoWrap:
		l.SetSingleLineMode(true)
	default:
		l.SetWrap(true)
		l.SetWrapMode(pango.WrapWordChar)
		// A paragraph wraps at its column's width rather than asking for
		// its unwrapped width: CSS blocks are as wide as their container.
		l.SetMaxWidthChars(1)
	}
	if it.Layout.TextAlign == flow.Center {
		l.SetJustify(gtk.JustifyCenter)
	} else if it.Layout.TextAlign == flow.End {
		l.SetJustify(gtk.JustifyRight)
	}
	l.ConnectActivateLink(func(uri string) bool {
		if nid, ok := flow.LinkNID(uri); ok {
			f.s.sess.Click(f.s.sess.Document().ByNID(nid))
		}
		return true
	})
	return l
}

// newBox makes the box w's children go in (w.inner, and w.grid, w.gridLM
// or w.wrapLM when it lays them out so) and returns it.
func (f *flowView) newBox(w *flowWidget, l flow.Layout) gtk.Widgetter {
	rg := l.RowGap
	if rg == 0 {
		rg = l.Gap
	}
	if l.Display == flow.Grid && l.Tracks != "" {
		b, lm := newGridBox(flow.GridPlan{Tracks: l.Tracks, ColGap: l.Gap, RowGap: rg, Align: l.Align})
		w.inner, w.gridLM = b, lm
		return b
	}
	if l.Display == flow.Grid && l.Cols > 0 {
		g := gtk.NewGrid()
		g.SetColumnHomogeneous(true)
		g.SetColumnSpacing(uint(l.Gap))
		g.SetRowSpacing(uint(rg))
		w.inner, w.grid = g, g
		return g
	}
	if l.Wrap {
		b, lm := newWrapBox(l.Gap, rg, l.Justify)
		w.inner, w.wrapLM = b, lm
		return b
	}
	if l.InlineLine {
		b := newInlineLine()
		w.inner = b
		return b
	}
	b := box(!l.IsRow(), l.Gap)
	w.inner = b
	return b
}

// wirePositioned has w.over place its positioned children: inside a
// button, from the button's border box (the overlay is the button's
// content box); in a box, those placed by the box's width (FracW). The
// rest the overlay places by their alignment and margins (placeChild).
func (f *flowView) wirePositioned(w *flowWidget) {
	w.pos = map[uintptr]flow.Layout{}
	w.over.ConnectGetChildPosition(func(child gtk.Widgetter) (*gdk.Rectangle, bool) {
		l, ok := w.pos[coreglib.InternObject(child).Native()]
		if !ok || !w.btnOver && l.FracW == 0 {
			// GTK's handler places it; the rectangle is copied out all the
			// same, so it must be one.
			r := gdk.NewRectangle(0, 0, 0, 0)
			return &r, false
		}
		r := w.positioned(gtk.BaseWidget(child), l)
		return &r, true
	})
}

// positioned is where a position: absolute child goes in w.over: at its
// insets from the containing box (top,end,bottom,start), centred by MidX
// and MidY, or at FracX and FracW of the box's width and as tall as that
// over Aspect; mirrored in RTL.
func (w *flowWidget) positioned(c *gtk.Widget, l flow.Layout) gdk.Rectangle {
	W, H := w.over.Width(), w.over.Height()
	ox, oy := 0, 0
	if w.btnOver {
		// The overlay is the button's content box; insets are from its
		// border box, which takes the padding and border too.
		sc := w.btn.StyleContext()
		p, b := sc.Padding(), sc.Border()
		ox, oy = int(p.Left()+b.Left()), int(p.Top()+b.Top())
		W += ox + int(p.Right()+b.Right())
		H += oy + int(p.Bottom()+b.Bottom())
	}
	v, set := l.Insets()
	_, nw, _, _ := c.Measure(gtk.OrientationHorizontal, -1)
	cw := nw
	switch {
	case l.FracW > 0:
		cw = int(math.Round(float64(W) * l.FracW))
	case set[1] && set[3]:
		cw = W - v[1] - v[3]
	}
	x := 0
	switch {
	case l.FracW > 0:
		x = int(math.Round(float64(W) * l.FracX))
	case l.MidX:
		x = (W - cw) / 2
	case set[3]:
		x = v[3]
	case set[1]:
		x = W - v[1] - cw
	}
	_, ch, _, _ := c.Measure(gtk.OrientationVertical, max(cw, 0))
	switch {
	case l.Aspect > 0:
		ch = int(math.Round(float64(cw) / l.Aspect))
	case set[0] && set[2]:
		ch = H - v[0] - v[2]
	}
	y := 0
	switch {
	case l.MidY:
		y = (H - ch) / 2
	case set[0]:
		y = v[0]
	case set[2]:
		y = H - v[2] - ch
	}
	if w.over.Direction() == gtk.TextDirRTL {
		x = W - x - cw
	}
	return gdk.NewRectangle(x-ox, y-oy, max(cw, 0), max(ch, 0))
}

// overlayContainer removes a positioned child from its overlay.
type overlayContainer struct{ *gtk.Overlay }

func (c overlayContainer) Remove(child gtk.Widgetter) { c.Overlay.RemoveOverlay(child) }

func (f *flowView) build(it flow.Item) *flowWidget {
	w := &flowWidget{sig: it.Sig(), nid: it.NID, wantTop: -1}
	nid := it.NID
	click := func() { f.s.sess.Click(f.s.sess.Document().ByNID(nid)) }
	var main gtk.Widgetter
	switch it.Kind {
	case flow.Text:
		w.lbl = f.newLabel(it)
		main = w.lbl
	case flow.Button:
		w.btn = button(nil)
		w.btn.ConnectClicked(click)
		// pointerenter: the split tunnelling picker's starts the app scan
		// before it opens.
		hover := gtk.NewEventControllerMotion()
		hover.ConnectEnter(func(float64, float64) { f.s.sess.PointerEnter(f.s.sess.Document().ByNID(nid)) })
		w.btn.AddController(hover)
		if len(it.Children) > 0 || it.Runs == nil {
			c := f.newBox(w, it.Layout)
			if strings.HasSuffix(w.sig, "|abs") {
				// Positioned children (a poster row's flag behind its text)
				// sit over the button's content, in an overlay.
				w.over = gtk.NewOverlay()
				w.over.SetChild(c)
				w.btnOver = true
				f.wirePositioned(w)
				w.btn.SetChild(w.over)
			} else {
				w.btn.SetChild(c)
			}
		} else {
			w.lbl = f.newLabel(it)
			w.lbl.SetYAlign(0.5)
			if it.Layout.TextAlign == 0 {
				// A button centres its line unless text-align says otherwise.
				w.lbl.SetXAlign(0.5)
				w.lbl.SetJustify(gtk.JustifyCenter)
			}
			w.btn.SetChild(w.lbl)
		}
		main = w.btn
	case flow.Entry:
		w.entry = gtk.NewEntry()
		if it.InputType == "password" {
			w.entry.SetVisibility(false)
		}
		w.entry.SetAlignment(xalign(it.Layout.TextAlign))
		f.wireEntry(w)
		main = w.entry
	case flow.Check:
		// A pill switch drawn on the checkbox (styles.css); the knob slides.
		w.btn = button(nil, "switch")
		w.knob = box(false, 0, "switch-knob")
		w.knob.SetVAlign(gtk.AlignCenter)
		w.btn.SetChild(w.knob)
		w.btn.ConnectClicked(click)
		main = w.btn
	case flow.Select:
		w.btn = button(nil, "select")
		w.lbl = gtk.NewLabel("")
		w.lbl.SetXAlign(0)
		w.lbl.SetEllipsize(pango.EllipsizeEnd)
		w.btn.SetChild(w.lbl)
		w.btn.ConnectClicked(func() {
			click()
			f.openSelect(w)
		})
		main = w.btn
	case flow.Icon:
		iw, ih := iconSize(it), iconSize(it)
		if it.Layout.Width > 0 && it.Layout.Height > 0 {
			// A box that is not square (a 40x28 preview).
			iw, ih = it.Layout.Width, it.Layout.Height
		}
		w.ic = newIcon(iw, ih)
		main = w.ic
	case flow.Image:
		w.img = newPicture(max(it.Layout.Width, 1), max(it.Layout.Height, 1))
		main = w.img
	case flow.Special:
		main = f.buildSpecial(w, it)
	default:
		c := f.newBox(w, it.Layout)
		main = c
		if strings.HasSuffix(w.sig, "|abs") {
			// position: absolute children sit over the box, in an overlay
			// the size of the box's border box.
			w.over = gtk.NewOverlay()
			w.over.SetChild(c)
			f.wirePositioned(w)
		}
		if it.Tag == "label" || it.Has("clickable") {
			// <label> forwards its click to its control in the presenter.
			g := gtk.NewGestureClick()
			g.ConnectReleased(func(int, float64, float64) { click() })
			gtk.BaseWidget(c).AddController(g)
			gtk.BaseWidget(c).SetCursorFromName("pointer")
		}
	}
	w.main = gtk.BaseWidget(main)
	w.outer = main
	if it.Layout.Clip {
		// overflow: hidden, to the rounded corners.
		w.main.SetOverflow(gtk.OverflowHidden)
	}
	if w.over != nil && !w.btnOver {
		w.outer = w.over
	}
	if w.flag != nil && (it.Layout.Bleed != [2]int{}) {
		// margin: -V -H: the flag draws past the room it takes.
		w.outer = newBleed(w.flag, it.Layout.Bleed[0], it.Layout.Bleed[1])
	}
	if it.Has("pseudo-before") || it.Has("pseudo-after") {
		// A pseudo-element's press is its element's.
		gtk.BaseWidget(w.outer).SetCanTarget(false)
	}
	l := it.Layout
	if l.Width > 0 || l.MinWidth > 0 || l.Height > 0 || l.MinHeight > 0 {
		w.main.SetSizeRequest(max(l.Width, l.MinWidth, -1), max(l.Height, l.MinHeight, -1))
	}
	if l.Scroll || l.ScrollX {
		sw := gtk.NewScrolledWindow()
		hp, vp := gtk.PolicyNever, gtk.PolicyNever
		if l.ScrollX {
			hp = gtk.PolicyAutomatic
		}
		if l.Scroll {
			vp = gtk.PolicyAutomatic
		}
		sw.SetPolicy(hp, vp)
		sw.SetPropagateNaturalHeight(true)
		if l.MaxHeight > 0 {
			sw.SetMaxContentHeight(l.MaxHeight)
		}
		sw.SetPropagateNaturalWidth(!l.ScrollX)
		if l.Scrollbar {
			sw.SetOverlayScrolling(false)
		}
		sw.SetChild(w.outer)
		w.outer = sw
		// The scroller carries the classes too, so a sheet can draw the
		// frame's shadow outside its clip (scrolledwindow.x) and the card
		// on the box (box.x).
		w.frame = gtk.BaseWidget(sw)
		w.sw = sw
		f.wireScroller(w)
	}
	if mw := max(l.Width, l.MaxWidth); mw > 0 {
		c := adw.NewClamp()
		c.SetUnit(adw.LengthUnitPx)
		c.SetMaximumSize(mw)
		c.SetTighteningThreshold(mw)
		c.SetChild(w.outer)
		w.outer = c
	}
	if l.NoPointer {
		// pointer-events: none: the press reaches what lies beneath.
		gtk.BaseWidget(w.outer).SetCanTarget(false)
	}
	return w
}

func iconSize(it flow.Item) int {
	if it.Layout.IconSize > 0 {
		return it.Layout.IconSize
	}
	if it.Layout.Width > 0 {
		return it.Layout.Width
	}
	return 16
}

func (f *flowView) update(w *flowWidget, it flow.Item) {
	// Classes: exactly the element's (and its states).
	for _, c := range w.classes {
		if !slices.Contains(it.Classes, c) {
			w.main.RemoveCSSClass(c)
			if w.frame != nil {
				w.frame.RemoveCSSClass(c)
			}
		}
	}
	for _, c := range it.Classes {
		if !slices.Contains(w.classes, c) {
			w.main.AddCSSClass(c)
			if w.frame != nil {
				w.frame.AddCSSClass(c)
			}
		}
	}
	w.classes = it.Classes
	w.id = it.ID
	if name := flowName(it); w.main.Name() != name {
		w.main.SetName(name)
	}
	if w.main.TooltipText() != it.Title {
		w.main.SetTooltipText(it.Title)
	}
	if w.main.Sensitive() == it.Disabled {
		w.main.SetSensitive(!it.Disabled)
	}

	switch it.Kind {
	case flow.Text:
		f.setMarkup(w, flow.Markup(it.Runs, strongWeight(it), it.Layout.Upper))
	case flow.Button:
		if w.lbl != nil {
			f.setMarkup(w, flow.Markup(it.Runs, strongWeight(it), it.Layout.Upper))
		}
	case flow.Entry:
		w.applying = true
		if w.entry.PlaceholderText() != it.Placeholder {
			w.entry.SetPlaceholderText(it.Placeholder)
		}
		if w.entry.MaxLength() != it.MaxLength {
			w.entry.SetMaxLength(it.MaxLength)
		}
		if !w.pending && w.entry.Text() != it.Value {
			pos := w.entry.Position()
			w.entry.SetText(it.Value)
			w.entry.SetPosition(min(pos, len([]rune(it.Value))))
		}
		w.applying = false
	case flow.Check:
		if it.Checked {
			w.knob.SetHAlign(gtk.AlignEnd)
		} else {
			w.knob.SetHAlign(gtk.AlignStart)
		}
	case flow.Select:
		label := ""
		for _, o := range it.Options {
			if o.Value == it.Value {
				label = o.Label
			}
		}
		setText(w.lbl, label)
	case flow.Icon:
		w.ic.set(it.SVG)
	case flow.Image:
		w.img.set(it.Src)
	case flow.Special:
		f.updateSpecial(w, it)
	}
	if w.inner != nil {
		f.packChildren(w, it)
	}
}

func strongWeight(it flow.Item) string {
	if it.Layout.StrongWeight != "" {
		return it.Layout.StrongWeight
	}
	return "700"
}

func (f *flowView) setMarkup(w *flowWidget, m string) {
	if m != w.markup {
		w.markup = m
		w.lbl.SetMarkup(m)
	}
}

// flowName is the widget's name: the element id in PascalCase (the
// parity maps' native names), or its first class.
func flowName(it flow.Item) string {
	if it.ID != "" {
		return strings.ToUpper(it.ID[:1]) + it.ID[1:]
	}
	if len(it.Classes) > 0 {
		return it.Classes[0]
	}
	return ""
}

// maxContentChars is a wrapping label's max-width-chars when it asks for
// its unwrapped width, as a CSS max-content box does (with
// natural-wrap-mode none, which is what lets it).
const maxContentChars = 10000

// packChildren renders the children and packs them in order, moving
// only when the list changed.
func (f *flowView) packChildren(w *flowWidget, it flow.Item) {
	l := it.Layout
	row := l.IsRow()
	pl := l
	for _, c := range it.Children {
		if c.Layout.Grow && !c.Layout.Abs {
			// A growing item takes the free space: justify-content has
			// none left to place.
			pl.Justify = flow.Stretch
		}
	}
	// Positioned children are out of the flow: justify-content places
	// the others, counted among themselves.
	inFlow := 0
	for _, c := range it.Children {
		if !c.Layout.Abs {
			inFlow++
		}
	}
	flowIndex := 0
	outs := make([]gtk.Widgetter, len(it.Children))
	nids := make([]int64, len(it.Children))
	relaid := false
	for i, c := range it.Children {
		outs[i] = f.render(c)
		nids[i] = c.NID
		cw := f.nodes[c.NID]
		key := coreglib.InternObject(outs[i]).Native()
		switch {
		case w.gridLM != nil:
			if old, ok := w.gridLM.items[key]; !ok || old.GridCol != c.Layout.GridCol || old.GridRow != c.Layout.GridRow || old.AlignSelf != c.Layout.AlignSelf {
				relaid = true
			}
			w.gridLM.items[key] = c.Layout
		case w.wrapLM != nil:
			if w.wrapLM.full[key] != c.Layout.FullLine || w.wrapLM.grow[key] != c.Layout.Grow {
				relaid = true
			}
			w.wrapLM.full[key] = c.Layout.FullLine
			w.wrapLM.grow[key] = c.Layout.Grow
		}
		if c.Layout.Abs && w.over != nil {
			if old, ok := w.pos[key]; !ok || old.Inset != c.Layout.Inset || old.MidX != c.Layout.MidX || old.MidY != c.Layout.MidY || old.FracX != c.Layout.FracX || old.FracW != c.Layout.FracW || old.Aspect != c.Layout.Aspect {
				relaid = true
			}
			w.pos[key] = c.Layout
		}
		if c.Layout.Abs && w.over != nil && (w.btnOver || c.Layout.FracW > 0) {
			// Placed by positioned: its rectangle is its box.
			cb := gtk.BaseWidget(outs[i])
			cb.SetHAlign(gtk.AlignFill)
			cb.SetVAlign(gtk.AlignFill)
			cb.SetMarginTop(0)
			cb.SetMarginEnd(0)
			cb.SetMarginBottom(0)
			cb.SetMarginStart(0)
		} else {
			f.placeChild(gtk.BaseWidget(outs[i]), c, pl, row, flowIndex, inFlow)
		}
		if !c.Layout.Abs {
			flowIndex++
		}
		if cw.lbl != nil && (c.Kind == flow.Text || c.Kind == flow.Button) && !c.Layout.NoWrap && !c.Layout.Ellipsis {
			// In a row a paragraph asks for its unwrapped width (flex items
			// start at max-content), and in a shrink-to-fit box; so does a
			// button's own line (Cancel and Send in .diagnostics-actions
			// otherwise broke after every letter); in a
			// column it takes the column's, or shrinks to fit when the
			// column aligns it (align-items: center).
			cross := l.Align
			if c.Layout.AlignSelf != 0 {
				cross = c.Layout.AlignSelf
			}
			want := 1
			if row || l.FitWidth || (cross != flow.Stretch && cross != flow.Fill) {
				want = maxContentChars
			}
			if cross == flow.Stretch && l.Align == flow.Stretch && c.Layout.AlignSelf == 0 && (c.Layout.Width > 0 || c.Layout.MaxWidth > 0) {
				// A block with a width sits at the start of its column
				// (placeChild) at that width, or its text's if narrower.
				want = maxContentChars
			}
			if cw.lbl.MaxWidthChars() != want {
				cw.lbl.SetMaxWidthChars(want)
			}
			// The natural width, unwrapped: inheriting the wrap mode,
			// WORD_CHAR's natural request is its minimum, one character,
			// whatever max-width-chars says.
			natural := gtk.NaturalWrapInherit
			if want == maxContentChars {
				natural = gtk.NaturalWrapNone
			}
			if cw.lbl.NaturalWrapMode() != natural {
				cw.lbl.SetNaturalWrapMode(natural)
			}
		}
	}
	if w.sw != nil && l.Scroll {
		// An empty overflow-y: auto box is 0px tall; GTK's scroller
		// otherwise keeps its scrollbar's minimum height (the device
		// limit screen's empty list took 54px).
		vp := gtk.PolicyAutomatic
		if len(it.Children) == 0 {
			vp = gtk.PolicyNever
		}
		if hp, cur := w.sw.Policy(); cur != vp {
			w.sw.SetPolicy(hp, vp)
		}
	}
	if relaid {
		gtk.BaseWidget(w.inner).QueueResize()
		if w.over != nil {
			w.over.QueueAllocate()
		}
	}
	// The same elements, each still packed: a child whose kind changed (a
	// test's result, hidden and then shown) is a new widget under the same
	// nid, and it is not in the box yet.
	unpacked := slices.ContainsFunc(nids, func(nid int64) bool { return f.nodes[nid].in == nil })
	if !unpacked && slices.Equal(nids, w.kids) {
		return
	}
	// Only what is still packed here: a kid may have moved to a parent
	// drawn earlier in this pass.
	for _, nid := range w.kids {
		if cw := f.nodes[nid]; cw != nil && (cw.in == w.inner || (w.over != nil && cw.in == container(overlayContainer{w.over}))) {
			f.detach(cw)
		}
	}
	for i, nid := range nids {
		cw := f.nodes[nid]
		f.detach(cw)
		switch {
		case w.over != nil && it.Children[i].Layout.Abs:
			w.over.AddOverlay(outs[i])
			cw.in = overlayContainer{w.over}
			continue
		case w.grid != nil:
			cols := max(l.Cols, 1)
			w.grid.Attach(outs[i], i%cols, i/cols, 1, 1)
		default:
			w.inner.(interface{ Append(gtk.Widgetter) }).Append(outs[i])
		}
		cw.in = w.inner
	}
	if w.over != nil {
		// z-index: -1: drawn first, under the content (the overlay draws
		// its children in order, its own child among them).
		var prev gtk.Widgetter
		for i, c := range it.Children {
			if c.Layout.Abs && c.Layout.Behind {
				gtk.BaseWidget(outs[i]).InsertAfter(w.over, prev)
				prev = outs[i]
			}
		}
	}
	w.kids = nids
}

// placeChild applies the parent's alignment and the child's flex to it.
func (f *flowView) placeChild(c *gtk.Widget, it flow.Item, parent flow.Layout, row bool, i, n int) {
	align := func(a flow.Align) gtk.Align {
		switch a {
		case flow.Start:
			return gtk.AlignStart
		case flow.Center:
			return gtk.AlignCenter
		case flow.End:
			return gtk.AlignEnd
		case flow.Baseline:
			return gtk.AlignBaseline
		}
		return gtk.AlignFill
	}
	cross := parent.Align
	if it.Layout.AlignSelf != 0 {
		cross = it.Layout.AlignSelf
	}
	// Text in a row sits at its own size; a block in a column fills.
	mainAlign := gtk.AlignFill
	expand := it.Layout.Grow
	switch parent.Justify {
	case flow.Center:
		// The first and last items take the free space either side, so
		// the run sits in the middle.
		switch {
		case n == 1:
			mainAlign, expand = gtk.AlignCenter, true
		case i == 0:
			mainAlign, expand = gtk.AlignEnd, true
		case i == n-1:
			mainAlign, expand = gtk.AlignStart, true
		default:
			mainAlign = gtk.AlignCenter
		}
	case flow.End:
		if i == 0 {
			mainAlign, expand = gtk.AlignEnd, true
		}
	case flow.Between:
		expand = true
		switch {
		case i == 0:
			mainAlign = gtk.AlignStart
		case i == n-1:
			mainAlign = gtk.AlignEnd
		default:
			mainAlign = gtk.AlignCenter
		}
	}
	if it.Layout.MarginStartAuto {
		mainAlign, expand = gtk.AlignEnd, true
	}
	if it.Layout.Abs {
		v, set := it.Layout.Insets()
		c.SetHAlign(gtk.AlignStart)
		c.SetVAlign(gtk.AlignStart)
		if set[0] {
			c.SetMarginTop(max(v[0], 0))
		}
		if set[1] {
			c.SetHAlign(gtk.AlignEnd)
			c.SetMarginEnd(max(v[1], 0))
		}
		if set[2] {
			c.SetVAlign(gtk.AlignEnd)
			c.SetMarginBottom(max(v[2], 0))
			if set[0] {
				c.SetVAlign(gtk.AlignFill)
			}
		}
		if set[3] {
			c.SetMarginStart(max(v[3], 0))
			if set[1] {
				c.SetHAlign(gtk.AlignFill)
			}
		}
		if it.Layout.MidY {
			c.SetVAlign(gtk.AlignCenter)
		}
		if it.Layout.MidX {
			c.SetHAlign(gtk.AlignCenter)
		}
		return
	}
	if parent.Display == flow.Grid && parent.Tracks != "" {
		// The grid places and aligns it in its cell (gridLayout);
		// margin-inline-start: auto puts it at the cell's end.
		c.SetHAlign(gtk.AlignFill)
		if it.Layout.MarginStartAuto {
			c.SetHAlign(gtk.AlignEnd)
		}
		c.SetVAlign(gtk.AlignFill)
		return
	}
	if parent.Display == flow.Grid {
		c.SetHAlign(gtk.AlignFill)
		c.SetVAlign(align(cross))
		return
	}
	if row {
		c.SetVAlign(align(cross))
		if !expand && mainAlign == gtk.AlignFill {
			mainAlign = gtk.AlignStart
		}
		if (it.Layout.FullLine || it.Layout.Grow) && parent.Wrap {
			// flex-basis: 100%, or flex-grow: its slot on the line is its
			// width (and not the free space beyond, a box's hexpand).
			mainAlign, expand = gtk.AlignFill, false
		}
		c.SetHAlign(mainAlign)
		c.SetHExpand(expand)
		return
	}
	if cross == flow.Stretch && (it.Layout.Width > 0 || it.Layout.MaxWidth > 0) && it.Layout.AlignSelf == 0 && parent.Align == flow.Stretch {
		// A block with a width sits at the start of its column.
		cross = flow.Start
	}
	c.SetHAlign(align(cross))
	c.SetVAlign(mainAlign)
	c.SetVExpand(expand)
}

// wireEntry sends edits to the presenter as input events with the caret,
// as field does for the sign-in screen's inputs.
func (f *flowView) wireEntry(w *flowWidget) {
	nid := w.nid
	w.entry.ConnectChanged(func() {
		if w.applying || w.pending {
			return
		}
		w.pending = true
		coreglib.IdleAdd(func() {
			w.pending = false
			f.s.sess.Input(f.s.sess.Document().ByNID(nid), w.entry.Text(), w.entry.Position())
		})
	})
	focus := gtk.NewEventControllerFocus()
	focus.ConnectEnter(func() {
		if n := f.s.sess.Document().ByNID(nid); n != nil {
			f.s.focusedID = n.ID
			f.s.sess.Focus(n)
		}
	})
	w.entry.AddController(focus)
}

// focusNID focuses an element's entry (a presenter focus/select request).
func (f *flowView) focusNID(nid int64, selectAll bool) bool {
	w := f.nodes[nid]
	if w == nil {
		return false
	}
	if w.entry == nil {
		// element.focus() on a button: an overlay that has just opened
		// takes the focus to its first control, so the keyboard and a
		// screen reader are in it and not on what it covers.
		return w.btn != nil && !selectAll && w.btn.GrabFocus()
	}
	w.entry.GrabFocus()
	if selectAll {
		w.entry.SelectRegion(0, -1)
	}
	return true
}

// Special widgets: what CSS draws that GTK widgets cannot.

func (f *flowView) buildSpecial(w *flowWidget, it flow.Item) gtk.Widgetter {
	nid := it.NID
	switch it.Special {
	case "close-x":
		// .update-close and its kin: font-size 0, an X of two 14x2 bars
		// in the button's colour.
		w.btn = button(nil)
		w.btn.ConnectClicked(func() { f.s.sess.Click(f.s.sess.Document().ByNID(nid)) })
		x := gtk.NewDrawingArea()
		x.SetHExpand(true)
		x.SetVExpand(true)
		x.SetCanTarget(false)
		setDraw(x, func(a *gtk.DrawingArea, cr *cairo.Context, aw, ah int) {
			col := a.Color()
			cr.SetSourceRGBA(float64(col.Red()), float64(col.Green()), float64(col.Blue()), float64(col.Alpha()))
			cx, cy := float64(aw)/2, float64(ah)/2
			for _, ang := range []float64{math.Pi / 4, -math.Pi / 4} {
				cr.Save()
				cr.Translate(cx, cy)
				cr.Rotate(ang)
				cr.Rectangle(-7, -1, 14, 2)
				cr.Fill()
				cr.Restore()
			}
		})
		w.btn.SetChild(x)
		return w.btn
	case "brand-mark":
		// logo-africa.png masked over the accent (.daemon-recovery-brand).
		m := brandMark(max(it.Layout.Width, 16), "accent")
		m.SetVAlign(gtk.AlignFill)
		return m
	case "spinner":
		size := max(it.Layout.Width, 14)
		w.spin = newSpinner(size, float64(max(it.Layout.Gap, 2)))
		return w.spin
	case "flag":
		fw, fh := it.Layout.Width, it.Layout.Height
		if fw == 0 {
			fw, fh = 25, 18
		}
		w.flag = newFlag(fw, fh, it.Layout.Radius)
		w.flag.circle = it.Layout.ClipCircle
		w.flag.ring = !it.Layout.NoRing && it.Layout.ClipCircle == 0
		return w.flag
	case "bar":
		// .load-bar: a track the element's size, its first child (.load-fill)
		// as wide as its inline width says.
		b := box(false, 0)
		w.fill = box(false, 0, "load-fill")
		w.fill.SetHAlign(gtk.AlignStart)
		w.fill.SetCanTarget(false)
		b.Append(w.fill)
		b.SetOverflow(gtk.OverflowHidden)
		return b
	}
	// Unknown: lay the children out as a box.
	return f.newBox(w, it.Layout)
}

func (f *flowView) updateSpecial(w *flowWidget, it flow.Item) {
	switch it.Special {
	case "flag":
		w.flag.set(it.SVG)
	case "bar":
		bw, bh := it.Layout.Width, it.Layout.Height
		w.fill.SetSizeRequest(int(float64(bw)*it.Fill+0.5), bh)
		w.fill.SetVisible(it.Fill > 0)
	}
}

// spinner is .spinner: a ring in the track colour with its top quarter
// in the active colour, turning every 0.85s.
type spinner struct {
	*gtk.DrawingArea
	width float64
	start time.Time
}

func newSpinner(size int, width float64) *spinner {
	s := &spinner{DrawingArea: gtk.NewDrawingArea(), width: width, start: time.Now()}
	s.SetContentWidth(size)
	s.SetContentHeight(size)
	s.SetHAlign(gtk.AlignCenter)
	s.SetVAlign(gtk.AlignCenter)
	s.SetCanTarget(false)
	setDraw(s.DrawingArea, func(_ *gtk.DrawingArea, cr *cairo.Context, w, h int) {
		r := (float64(min(w, h)) - s.width) / 2
		cx, cy := float64(w)/2, float64(h)/2
		track, active := token("spinner_track"), token("spinner_active")
		cr.SetLineWidth(s.width)
		cr.SetSourceRGBA(track.R, track.G, track.B, track.A)
		cr.Arc(cx, cy, r, 0, 2*math.Pi)
		cr.Stroke()
		turn := float64(time.Since(s.start)%(850*time.Millisecond)) / float64(850*time.Millisecond) * 2 * math.Pi
		cr.SetSourceRGBA(active.R, active.G, active.B, active.A)
		// border-top: the quarter centred on the top, turning clockwise.
		cr.Arc(cx, cy, r, -3*math.Pi/4+turn, -math.Pi/4+turn)
		cr.Stroke()
	})
	// It turns only while shown: GTK goes on calling a tick callback once
	// its widget is hidden (sixty times a second, from a timer, in a
	// hidden window), and a spinner stays in the tree after its modal goes.
	var tick uint
	s.ConnectMap(func() {
		if tick == 0 {
			tick = s.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
				s.QueueDraw()
				return true
			})
		}
	})
	s.ConnectUnmap(func() {
		if tick != 0 {
			s.RemoveTickCallback(tick)
			tick = 0
		}
	})
	return s
}

// scrollToEnd scrolls the overflow box named name (a flow widget's name:
// its element id in PascalCase, or its first class) to its end, for a
// preview's scroll:<name> step.
func (s *Shell) scrollToEnd(name string) {
	for _, w := range s.flow.nodes {
		if w.sw != nil && w.main.Name() == name {
			a := w.sw.VAdjustment()
			a.SetValue(a.Upper() - a.PageSize())
			return
		}
	}
	log.Printf("ui: preview scroll: no overflow box named %s", name)
}
