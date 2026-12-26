//go:build linux

package gtkui

import (
	"bytes"
	_ "embed"
	"html"
	"image/png"
	"math"
	"strings"

	"github.com/diamondburned/gotk4/pkg/cairo"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/stylesheet"
	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/svgdraw"
	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uitree"
	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/views"
)

// tokens is the current theme's colours, for what the shell paints by
// hand. The UI thread owns it.
var tokens = stylesheet.Tokens(views.Theme{Accent: views.DefaultAccent, AccentHover: views.DefaultAccentHover})

func token(name string) stylesheet.RGBA { return tokens[name] }

// cssVar resolves var(--name) in icon markup from the theme.
func cssVar(name string) ([4]float64, bool) {
	c, ok := tokens[strings.ReplaceAll(strings.TrimPrefix(name, "--"), "-", "_")]
	return [4]float64{c.R, c.G, c.B, c.A}, ok
}

// classes sets or clears CSS classes.
func setClass(w gtk.Widgetter, class string, on bool) {
	b := gtk.BaseWidget(w)
	if on {
		b.AddCSSClass(class)
	} else {
		b.RemoveCSSClass(class)
	}
}

func label(text string, classes ...string) *gtk.Label {
	l := gtk.NewLabel(text)
	l.SetXAlign(0)
	for _, c := range classes {
		l.AddCSSClass(c)
	}
	return l
}

func box(vertical bool, spacing int, classes ...string) *gtk.Box {
	o := gtk.OrientationHorizontal
	if vertical {
		o = gtk.OrientationVertical
	}
	b := gtk.NewBox(o, spacing)
	for _, c := range classes {
		b.AddCSSClass(c)
	}
	return b
}

// setText changes a label only when the text differs, so GTK does not
// relayout for nothing.
func setText(l *gtk.Label, text string) {
	if l.Text() != text {
		l.SetText(text)
	}
}

// runsMarkup is Pango markup for text with <strong> runs.
func runsMarkup(runs []views.Run, strongWeight string) string {
	var b strings.Builder
	for _, r := range runs {
		t := html.EscapeString(r.Text)
		if r.Strong {
			b.WriteString(`<span weight="` + strongWeight + `">` + t + `</span>`)
		} else {
			b.WriteString(t)
		}
	}
	return b.String()
}

func setMarkup(l *gtk.Label, markup string) {
	if l.Label() != markup || !l.UseMarkup() {
		l.SetMarkup(markup)
	}
}

// icon draws <svg> markup in the widget's CSS colour, as an inline SVG
// with currentColor strokes inherits the button's color.
type icon struct {
	*gtk.DrawingArea
	markup string
	ic     *svgdraw.Icon
}

func newIcon(w, h int) *icon {
	i := &icon{DrawingArea: gtk.NewDrawingArea()}
	i.SetContentWidth(w)
	i.SetContentHeight(h)
	i.SetHAlign(gtk.AlignCenter)
	i.SetVAlign(gtk.AlignCenter)
	i.SetCanTarget(false)
	setDraw(i.DrawingArea, func(area *gtk.DrawingArea, cr *cairo.Context, w, h int) {
		if i.ic == nil {
			return
		}
		col := area.Color()
		i.ic.Draw(canvas{cr}, 0, 0, float64(w), float64(h), svgdraw.Colors{
			Current: [4]float64{float64(col.Red()), float64(col.Green()), float64(col.Blue()), float64(col.Alpha())},
			Var:     cssVar,
		})
	})
	return i
}

// set takes new markup; unchanged markup is not parsed again.
func (i *icon) set(markup string) {
	if markup == i.markup {
		return
	}
	i.markup = markup
	i.ic = nil
	if markup != "" {
		i.ic, _ = svgdraw.Parse(markup)
	}
	i.QueueDraw()
}

// iconOf is the first <svg> under a node, as markup.
func iconOf(n *uitree.Node) string {
	if n == nil {
		return ""
	}
	if s := n.FindTag("svg"); s != nil {
		return s.SVGMarkup()
	}
	return ""
}

// flag is .region-flag: the flag's <svg> stretched over a rounded box
// (border-radius r) with a 1px hairline ring. CSS draws the ring outside
// the box (box-shadow 0 0 0 1px); a widget cannot paint outside itself, so
// it is laid over the flag's edge instead, keeping the flag where CSS puts it.
type flag struct {
	*gtk.DrawingArea
	markup string
	ic     *svgdraw.Icon
	radius float64
	// circle is clip-path: circle(r) at the centre, in place of the
	// rounded box; ring the hairline ring (box-shadow), which a circle
	// drops.
	circle float64
	ring   bool
}

