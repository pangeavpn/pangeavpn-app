// Package uisession is the shell's end of the presenter
// (daemon/desktopcore/ui): it starts it, keeps a uitree.Document in step
// with its patches on the UI thread, and sends input back as ui.event. It
// also drains the core's event queue for the host protocol: "host.call"
// events go to the host dispatcher, and replies and OS events go back.
//
// It has no GTK dependency: the UI thread is reached through a post
// function (glib.IdleAdd in the GTK shell), so it builds and tests anywhere.
package uisession

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uitree"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/host"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/dom"
)

// Core is the part of desktopcore.Core the session uses.
type Core interface {
	Call(method string, args []byte) []byte
	NextEvent(timeout time.Duration) []byte
}

// CallError is a core method's error envelope.
type CallError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *CallError) Error() string { return e.Code + ": " + e.Message }

// Call runs a core method with args marshalled to JSON and decodes its
// result into out (nil to discard it).
func Call(c Core, method string, args any, out any) error {
	var raw []byte
	if args != nil {
		var err error
		if raw, err = json.Marshal(args); err != nil {
			return err
		}
	}
	var env struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
		Error  *CallError      `json:"error"`
	}
	if err := json.Unmarshal(c.Call(method, raw), &env); err != nil {
		return fmt.Errorf("%s: malformed reply: %w", method, err)
	}
	if !env.OK {
		if env.Error == nil {
			return fmt.Errorf("%s: failed without an error", method)
		}
		return env.Error
	}
	if out != nil && len(env.Result) > 0 && string(env.Result) != "null" {
		return json.Unmarshal(env.Result, out)
	}
	return nil
}

// StartOptions are ui.start's arguments.
type StartOptions struct {
	// Preview is a preview-server query ("state=CONNECTED"): the presenter
	// then runs on the Go mock bridge instead of the daemon.
	Preview *string `json:"preview,omitempty"`
	// OSLocale is the OS's BCP 47 locale ("en-US").
	OSLocale string `json:"osLocale,omitempty"`
	// UserAgent is navigator.userAgent, which index.ts reads for the OS.
	UserAgent string `json:"userAgent,omitempty"`
	// Storage seeds localStorage (a preview's accent=, as choosing an
	// accent in Settings would have stored it).
	Storage map[string]string `json:"storage,omitempty"`
}

// PreviewArgs splits a --ui-preview query into the preview server's query
// and the localStorage it implies: accent=<name> is not a preview-server
// option, so it becomes pangea-vpn-accent.
func PreviewArgs(query string) (string, map[string]string) {
	var keep []string
	var storage map[string]string
	for _, part := range strings.Split(query, "&") {
		if v, ok := strings.CutPrefix(part, "accent="); ok {
			storage = map[string]string{"pangea-vpn-accent": v}
			continue
		}
		if part != "" {
			keep = append(keep, part)
		}
	}
	return strings.Join(keep, "&"), storage
}

// PreviewClicks splits click=<id>,<id>… off a --ui-preview query: the
// parity oracle's --eval clicks those elements in the renderer, and the
// shell clicks them in turn after load (it is not a preview-server option).
func PreviewClicks(query string) (string, []string) {
	var keep, clicks []string
	for _, part := range strings.Split(query, "&") {
		if v, ok := strings.CutPrefix(part, "click="); ok {
			if u, err := url.QueryUnescape(v); err == nil {
				v = u
			}
			for _, id := range strings.Split(v, ",") {
				if id != "" {
					clicks = append(clicks, id)
				}
			}
			continue
		}
		if part != "" {
			keep = append(keep, part)
		}
	}
	return strings.Join(keep, "&"), clicks
}

