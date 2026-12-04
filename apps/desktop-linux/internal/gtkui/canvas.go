//go:build linux

package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/cairo"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/mapdraw"
)

// canvas is svgdraw's and mapdraw's Canvas over a cairo context.
type canvas struct{ cr *cairo.Context }

var _ mapdraw.Canvas = canvas{}

func (c canvas) Save()                                 { c.cr.Save() }
func (c canvas) Restore()                              { c.cr.Restore() }
func (c canvas) Translate(x, y float64)                { c.cr.Translate(x, y) }
func (c canvas) Scale(x, y float64)                    { c.cr.Scale(x, y) }
func (c canvas) Rotate(rad float64)                    { c.cr.Rotate(rad) }
func (c canvas) NewPath()                              { c.cr.NewPath() }
func (c canvas) NewSubPath()                           { c.cr.NewSubPath() }
func (c canvas) MoveTo(x, y float64)                   { c.cr.MoveTo(x, y) }
func (c canvas) LineTo(x, y float64)                   { c.cr.LineTo(x, y) }
func (c canvas) CurveTo(a, b, cc, d, e, f float64)     { c.cr.CurveTo(a, b, cc, d, e, f) }
func (c canvas) ClosePath()                            { c.cr.ClosePath() }
func (c canvas) SetSourceRGBA(r, g, b, a float64)      { c.cr.SetSourceRGBA(r, g, b, a) }
func (c canvas) SetLineWidth(w float64)                { c.cr.SetLineWidth(w) }
func (c canvas) FillPreserve()                         { c.cr.FillPreserve() }
func (c canvas) Fill()                                 { c.cr.Fill() }
func (c canvas) Stroke()                               { c.cr.Stroke() }
func (c canvas) SetDash(dashes []float64, off float64) { c.cr.SetDash(dashes, off) }
func (c canvas) PushGroup()                            { c.cr.PushGroup() }
func (c canvas) PopGroup(alpha float64)                { c.cr.PopGroupToSource(); c.cr.PaintWithAlpha(alpha) }

func (c canvas) SetEvenOdd(evenOdd bool) {
	if evenOdd {
		c.cr.SetFillRule(cairo.FillRuleEvenOdd)
	} else {
		c.cr.SetFillRule(cairo.FillRuleWinding)
	}
}

func (c canvas) SetLineStyle(lineCap, join string) {
	switch lineCap {
	case "round":
		c.cr.SetLineCap(cairo.LineCapRound)
	case "square":
		c.cr.SetLineCap(cairo.LineCapSquare)
	default:
		c.cr.SetLineCap(cairo.LineCapButt)
	}
	switch join {
	case "round":
		c.cr.SetLineJoin(cairo.LineJoinRound)
	case "bevel":
		c.cr.SetLineJoin(cairo.LineJoinBevel)
	default:
		c.cr.SetLineJoin(cairo.LineJoinMiter)
	}
}
