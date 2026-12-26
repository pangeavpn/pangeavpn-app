package ui

import (
	"context"
	"encoding/json"
	"math"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/dom"
)

// Shell requests: browser work index.ts did that the element tree cannot
// carry. Each rides in Patch.Requests with the target node's nid and key.
//
//	focus            move keyboard focus to the node (dom.Focus)
//	select           select the text of an input (dom.Select)
//	setSelectionRange {start, end} caret/selection in an input
//	scrollTop        {top, behavior?} set the node's scroll offset
//	scrollIntoView   {block?} bring the node into view inside its scroller
//	clipboard        {text} write text to the clipboard
//
// Everything else index.ts did to the document (theme and accent
// attributes, lang/dir, CSS custom properties) is ordinary attribute and
// style state on <html>/<body> in the tree.
const (
	ReqFocus             = "focus"
	ReqSelect            = "select"
	ReqSetSelectionRange = "setSelectionRange"
	ReqScrollTop         = "scrollTop"
	ReqScrollIntoView    = "scrollIntoView"
	ReqClipboard         = "clipboard"
)

func contextBG() context.Context { return context.Background() }

// ── Layout the shell reports ───────────────────────────────────

// Geometry is what index.ts read back from layout for one element, in CSS
// pixels, as the shell last reported it. Rect is getBoundingClientRect().
type Geometry struct {
	Top          float64 `json:"top"`
	Bottom       float64 `json:"bottom"`
	Left         float64 `json:"left"`
	Right        float64 `json:"right"`
	ScrollTop    float64 `json:"scrollTop"`
	ScrollHeight float64 `json:"scrollHeight"`
	ClientHeight float64 `json:"clientHeight"`
	ClientWidth  float64 `json:"clientWidth"`
	ScrollWidth  float64 `json:"scrollWidth"`
	OffsetTop    float64 `json:"offsetTop"`
	OffsetHeight float64 `json:"offsetHeight"`
}

// geom is the element's last reported layout; ok is false when the shell
// never reported it (no layout yet, or a headless run). Callers keep
// index.ts's arithmetic and pick, for the unknown case, the reading that
// leaves state as it was before any scrolling.
func (p *Presenter) geom(n *dom.Node) (Geometry, bool) {
	if p.layout == nil || n == nil {
		return Geometry{}, false
	}
	g, ok := p.layout[n.NID]
	return g, ok
}

// SetGeometry records layout for a node (shell → presenter).
func (p *Presenter) SetGeometry(nid int64, g Geometry) {
	if p.layout == nil {
		p.layout = map[int64]Geometry{}
	}
	p.layout[nid] = g
}

// setScrollTop is `el.scrollTop = top` (clamped at 0 like the browser).
func (p *Presenter) setScrollTop(n *dom.Node, top float64, behavior string) {
	top = math.Max(0, top)
	if g, ok := p.geom(n); ok {
		g.ScrollTop = top
		p.layout[n.NID] = g
	}
	data := map[string]any{"top": top}
	if behavior != "" {
		data["behavior"] = behavior
	}
	p.request(ReqScrollTop, n, data)
}

// scrollTopOf is el.scrollTop (0 when unknown).
func (p *Presenter) scrollTopOf(n *dom.Node) float64 {
	g, _ := p.geom(n)
	return g.ScrollTop
}

// writeClipboard is navigator.clipboard.writeText: the shell writes it.
func (p *Presenter) writeClipboard(text string) {
	p.request(ReqClipboard, nil, map[string]any{"text": text})
}

// writeSecretClipboard is writeClipboard for a credential: the shell keeps it
// out of clipboard history and cross-device sync, and clears it after a while.
func (p *Presenter) writeSecretClipboard(text string) {
	p.request(ReqClipboard, nil, map[string]any{"text": text, "secret": true})
}

// cssEnd is when a CSS transition or animation of ms started now ends, as
// its transitionend/animationend reaches script: Chrome starts it on the
// next frame and dispatches the end event on a frame, about two 60 Hz
// frames after the nominal duration. There is no CSS engine here, so the
// presenter fires those events itself at this delay.
func cssEnd(ms float64) float64 { return ms + 2*1000.0/60 }

// ── Pushes ─────────────────────────────────────────────────────

// onPush is a preload onX(callback): the bus delivers on any goroutine, the
// callback runs on the loop.
func (p *Presenter) onPush(channel string, fn func(raw json.RawMessage)) func() {
	return p.bus.On(channel, func(raw json.RawMessage) {
		cp := append(json.RawMessage(nil), raw...)
		p.l.Post(func() { fn(cp) })
	})
}

// ── Document state the shell reports ───────────────────────────

// SetHidden is document.hidden changing; it fires visibilitychange.
func (p *Presenter) SetHidden(hidden bool) {
	if p.hidden == hidden {
		return
	}
	p.hidden = hidden
	p.doc.Root.DispatchEvent(dom.NewEvent("visibilitychange", false))
}

// WindowFocus is window's focus event.
func (p *Presenter) WindowFocus() {
	for _, fn := range p.windowFocus {
		fn()
	}
}

// onWindowFocus is window.addEventListener("focus", fn).
func (p *Presenter) onWindowFocus(fn func()) { p.windowFocus = append(p.windowFocus, fn) }

// ── Servers ────────────────────────────────────────────────────

// serverByID is the ServerInfo object a region node stands for.
func (p *Presenter) serverByID(id string) *Server {
	for _, s := range p.servers {
		if s.ID == id {
			return s
		}
	}
	return nil
}
