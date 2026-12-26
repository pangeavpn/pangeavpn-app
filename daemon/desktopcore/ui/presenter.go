// Package ui is the desktop app's presenter: a port of the Electron
// renderer (apps/desktop/src/renderer/index.ts) that drives a mini-DOM
// built from the renderer's own index.html. The native shells (WinUI 3,
// SwiftUI, GTK4) draw that tree and send input back; they hold no logic.
//
// The port keeps index.ts's function names and order so the two can be
// read side by side. TypeScript's module state is the Presenter's fields;
// async functions run as loop tasks (see package loop); window.daemonApi,
// pangeaApi and friends are bridge.Bus channels; localStorage is Storage.
//
// What index.ts did through browser APIs the DOM cannot express becomes a
// shell request in the patch stream (see requests.go for the list).
package ui

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/dom"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/loop"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/i18n"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/view"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/geo"
)

// IndexHTML is a copy of apps/desktop/src/renderer/index.html, kept in
// step by scripts/export-ui-html.mjs (--check fails when it drifts).
//
//go:embed index.html
var IndexHTML string

// Storage is localStorage: string keys and values.
type Storage interface {
	GetItem(key string) (string, bool)
	SetItem(key, value string)
	RemoveItem(key string)
}

// MapStorage is an in-memory Storage, safe for concurrent use.
type MapStorage struct {
	mu sync.Mutex
	m  map[string]string
}

// NewMapStorage returns a Storage seeded with a copy of seed.
func NewMapStorage(seed map[string]string) *MapStorage {
	s := &MapStorage{m: map[string]string{}}
	for k, v := range seed {
		s.m[k] = v
	}
	return s
}

func (s *MapStorage) GetItem(key string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[key]
	return v, ok
}

func (s *MapStorage) SetItem(key, value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[key] = value
}

func (s *MapStorage) RemoveItem(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, key)
}

// Snapshot copies the contents.
func (s *MapStorage) Snapshot() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]string, len(s.m))
	for k, v := range s.m {
		out[k] = v
	}
	return out
}

// Options configure a Presenter.
type Options struct {
	// Platform is window.appPlatform: "win32", "darwin" or "linux".
	Platform string
	// Bus carries the IPC channels; the main-process port or the mock answers them.
	Bus *bridge.Bus
	// Storage is localStorage; nil starts empty.
	Storage Storage
	// Loop is the UI thread; nil makes a real-clock loop (the caller runs it).
	Loop *loop.Loop
	// SyncBridge answers invokes inline instead of on a goroutine: for the
	// mock bridge, whose handlers never block, so a virtual-clock run is
	// deterministic.
	SyncBridge bool
	// OSLocale is navigator.language, used when no language is pinned.
	OSLocale string
	// UserAgentMac is /Mac/.test(navigator.userAgent) (the panic-wipe chord's
	// labels). Nil means Platform == "darwin".
	UserAgentMac *bool
	// NavigatorPlatform and UserAgent go into the copied diagnostics report.
	NavigatorPlatform string
	UserAgent         string
	// Random is Math.random; nil uses math/rand.
	Random func() float64
	// TimeZone is the device's, which says what servers are near; nil is time.Local.
	TimeZone *time.Location
	// HTML overrides IndexHTML (tests).
	HTML string
	// OnFlush receives every non-empty patch, on the loop goroutine.
	OnFlush func(dom.Patch)
}

// Presenter is index.ts's module, as a value.
type Presenter struct {
	opts Options
	l    *loop.Loop
	doc  *dom.Document
	bus  *bridge.Bus
	ls   Storage
	ac   *view.AutoConnect

	locale   i18n.Locale
	platform string
	hidden   bool // document.hidden

	layout      map[int64]Geometry // shell-reported layout, by nid
	windowFocus []func()           // window "focus" listeners

	// index.ts's module-level state, split by the file that ports it.
	state0     // module0.go      lines 84–328
	stateA     // settings.go     lines 329–1198
	stateB     // account.go      lines 1199–2146
	stateC     // connect.go      lines 2147–2727
	stateSplit // split.go        lines 258–296, 2728–3404
	stateE     // lifecycle.go    lines 3405–4242
	stateF     // render.go       lines 4243–5462
}