// Session runs one presenter. Its Document belongs to the UI thread: read
// it only there, from OnChange callbacks or posted functions.
type Session struct {
	core Core
	post func(func())
	doc  *uitree.Document

	mu        sync.Mutex
	onChange  []func(uitree.Change)
	onHost    func(raw json.RawMessage)
	onEvent   []func(kind string, data json.RawMessage)
	closed    bool
	inputQ    *serial
	hostQ     *serial
	resyncing bool        // UI thread only
	held      []dom.Patch // UI thread only: patches that came during a resync
	logf      func(format string, args ...any)
}

// New returns a session over core. post runs a function on the UI thread.
func New(core Core, post func(func())) *Session {
	s := &Session{core: core, post: post, doc: uitree.New(), logf: func(string, ...any) {}}
	s.inputQ = newSerial()
	s.hostQ = newSerial()
	return s
}

// SetLogger sets where the session reports failures (default: nowhere).
func (s *Session) SetLogger(logf func(format string, args ...any)) { s.logf = logf }

// Document is the mirrored tree (UI thread only).
func (s *Session) Document() *uitree.Document { return s.doc }

// OnChange registers fn to run on the UI thread after each snapshot or
// patch is applied, in registration order.
func (s *Session) OnChange(fn func(uitree.Change)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onChange = append(s.onChange, fn)
}

// OnHostCall sets the handler of "host.call" events. It runs on the pump
// goroutine, one call at a time, in the order the core sent them.
func (s *Session) OnHostCall(fn func(raw json.RawMessage)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onHost = fn
}

// OnEvent registers fn for every other core event (status, IPC pushes…).
// It runs on the pump goroutine.
func (s *Session) OnEvent(fn func(kind string, data json.RawMessage)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onEvent = append(s.onEvent, fn)
}

// Start runs ui.start on the "linux" platform and applies the snapshot it
// returns. Call it on the UI thread.
func (s *Session) Start(opts StartOptions) error {
	args := struct {
		Platform string `json:"platform"`
		StartOptions
	}{"linux", opts}
	var snap dom.Patch
	if err := Call(s.core, "ui.start", args, &snap); err != nil {
		return err
	}
	s.apply(snap, true)
	return nil
}

// Run drains the core's event queue until stop is closed.
func (s *Session) Run(stop <-chan struct{}) {
	for {
		select {
		case <-stop:
			return
		default:
		}
		raw := s.core.NextEvent(250 * time.Millisecond)
		if raw != nil {
			s.route(raw)
		}
	}
}

