//go:build linux

package gtkui

import (
	"math"
	"time"

	"github.com/diamondburned/gotk4/pkg/cairo"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/mapdraw"
)

// mapLayer is the main screen's drift map, under everything else, drawn
// into the window's snapshot. At rest only the orbit turns, so the
// graticule beneath it and the plates above it are kept as textures, made
// once for each look and place, and a frame draws just the orbit, in its
// own box; a transition still draws everything, every frame. A drawing
// area had to paint the whole map again for each of the ten frames a
// second and have GTK redraw the whole window over it: an idle window
// took about 7% of a core.
type mapLayer struct {
	gtk.Widget
	s           *Shell
	under, over mapTexture
}

// mapTexture is one kept layer: its texture, where it lies (in the
// layer's coordinates) and what it was drawn for.
type mapTexture struct {
	tex  *gdk.MemoryTexture
	rect *graphene.Rect
	key  mapKey
}

// mapKey is everything a kept layer's pixels depend on: the map's look at
// rest, where it is drawn, and how the layer's pixels sit on the screen's.
type mapKey struct {
	rest          mapdraw.Rest
	x, y, size    float64
	w, h          float64
	scale, ox, oy float64
}

var mapLayerType = coreglib.RegisterSubclass[*mapLayer](
	coreglib.WithOverrides(func(m *mapLayer) gtk.WidgetOverrides {
		return gtk.WidgetOverrides{Snapshot: m.snapshot}
	}),
)

func newMapLayer(s *Shell) *mapLayer {
	m := mapLayerType.New()
	m.s = s
	m.SetHExpand(true)
	m.SetVExpand(true)
	m.SetCanTarget(false)
	// A hidden window keeps no textures.
	m.ConnectUnmap(func() { m.under, m.over = mapTexture{}, mapTexture{} })
	return m
}

// mapBox is where the map goes in a w x h layer: 336px, at x -44 in the
// window (mirrored in RTL), centred on the stage under the header and
// scrolled with it.
func (s *Shell) mapBox(w, h float64) (x, y, size float64) {
	const headerBottom = shellPadding + headerHeight
	size = 336
	stageH := h - headerBottom - shellPadding
	x = -44
	if s.theme.RTL {
		x = w - size + 44
	}
	scroll := s.main.outer.VAdjustment().Value()
	return x, headerBottom + (stageH-size)/2 - scroll, size
}

func (m *mapLayer) snapshot(snap *gtk.Snapshot) {
	s := m.s
	p := s.painter
	if p == nil || !s.main.root.Visible() {
		return
	}
	w, h := float64(m.Width()), float64(m.Height())
	x, y, size := s.mapBox(w, h)
	now := time.Now()
	rest, resting := p.Resting(now)
	scale, ox, oy, placed := m.placement()
	if !resting || !placed {
		if r := boxIn(p, x, y, size, now, mapdraw.AllLayers, w, h); r != nil {
			drawInto(snap, r, func(c canvas) { p.Draw(c, x, y, size, now) })
		}
		return
	}
	key := mapKey{rest: rest, x: x, y: y, size: size, w: w, h: h, scale: scale, ox: ox, oy: oy}
	m.under.keep(p, mapdraw.Graticule, key, now)
	m.over.keep(p, mapdraw.Plates, key, now)
	// The layers together at the map's opacity, as Draw's group.
	_, opacity := p.Ink(now)
	snap.PushOpacity(opacity)
	m.under.append(snap)
	if r := boxIn(p, x, y, size, now, mapdraw.Orbit, w, h); r != nil {
		drawInto(snap, r, func(c canvas) { p.DrawLayers(c, x, y, size, now, mapdraw.Orbit) })
	}
	m.over.append(snap)
	snap.Pop()
}

// placement is the window's scale and where the layer's origin falls in
// its surface, in device pixels: a texture drawn for that lands on the
// screen's pixels one to one.
func (m *mapLayer) placement() (scale, ox, oy float64, ok bool) {
	native := m.Native()
	if native == nil {
		return 0, 0, 0, false
	}
	surface := native.Surface()
	if surface == nil {
		return 0, 0, 0, false
	}
	scale = gdk.BaseSurface(surface).Scale()
	origin, ok := m.ComputePoint(native, newPoint(0, 0))
	if !ok || scale <= 0 {
		return 0, 0, 0, false
	}
	tx, ty := native.SurfaceTransform()
	return scale, (float64(origin.X()) + tx) * scale, (float64(origin.Y()) + ty) * scale, true
}

// boxIn is the box the layers cover, with a pixel around it for the
// antialiasing, within the w x h layer; nil when it is all outside.
func boxIn(p *mapdraw.Painter, x, y, size float64, now time.Time, l mapdraw.Layers, w, h float64) *graphene.Rect {
	x0, y0, x1, y1 := p.Bounds(x, y, size, now, l)
	x0, y0 = max(math.Floor(x0)-1, 0), max(math.Floor(y0)-1, 0)
	x1, y1 = min(math.Ceil(x1)+1, w), min(math.Ceil(y1)+1, h)
	if x1 <= x0 || y1 <= y0 {
		return nil
	}
	return newRect(float32(x0), float32(y0), float32(x1-x0), float32(y1-y0))
}

// keep draws layer l for key unless it already is: into an image in the
// device pixels the window shows it in, whole pixels around its box.
func (t *mapTexture) keep(p *mapdraw.Painter, l mapdraw.Layers, key mapKey, now time.Time) {
	if t.tex != nil && t.key == key {
		return
	}
	t.tex, t.rect, t.key = nil, nil, key
	r := boxIn(p, key.x, key.y, key.size, now, l, key.w, key.h)
	if r == nil {
		return
	}
	px0 := math.Floor(key.ox + float64(r.X())*key.scale)
	py0 := math.Floor(key.oy + float64(r.Y())*key.scale)
	px1 := math.Ceil(key.ox + float64(r.X()+r.Width())*key.scale)
	py1 := math.Ceil(key.oy + float64(r.Y()+r.Height())*key.scale)
	pw, ph := int(px1-px0), int(py1-py0)
	if pw <= 0 || ph <= 0 {
		return
	}
	img := cairo.CreateImageSurface(cairo.FormatARGB32, pw, ph)
	defer closeSurface(img)
	cr := cairo.Create(img)
	cr.Translate(key.ox-px0, key.oy-py0)
	cr.Scale(key.scale, key.scale)
	p.DrawLayers(canvas{cr}, key.x, key.y, key.size, now, l)
	closeContext(cr)
	img.Flush()
	// cairo's ARGB32 is premultiplied, in native byte order: B, G, R, A
	// in memory on the little-endian machines the app is built for.
	t.tex = gdk.NewMemoryTexture(pw, ph, gdk.MemoryB8G8R8A8Premultiplied, glib.NewBytes(img.Data()), uint(img.Stride()))
	t.rect = newRect(
		float32((px0-key.ox)/key.scale), float32((py0-key.oy)/key.scale),
		float32(float64(pw)/key.scale), float32(float64(ph)/key.scale))
}

// append adds the kept layer to the snapshot, pixel for pixel. A plain
// texture node: GSK draws a scaled one at the window's logical size, then
// stretches that to the screen's, which at a fractional scale blurs it.
func (t *mapTexture) append(snap *gtk.Snapshot) {
	if t.tex != nil {
		snap.AppendTexture(t.tex, t.rect)
	}
}
