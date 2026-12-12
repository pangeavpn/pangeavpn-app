package ui

import (
	"math"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/dom"
)

// Programmatic scrolling that glides. Every scroll the presenter performs on
// its own (the rail following the pane, a jump to a section, the log tail)
// treats the scroll offset as an end effector reaching for a target: a
// critically damped spring solves the motion each frame, so it eases in,
// never overshoots, and a new target mid-flight keeps its velocity instead of
// restarting. The shells just apply each offset; they need no animation.

const (
	glideOmega   = 14.0 // rad/s: settles in about a third of a second
	glideFrameMs = 16
	glideRest    = 0.5 // px
)

type glider struct {
	pos, vel, target, last float64
	timer                  int // 0 when at rest
}

// glideStep advances a critically damped spring by dt seconds (the exact
// solution, so it is stable at any frame time).
func glideStep(pos, vel, target, dt float64) (float64, float64) {
	d := pos - target
	e := math.Exp(-glideOmega * dt)
	j := vel + glideOmega*d
	return target + (d+j*dt)*e, (vel - glideOmega*j*dt) * e
}

// glideTo scrolls n to top. With no layout reported there is nothing to
// animate over, so it is a plain scrollTop, as before.
func (p *Presenter) glideTo(n *dom.Node, top float64) {
	g, ok := p.geom(n)
	if !ok {
		p.setScrollTop(n, top, "")
		return
	}
	if g.ClientHeight > 0 && g.ScrollHeight > 0 {
		top = math.Min(top, math.Max(g.ScrollHeight-g.ClientHeight, 0))
	}
	top = math.Max(top, 0)
	gl := p.gliders[n.NID]
	if gl == nil {
		if p.gliders == nil {
			p.gliders = map[int64]*glider{}
		}
		gl = &glider{}
		p.gliders[n.NID] = gl
	}
	if gl.timer == 0 {
		// At rest: start from where it really is (it may have been
		// scrolled by hand).
		gl.pos, gl.vel = g.ScrollTop, 0
		if math.Abs(top-gl.pos) < glideRest {
			if top != g.ScrollTop {
				p.setScrollTop(n, math.Round(top), "auto")
			}
			return
		}
		gl.last = p.nowMs()
		gl.timer = p.setTimeout(func() { p.glideTick(n, gl) }, glideFrameMs)
	}
	gl.target = top
}

func (p *Presenter) glideTick(n *dom.Node, gl *glider) {
	gl.timer = 0
	g, ok := p.geom(n)
	if !ok {
		gl.vel = 0
		return
	}
	now := p.nowMs()
	dt := math.Min(math.Max((now-gl.last)/1000, 0), 0.05)
	gl.last = now
	gl.pos, gl.vel = glideStep(gl.pos, gl.vel, gl.target, dt)
	if math.Abs(gl.target-gl.pos) < glideRest && math.Abs(gl.vel) < glideRest*8 {
		gl.pos, gl.vel = gl.target, 0
	} else {
		gl.timer = p.setTimeout(func() { p.glideTick(n, gl) }, glideFrameMs)
	}
	// Whole pixels, as the shells scroll: a fraction would only shimmer.
	if y := math.Round(gl.pos); y != g.ScrollTop {
		p.setScrollTop(n, y, "auto")
	}
}

// stopGlides parks every spring (an overlay closed).
func (p *Presenter) stopGlides() {
	for _, gl := range p.gliders {
		if gl.timer != 0 {
			p.clearTimeout(gl.timer)
			gl.timer = 0
		}
		gl.vel = 0
	}
}