// moduleBody is index.ts's top level, in source order: every statement
// that is not a declaration (element lookups, listeners, the few calls the
// module makes before init()).
func (p *Presenter) moduleBody() {
	p.module0()
	p.moduleA()
	p.moduleB()
	p.moduleC()
	p.moduleSplit()
	p.moduleE()
	p.moduleF()
}

// New parses index.html and wires every listener index.ts's module body
// wired, but runs nothing yet: Start does that, on the loop.
func New(opts Options) (*Presenter, error) {
	if opts.Bus == nil {
		return nil, errors.New("ui: Options.Bus is required")
	}
	src := opts.HTML
	if src == "" {
		src = IndexHTML
	}
	doc, err := dom.Parse(src)
	if err != nil {
		return nil, fmt.Errorf("ui: parse index.html: %w", err)
	}
	if opts.Storage == nil {
		opts.Storage = NewMapStorage(nil)
	}
	if opts.Loop == nil {
		opts.Loop = loop.New()
	}
	if opts.Random == nil {
		opts.Random = rand.Float64
	}
	if opts.TimeZone == nil {
		opts.TimeZone = time.Local
	}
	p := &Presenter{
		opts:     opts,
		l:        opts.Loop,
		doc:      doc,
		bus:      opts.Bus,
		ls:       opts.Storage,
		ac:       view.NewAutoConnect(),
		locale:   i18n.DefaultLocale,
		platform: opts.Platform,
	}
	p.l.AfterTurn = p.afterTurn
	return p, nil
}

// Doc is the presenter's document. Loop goroutine only.
func (p *Presenter) Doc() *dom.Document { return p.doc }

// Loop is the presenter's UI thread.
func (p *Presenter) Loop() *loop.Loop { return p.l }

// Start runs index.ts's module body (which ends in `void init()`) as a
// macrotask.
func (p *Presenter) Start() {
	p.l.Post(p.moduleBody)
}

func (p *Presenter) afterTurn() {
	p.doc.FixupFocus()
	patch := p.doc.Flush()
	if !patch.Empty() && p.opts.OnFlush != nil {
		p.opts.OnFlush(patch)
	}
}

// ── i18n ───────────────────────────────────────────────────────

// t is the renderer's t(key, params): params are name/value pairs.
func (p *Presenter) t(key string, kv ...any) string {
	var params map[string]any
	if len(kv) > 0 {
		params = make(map[string]any, len(kv)/2)
		for i := 0; i+1 < len(kv); i += 2 {
			params[kv[i].(string)] = kv[i+1]
		}
	}
	return i18n.T(p.locale, key, params)
}

// vt is t as the clientkit/view helpers take it.
func (p *Presenter) vt(key string, params []view.Param) string {
	if params == nil {
		return i18n.T(p.locale, key, nil)
	}
	m := make(map[string]any, len(params))
	for _, prm := range params {
		m[prm.Name] = prm.Value
	}
	return i18n.T(p.locale, key, m)
}

// localeTag is the BCP-47 tag for Intl formatting.
func (p *Presenter) localeTag() string { return string(p.locale) }

// ── Errors ─────────────────────────────────────────────────────

// errMessage is error.message; errString is String(error).
func errMessage(err error) string { return err.Error() }
func errString(err error) string  { return "Error: " + err.Error() }

func (p *Presenter) reportError(context string, err error, friendly ...string) string {
	if p.verboseErrors {
		return "[" + context + "] " + errMessage(err)
	}
	if len(friendly) > 0 && friendly[0] != "" {
		return friendly[0]
	}
	msg := strings.ToLower(errString(err))
	for _, w := range []string{"timeout", "etimedout", "network", "fetch", "econn"} {
		if strings.Contains(msg, w) {
			return p.t("error.network")
		}
	}
	return p.t("error.generic")
}

// ── Bridge ─────────────────────────────────────────────────────

