package ui

import (
	"fmt"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/dom"
)

// Event is one piece of user or window input from a shell ("ui.event").
//
//	click        {nid}                       activate (buttons, checkboxes, labels, links)
//	input        {nid, value, selectionStart?} the field's text changed
//	change       {nid, value}                a select's choice changed
//	keydown      {nid?, key}                 key pressed; no nid = the focused element
//	focus        {nid}                       the shell moved focus here; nid 0 = nothing
//	pointerdown  {nid, clientX?, clientY?}
//	pointerenter {nid}
//	pointermove  {clientX, clientY}          on the document (toast hover)
//	scroll       {nid, geometry}             the node scrolled; geometry is its new layout
//	geometry     {layout: {nid: geometry}}   layout the presenter reads back (see Geometry)
//	visible      {nids}                      observed nodes came into view (IntersectionObserver)
//	visibility   {hidden}                    the window was hidden or shown (document.hidden)
//	windowFocus  {}                          the window gained focus
type Event struct {
	Type           string             `json:"type"`
	NID            int64              `json:"nid,omitempty"`
	Value          *string            `json:"value,omitempty"`
	Key            string             `json:"key,omitempty"`
	SelectionStart *int               `json:"selectionStart,omitempty"`
	ClientX        float64            `json:"clientX,omitempty"`
	ClientY        float64            `json:"clientY,omitempty"`
	Geometry       *Geometry          `json:"geometry,omitempty"`
	Layout         map[int64]Geometry `json:"layout,omitempty"`
	NIDs           []int64            `json:"nids,omitempty"`
	Hidden         bool               `json:"hidden,omitempty"`
}

// HandleEvent applies a shell event. Loop goroutine only (post it).
func (p *Presenter) HandleEvent(ev Event) error {
	node := func() (*dom.Node, error) {
		n := p.doc.ByNID(ev.NID)
		if n == nil || !n.IsConnected() {
			return nil, fmt.Errorf("ui: %s: no node %d", ev.Type, ev.NID)
		}
		return n, nil
	}
	switch ev.Type {
	case "click":
		n, err := node()
		if err != nil {
			return err
		}
		n.Click()
	case "input", "change":
		n, err := node()
		if err != nil {
			return err
		}
		if ev.Value != nil {
			n.SetValue(*ev.Value)
		}
		if ev.Type == "input" {
			e := dom.NewEvent("input", true)
			if ev.SelectionStart != nil {
				e.SelectionStart = *ev.SelectionStart
			}
			n.DispatchEvent(e)
		} else {
			n.DispatchEvent(dom.NewEvent("change", true))
		}
	case "keydown":
		target := p.doc.ActiveElement()
		if ev.NID != 0 {
			n, err := node()
			if err != nil {
				return err
			}
			target = n
		}
		e := dom.NewEvent("keydown", true)
		e.Key = ev.Key
		target.DispatchEvent(e)
	case "focus":
		if ev.NID == 0 {
			p.doc.SetFocus(nil)
			return nil
		}
		n, err := node()
		if err != nil {
			return err
		}
		p.doc.SetFocus(n)
	case "pointerdown", "pointerenter":
		n, err := node()
		if err != nil {
			return err
		}
		e := dom.NewEvent(ev.Type, ev.Type == "pointerdown")
		e.ClientX, e.ClientY = ev.ClientX, ev.ClientY
		n.DispatchEvent(e)
	case "pointermove":
		e := dom.NewEvent("pointermove", true)
		e.ClientX, e.ClientY = ev.ClientX, ev.ClientY
		p.doc.Root.DispatchEvent(e)
	case "scroll":
		n, err := node()
		if err != nil {
			return err
		}
		if ev.Geometry != nil {
			p.SetGeometry(n.NID, *ev.Geometry)
		}
		n.DispatchEvent(dom.NewEvent("scroll", false))
	case "geometry":
		for nid, g := range ev.Layout {
			p.SetGeometry(nid, g)
		}
	case "visible":
		p.ElementsVisible(ev.NIDs)
	case "visibility":
		p.SetHidden(ev.Hidden)
	case "windowFocus":
		p.WindowFocus()
	default:
		return fmt.Errorf("ui: unknown event type %q", ev.Type)
	}
	return nil
}
