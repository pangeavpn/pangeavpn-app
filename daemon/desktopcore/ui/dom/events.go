package dom

import "slices"

// Event is a dispatched DOM event.
type Event struct {
	Type          string
	Target        *Node
	CurrentTarget *Node
	Bubbles       bool
	Cancelable    bool
	// Key is KeyboardEvent.key.
	Key string
	// SelectionStart is the caret the shell reported with an input event, -1 if unknown.
	SelectionStart int
	// ClientX and ClientY are a pointer event's viewport position.
	ClientX, ClientY float64

	defaultPrevented bool
	stopped          bool
	stoppedNow       bool
}

// PreventDefault is preventDefault.
func (e *Event) PreventDefault() {
	if e.Cancelable {
		e.defaultPrevented = true
	}
}

// DefaultPrevented is defaultPrevented.
func (e *Event) DefaultPrevented() bool { return e.defaultPrevented }

// StopPropagation is stopPropagation: listeners on the current node still run.
func (e *Event) StopPropagation() { e.stopped = true }

// StopImmediatePropagation is stopImmediatePropagation.
func (e *Event) StopImmediatePropagation() { e.stopped, e.stoppedNow = true, true }

// AddEventListener registers fn for type on n, in registration order.
func (n *Node) AddEventListener(typ string, fn func(*Event)) {
	if n.listeners == nil {
		n.listeners = map[string][]*listener{}
	}
	n.listeners[typ] = append(n.listeners[typ], &listener{fn: fn})
}

// AddEventListenerOnce is addEventListener with {once: true}.
func (n *Node) AddEventListenerOnce(typ string, fn func(*Event)) {
	if n.listeners == nil {
		n.listeners = map[string][]*listener{}
	}
	n.listeners[typ] = append(n.listeners[typ], &listener{fn: fn, once: true})
}

// Listen is addEventListener returning its removeEventListener.
func (n *Node) Listen(typ string, fn func(*Event)) (remove func()) {
	if n.listeners == nil {
		n.listeners = map[string][]*listener{}
	}
	l := &listener{fn: fn}
	n.listeners[typ] = append(n.listeners[typ], l)
	return func() {
		l.gone = true
		n.listeners[typ] = slices.DeleteFunc(n.listeners[typ], func(x *listener) bool { return x == l })
	}
}

// HasListeners reports whether anything listens for typ on n.
func (n *Node) HasListeners(typ string) bool { return len(n.listeners[typ]) > 0 }

// NewEvent returns an event of typ; bubbles as `new Event(typ, {bubbles})`.
func NewEvent(typ string, bubbles bool) *Event {
	return &Event{Type: typ, Bubbles: bubbles, Cancelable: true, SelectionStart: -1}
}

// DispatchEvent is dispatchEvent: target phase, then bubbling up to the
// document node. It returns false when a listener cancelled the event.
func (n *Node) DispatchEvent(e *Event) bool {
	e.Target = n
	path := []*Node{n}
	if e.Bubbles {
		for p := n.parent; p != nil; p = p.parent {
			path = append(path, p)
		}
	}
	for _, cur := range path {
		e.CurrentTarget = cur
		for _, l := range slices.Clone(cur.listeners[e.Type]) {
			if l.gone {
				continue
			}
			if l.once {
				l.gone = true
				cur.listeners[e.Type] = slices.DeleteFunc(cur.listeners[e.Type], func(x *listener) bool { return x == l })
			}
			l.fn(e)
			if e.stoppedNow {
				break
			}
		}
		if e.stopped {
			break
		}
	}
	e.CurrentTarget = nil
	return !e.defaultPrevented
}

func isFormControl(n *Node) bool {
	switch n.Tag {
	case "button", "input", "select", "textarea":
		return n.NS == ""
	}
	return false
}

// clickBlocked: a click on a disabled form control, or on anything inside
// a disabled button, is never dispatched.
func clickBlocked(n *Node) bool {
	for x := n; x != nil && x.Kind == ElementNode; x = x.parent {
		if isFormControl(x) && x.Disabled() {
			return true
		}
	}
	return false
}