// invoke is ipcRenderer.invoke(channel, ...args): a promise of the raw JSON
// reply. Off the loop unless SyncBridge.
func (p *Presenter) invoke(channel string, args ...any) *loop.Promise {
	pr := p.l.NewPromise()
	if p.opts.SyncBridge {
		raw, err := p.bus.Invoke(contextBG(), channel, args...)
		if err != nil {
			pr.Reject(err)
		} else {
			pr.Resolve(json.RawMessage(raw))
		}
		return pr
	}
	go func() {
		raw, err := p.bus.Invoke(contextBG(), channel, args...)
		p.l.Post(func() {
			if err != nil {
				pr.Reject(err)
			} else {
				pr.Resolve(json.RawMessage(raw))
			}
		})
	}()
	return pr
}

// call is `await api.method(...args)` decoded into T. Task only.
func call[T any](p *Presenter, channel string, args ...any) (T, error) {
	var out T
	v, err := p.l.Await(p.invoke(channel, args...))
	if err != nil {
		return out, err
	}
	raw, _ := v.(json.RawMessage)
	if len(raw) == 0 || string(raw) == "null" {
		return out, nil
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		// A shape index.ts would have read loosely; keep the zero value.
		return out, nil
	}
	return out, nil
}

// fire is `void api.method(...).catch(() => {})`.
func (p *Presenter) fire(channel string, args ...any) { p.invoke(channel, args...) }

// await is `await promise` for a promise of nothing. Task only.
func (p *Presenter) await(pr *loop.Promise) error {
	_, err := p.l.Await(pr)
	return err
}

// sleep is `await new Promise((r) => setTimeout(r, ms))`. Task only.
func (p *Presenter) sleep(ms float64) { p.l.Await(p.l.Sleep(ms)) }

// async is `void (async () => { ... })()`.
func (p *Presenter) async(fn func()) { p.l.Go(fn) }

// deviceZone is where the device's clock says it is. It stays on the device.
func (p *Presenter) deviceZone() geo.Zone { return geo.ZoneOf(p.opts.TimeZone, p.l.Now()) }

// nowMs is Date.now().
func (p *Presenter) nowMs() float64 { return p.l.NowMs() }

func (p *Presenter) setTimeout(fn func(), ms float64) int { return p.l.SetTimeout(fn, ms) }
func (p *Presenter) clearTimeout(id int)                  { p.l.ClearTimeout(id) }

// ── localStorage ───────────────────────────────────────────────

func (p *Presenter) getItem(key string) (string, bool) { return p.ls.GetItem(key) }
func (p *Presenter) setItem(key, value string)         { p.ls.SetItem(key, value) }
func (p *Presenter) removeItem(key string)             { p.ls.RemoveItem(key) }

// ── DOM helpers ────────────────────────────────────────────────

func (p *Presenter) byID(id string) *dom.Node { return p.doc.GetElementByID(id) }

func (p *Presenter) create(tag string) *dom.Node { return p.doc.CreateElement(tag) }

func (p *Presenter) createSVG(tag string) *dom.Node { return p.doc.CreateElementNS(dom.SVG, tag) }

func (p *Presenter) activeElement() *dom.Node { return p.doc.ActiveElement() }

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func (p *Presenter) request(kind string, n *dom.Node, data map[string]any) {
	r := dom.Request{Kind: kind, Data: data}
	if n != nil {
		r.NID = n.NID
		r.Key = n.Key()
	}
	p.doc.Request(r)
}

// on is addEventListener.
func on(n *dom.Node, typ string, fn func(e *dom.Event)) { n.AddEventListener(typ, fn) }

// onClick is addEventListener("click", fn) for a handler that ignores the event.
func onClick(n *dom.Node, fn func()) { n.AddEventListener("click", func(*dom.Event) { fn() }) }

// jsNum is String(n) for the numbers index.ts prints (integers and short
// decimals; no exponent forms in practice).
func jsNum(n float64) string {
	if n == math.Trunc(n) && math.Abs(n) < 1e21 {
		return strconv.FormatFloat(n, 'f', 0, 64)
	}
	return strconv.FormatFloat(n, 'f', -1, 64)
}

// toFixed is Number.prototype.toFixed.
func toFixed(n float64, digits int) string { return strconv.FormatFloat(n, 'f', digits, 64) }

// onAsync is addEventListener(type, async () => ...).
func (p *Presenter) onAsync(n *dom.Node, typ string, fn func()) {
	n.AddEventListener(typ, func(*dom.Event) { p.async(fn) })
}