func newFlag(w, h int, radius float64) *flag {
	f := &flag{DrawingArea: gtk.NewDrawingArea(), radius: radius, ring: true}
	f.SetContentWidth(w)
	f.SetContentHeight(h)
	f.SetHAlign(gtk.AlignStart)
	f.SetVAlign(gtk.AlignStart)
	f.SetCanTarget(false)
	setDraw(f.DrawingArea, func(_ *gtk.DrawingArea, cr *cairo.Context, w, h int) {
		fw, fh := float64(w), float64(h)
		c := canvas{cr}
		if f.ic == nil {
			return
		}
		cr.Save()
		c.NewPath()
		if f.circle > 0 {
			cr.Arc(fw/2, fh/2, f.circle, 0, 2*math.Pi)
		} else {
			svgdraw.Trace(c, svgdraw.RoundRect(0, 0, fw, fh, f.radius, f.radius))
		}
		cr.Clip()
		// A flag's viewBox fills the box (preserveAspectRatio="none").
		vb := f.ic.ViewBox
		if vb[2] > 0 && vb[3] > 0 {
			cr.Scale(fw/vb[2], fh/vb[3])
			f.ic.Draw(c, 0, 0, vb[2], vb[3], svgdraw.Colors{Current: [4]float64{0, 0, 0, 1}, Var: cssVar})
		}
		cr.Restore()
		if !f.ring {
			return
		}
		ring := token("flag_ring")
		c.NewPath()
		svgdraw.Trace(c, svgdraw.RoundRect(0.5, 0.5, fw-1, fh-1, f.radius-0.5, f.radius-0.5))
		c.SetSourceRGBA(ring.R, ring.G, ring.B, ring.A)
		c.SetLineWidth(1)
		c.Stroke()
	})
	return f
}

func (f *flag) set(markup string) {
	if markup == f.markup {
		return
	}
	f.markup = markup
	f.ic = nil
	if markup != "" {
		f.ic, _ = svgdraw.Parse(markup)
	}
	f.QueueDraw()
}

//go:embed assets/logo-mask.png
var logoPNG []byte

var logoSurface *cairo.Surface

// brandLogo is .brand-logo: logo-africa.png as a mask over the brand colour.
func brandLogo(size int) *gtk.DrawingArea { return brandMark(size, "brand") }

// brandMark is logo-africa.png as a mask over the colour token tok.
func brandMark(size int, tok string) *gtk.DrawingArea {
	a := gtk.NewDrawingArea()
	a.SetContentWidth(size)
	a.SetContentHeight(size)
	a.SetVAlign(gtk.AlignCenter)
	a.SetCanTarget(false)
	setDraw(a, func(_ *gtk.DrawingArea, cr *cairo.Context, w, h int) {
		if logoSurface == nil {
			img, err := png.Decode(bytes.NewReader(logoPNG))
			if err != nil {
				return
			}
			logoSurface = cairo.CreateSurfaceFromImage(img)
		}
		c := token(tok)
		cr.SetSourceRGBA(c.R, c.G, c.B, 1)
		// mask: no-repeat center / contain, from a 112px square.
		s := float64(min(w, h)) / 112
		cr.Translate((float64(w)-112*s)/2, (float64(h)-112*s)/2)
		cr.Scale(s, s)
		cr.MaskSurface(logoSurface, 0, 0)
	})
	return a
}

// button is a gtk.Button with a CSS class list and a child.
func button(child gtk.Widgetter, classes ...string) *gtk.Button {
	b := gtk.NewButton()
	if child != nil {
		b.SetChild(child)
	}
	b.SetCursorFromName("pointer")
	b.SetFocusOnClick(false)
	for _, c := range classes {
		b.AddCSSClass(c)
	}
	return b
}

// applyButton mirrors a <button>'s shown, disabled and title state.
func applyButton(b *gtk.Button, v views.Button) {
	if b.Visible() != v.Shown {
		b.SetVisible(v.Shown)
	}
	if b.Sensitive() != v.Enabled {
		b.SetSensitive(v.Enabled)
	}
	if b.TooltipText() != v.Title {
		b.SetTooltipText(v.Title)
	}
}

// ellipsize makes a one-line label end in an ellipsis, as text-overflow does.
func ellipsize(l *gtk.Label) *gtk.Label {
	l.SetEllipsize(pango.EllipsizeEnd)
	l.SetSingleLineMode(true)
	return l
}