// Click is HTMLElement.click(), with the activation behaviour of the
// elements index.html has: checkboxes toggle (then input and change fire),
// labels forward the click to their control.
func (n *Node) Click() {
	if n.Kind != ElementNode || clickBlocked(n) {
		return
	}
	isCheck := n.Tag == "input" && (n.Type() == "checkbox" || n.Type() == "radio")
	was := n.checked
	if isCheck {
		n.SetChecked(!was)
	}
	e := NewEvent("click", true)
	ok := n.DispatchEvent(e)
	if isCheck {
		if !ok {
			n.SetChecked(was)
			return
		}
		n.DispatchEvent(NewEvent("input", true))
		n.DispatchEvent(&Event{Type: "change", Bubbles: true, SelectionStart: -1})
		return
	}
	if !ok {
		return
	}
	if label := n.Closest("label"); label != nil {
		if control := label.labelControl(); control != nil && !control.Contains(n) {
			control.Click()
		}
	}
}

// labelControl is HTMLLabelElement.control.
func (n *Node) labelControl() *Node {
	if id, ok := n.GetAttribute("for"); ok {
		c := n.doc.GetElementByID(id)
		if c != nil && isFormControl(c) {
			return c
		}
		return nil
	}
	for _, c := range n.QuerySelectorAll("button, input, select, textarea") {
		return c
	}
	return nil
}

// ── Focus ──────────────────────────────────────────────────────

// ActiveElement is document.activeElement (the body when nothing has focus).
func (d *Document) ActiveElement() *Node {
	if d.active != nil && d.active.IsConnected() {
		return d.active
	}
	return d.Body()
}

func focusable(n *Node) bool {
	if n.Kind != ElementNode {
		return false
	}
	if _, ok := n.GetAttribute("tabindex"); ok {
		return true
	}
	switch n.Tag {
	case "button", "input", "select", "textarea":
		return !n.Disabled()
	case "a":
		return n.HasAttribute("href")
	}
	return false
}

// Rendered approximates "being rendered" for focus: not under [hidden],
// display:none, inert, or one of the stylesheet's closed overlays.
func Rendered(n *Node) bool {
	for x := n; x != nil && x.Kind == ElementNode; x = x.parent {
		if x.Hidden() || x.HasAttribute("inert") || x.StyleGet("display") == "none" {
			return false
		}
		switch {
		case x.HasClass("update-overlay") && !x.HasClass("visible"),
			x.HasClass("settings-overlay") && !x.HasClass("visible"),
			x.HasClass("server-picker-overlay") && !x.HasClass("visible"),
			x.HasClass("menu-dropdown") && !x.HasClass("open"):
			return false
		}
	}
	return n.IsConnected()
}

// Focus is el.focus(): it moves focus when the element can take it, fires
// blur and focus, and queues a focus request for the shell.
func (n *Node) Focus() {
	if n == nil || !focusable(n) || !Rendered(n) {
		return
	}
	d := n.doc
	prev := d.ActiveElement()
	if prev == n {
		return
	}
	d.active = n
	if prev != nil && prev != d.Body() {
		prev.DispatchEvent(&Event{Type: "blur", SelectionStart: -1})
	}
	d.Request(Request{Kind: "focus", NID: n.NID})
	n.DispatchEvent(&Event{Type: "focus", SelectionStart: -1})
}

// SetFocus records focus the shell moved by itself (a click or Tab), with
// the same blur and focus events, and no request back.
func (d *Document) SetFocus(n *Node) {
	prev := d.ActiveElement()
	if n == prev {
		return
	}
	if n == nil || !focusable(n) {
		d.active = nil
	} else {
		d.active = n
	}
	if prev != nil && prev != d.Body() {
		prev.DispatchEvent(&Event{Type: "blur", SelectionStart: -1})
	}
	if d.active != nil {
		d.active.DispatchEvent(&Event{Type: "focus", SelectionStart: -1})
	}
}

// Blur is el.blur().
func (n *Node) Blur() {
	if n.doc.active == n {
		n.doc.SetFocus(nil)
	}
}

// FixupFocus is the browser's focus fixup: a focused element that stopped
// being rendered loses focus to the body.
func (d *Document) FixupFocus() {
	if d.active != nil && (!d.active.IsConnected() || !Rendered(d.active)) {
		d.SetFocus(nil)
	}
}

// Select is input.select(): a request for the shell.
func (n *Node) Select() {
	n.doc.Request(Request{Kind: "select", NID: n.NID})
}

// SetSelectionRange is input.setSelectionRange(start, end): a request for the shell.
func (n *Node) SetSelectionRange(start, end int) {
	n.doc.Request(Request{Kind: "setSelectionRange", NID: n.NID, Data: map[string]any{"start": start, "end": end}})
}