func (s *Session) route(raw []byte) {
	var ev struct {
		Type string          `json:"type"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &ev); err != nil {
		s.logf("uisession: malformed event: %v", err)
		return
	}
	switch ev.Type {
	case "ui.patch":
		var p dom.Patch
		if err := json.Unmarshal(ev.Data, &p); err != nil {
			s.logf("uisession: malformed patch: %v", err)
			return
		}
		s.post(func() { s.patch(p) })
	case "host.call":
		s.mu.Lock()
		h := s.onHost
		s.mu.Unlock()
		if h != nil {
			h(ev.Data)
		}
	case "ui.storage":
		// The core keeps localStorage itself (webstorage); nothing to do.
	default:
		s.mu.Lock()
		ls := slices.Clone(s.onEvent)
		s.mu.Unlock()
		for _, l := range ls {
			l(ev.Type, ev.Data)
		}
	}
}

// patch applies one ui.patch on the UI thread. Patches queued before the
// last snapshot are dropped; a skipped revision (the core's queue dropped
// one) fetches a fresh snapshot, holding later patches until it lands.
func (s *Session) patch(p dom.Patch) {
	if s.resyncing {
		s.held = append(s.held, p)
		return
	}
	if s.doc.Stale(p) {
		return
	}
	if s.doc.Gap(p) {
		s.resync()
		s.held = append(s.held, p)
		return
	}
	s.apply(p, false)
}

func (s *Session) resync() {
	s.resyncing = true
	go func() {
		var snap dom.Patch
		err := Call(s.core, "ui.snapshot", nil, &snap)
		s.post(func() {
			s.resyncing = false
			held := s.held
			s.held = nil
			if err != nil {
				s.logf("uisession: ui.snapshot: %v", err)
			} else {
				s.apply(snap, true)
			}
			for _, p := range held {
				s.patch(p)
			}
		})
	}()
}

func (s *Session) apply(p dom.Patch, replace bool) {
	ch := s.doc.Apply(p, replace)
	s.mu.Lock()
	ls := slices.Clone(s.onChange)
	s.mu.Unlock()
	for _, l := range ls {
		l(ch)
	}
}

// ── Input ─────────────────────────────────────────────────────

// send queues a ui.event. Input is applied on the presenter's loop and
// answered by a patch, so nothing waits for it; the queue keeps the order
// (an input must land before the Enter that submits it).
func (s *Session) send(ev ui.Event) {
	raw, err := json.Marshal(ev)
	if err != nil {
		return
	}
	s.inputQ.do(func() {
		if err := Call(s.core, "ui.event", json.RawMessage(raw), nil); err != nil {
			s.logf("uisession: ui.event %s: %v", ev.Type, err)
		}
	})
}

func nid(n *uitree.Node) int64 {
	if n == nil {
		return 0
	}
	return n.NID
}

// Click is element.click().
func (s *Session) Click(n *uitree.Node) {
	if n != nil {
		s.send(ui.Event{Type: "click", NID: n.NID})
	}
}

// ClickID clicks the element with that id, if the document holds it. An id
// starting with "." is the first element with that class, in document
// order (preview clicks on elements with no id).
func (s *Session) ClickID(id string) {
	if cls, ok := strings.CutPrefix(id, "."); ok {
		if r := s.doc.Root(); r != nil {
			s.Click(r.FindClass(cls))
		}
		return
	}
	s.Click(s.doc.Get(id))
}

// PreviewStep runs one click= entry, as the WinUI shell reads them
// (scripts/parity/README.md): "id" clicks the element, ".class" the first
// element with the class, "id .class" the first such element under the id,
// "id=text" types text into the field, "_" waits. "scroll:<name>" is the
// shell's to do: it comes back as scroll, with nothing sent.
func (s *Session) PreviewStep(entry string) (scroll string) {
	switch {
	case entry == "_" || entry == "":
		return ""
	case strings.HasPrefix(entry, "scroll:"):
		return strings.TrimPrefix(entry, "scroll:")
	}
	if field, value, ok := strings.Cut(entry, "="); ok && !strings.ContainsAny(field, " .") {
		s.Input(s.doc.Get(field), value, len(utf16.Encode([]rune(value))))
		return ""
	}
	if id, cls, ok := strings.Cut(entry, " "); ok {
		if n := s.doc.Get(id); n != nil {
			s.Click(n.FindClass(strings.TrimPrefix(cls, ".")))
		}
		return ""
	}
	s.ClickID(entry)
	return ""
}

// Input sets a field's value and fires "input". selectionStart < 0 leaves
// the caret unreported.
func (s *Session) Input(n *uitree.Node, value string, selectionStart int) {
	if n == nil {
		return
	}
	ev := ui.Event{Type: "input", NID: n.NID, Value: &value}
	if selectionStart >= 0 {
		ev.SelectionStart = &selectionStart
	}
	s.send(ev)
}

// Change sets a control's value (a <select>, a checkbox's "on") and fires "change".
func (s *Session) Change(n *uitree.Node, value string) {
	if n != nil {
		s.send(ui.Event{Type: "change", NID: n.NID, Value: &value})
	}
}

// KeyDown is a keydown with KeyboardEvent.key on n, or on the focused
// element when n is nil.
func (s *Session) KeyDown(n *uitree.Node, key string) {
	s.send(ui.Event{Type: "keydown", NID: nid(n), Key: key})
}

// Focus moves the document's focus to n (nil blurs).
func (s *Session) Focus(n *uitree.Node) { s.send(ui.Event{Type: "focus", NID: nid(n)}) }

// PointerDown is a pointerdown at client coordinates.
func (s *Session) PointerDown(n *uitree.Node, x, y float64) {
	if n != nil {
		s.send(ui.Event{Type: "pointerdown", NID: n.NID, ClientX: x, ClientY: y})
	}
}

// PointerEnter is a pointerenter on n.
func (s *Session) PointerEnter(n *uitree.Node) {
	if n != nil {
		s.send(ui.Event{Type: "pointerenter", NID: n.NID})
	}
}

// PointerMove is a pointermove on the document.
func (s *Session) PointerMove(x, y float64) {
	s.send(ui.Event{Type: "pointermove", ClientX: x, ClientY: y})
}

// Scroll reports a scroller's new geometry and fires "scroll" on it.
func (s *Session) Scroll(n *uitree.Node, g ui.Geometry) {
	if n != nil {
		s.send(ui.Event{Type: "scroll", NID: n.NID, Geometry: &g})
	}
}

// Geometry reports layout index.ts reads back (getBoundingClientRect…).
func (s *Session) Geometry(layout map[int64]ui.Geometry) {
	if len(layout) > 0 {
		s.send(ui.Event{Type: "geometry", Layout: layout})
	}
}

// Visible reports the elements an IntersectionObserver would see.
func (s *Session) Visible(nids []int64) { s.send(ui.Event{Type: "visible", NIDs: nids}) }

// Visibility is document.hidden changing (the window hidden or shown).
func (s *Session) Visibility(hidden bool) { s.send(ui.Event{Type: "visibility", Hidden: hidden}) }

// WindowFocus is the window gaining focus.
func (s *Session) WindowFocus() { s.send(ui.Event{Type: "windowFocus"}) }

// ── Host protocol ─────────────────────────────────────────────

// Reply answers a host call with an id: its result, or err.
func (s *Session) Reply(id uint64, result any, err error) {
	rep := host.Reply{ID: id}
	if err != nil {
		rep.Error = err.Error()
		if rep.Error == "" {
			rep.Error = "failed"
		}
	} else if raw, merr := json.Marshal(result); merr != nil {
		rep.Error = merr.Error()
	} else {
		rep.Result = raw
	}
	s.hostQ.do(func() {
		if err := Call(s.core, "host.reply", rep, nil); err != nil {
			s.logf("uisession: host.reply: %v", err)
		}
	})
}

// HostEvent reports something the OS did (host.Event* kinds), in order.
func (s *Session) HostEvent(kind string, data map[string]any) {
	ev := host.Event{Kind: kind, Data: data}
	s.hostQ.do(func() {
		if err := Call(s.core, "host.event", ev, nil); err != nil {
			s.logf("uisession: host.event %s: %v", kind, err)
		}
	})
}

// Flush waits until every queued ui.event, host.reply and host.event has
// been delivered to the core.
func (s *Session) Flush() {
	s.inputQ.wait()
	s.hostQ.wait()
}

// Close stops the presenter (ui.stop) once queued input is delivered.
func (s *Session) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("uisession: already closed")
	}
	s.closed = true
	s.mu.Unlock()
	s.Flush()
	s.inputQ.close()
	s.hostQ.close()
	return Call(s.core, "ui.stop", nil, nil)
}

// serial runs functions one at a time, in the order queued.
type serial struct {
	ch   chan func()
	wg   sync.WaitGroup
	once sync.Once
}

func newSerial() *serial {
	q := &serial{ch: make(chan func(), 256)}
	go func() {
		for fn := range q.ch {
			fn()
			q.wg.Done()
		}
	}()
	return q
}

func (q *serial) do(fn func()) {
	q.wg.Add(1)
	defer func() {
		// Queued after close: drop it.
		if recover() != nil {
			q.wg.Done()
		}
	}()
	q.ch <- fn
}

func (q *serial) wait()  { q.wg.Wait() }
func (q *serial) close() { q.once.Do(func() { close(q.ch) }) }
