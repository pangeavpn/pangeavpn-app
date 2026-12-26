package desktopcore

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge/mock"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/platform"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/dom"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/webstorage"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// The presenter host: a shell that draws the renderer's element tree.
//
// Methods
//
//	ui.start    {platform, preview?, storage?, osLocale?, userAgent?}
//	            Builds the presenter and runs the renderer's startup. preview
//	            is a preview-server query ("state=CONNECTED&servers=many"):
//	            the presenter then talks to the Go mock bridge instead of the
//	            main-process port, exactly as `--preview=<query>` would.
//	            storage seeds localStorage; without it (and outside preview)
//	            the core keeps localStorage itself in userData, carrying over
//	            what the Electron app stored (see webstorage). Returns the full tree
//	            (a dom.Patch whose nodes replace anything held).
//	ui.snapshot {}  the full tree again (e.g. after the shell lost state)
//	ui.event    ui.Event — input from the shell (see ui.Event for the types)
//	ui.stop     {}  tear the presenter down
//
// Outside preview the presenter talks to the main-process port, which the
// shell starts with app.ready once its HostService answers host calls (see
// mainprocess.go); a preview never starts it.
//
// Events
//
//	ui.patch    dom.Patch — changed/new nodes in full, removed nids, and the
//	            shell requests queued in that turn (ui.Req*: focus, select,
//	            setSelectionRange, scrollTop, scrollIntoView, clipboard)
//	ui.storage  {key, value|null} — localStorage changed; persist it
//
// Node identity: nid is unique for a node's lifetime; key is stable across
// re-renders (the id, or parent key + data-key/-value/…, or parent key +
// tag:index) for shells that diff by key.
type uiHost struct {
	p      *ui.Presenter
	cancel context.CancelFunc
}

type emitStorage struct {
	*ui.MapStorage
	emit func(kind string, data any)
	// disk, when set, persists every change (the core keeps localStorage).
	disk *webstorage.Store
}

func (s emitStorage) SetItem(key, value string) {
	s.MapStorage.SetItem(key, value)
	if s.disk != nil {
		// localStorage.setItem only throws when storage is full; a failed
		// write costs the preference, as it did then.
		_ = s.disk.Set(key, &value)
	}
	s.emit("ui.storage", map[string]any{"key": key, "value": value})
}

func (s emitStorage) RemoveItem(key string) {
	s.MapStorage.RemoveItem(key)
	if s.disk != nil {
		_ = s.disk.Set(key, nil)
	}
	s.emit("ui.storage", map[string]any{"key": key, "value": nil})
}

// webStorage opens the localStorage file under userData.
func (c *Core) webStorage() (*webstorage.Store, error) {
	dir := c.userData
	if dir == "" {
		dir = platform.DetectHost().UserData()
	}
	return webstorage.Open(dir)
}

func (c *Core) uiMethods() map[string]method {
	return map[string]method{
		"ui.start": func(_ context.Context, args json.RawMessage) (any, error) {
			var a struct {
				Platform  string            `json:"platform"`
				Preview   *string           `json:"preview"`
				Storage   map[string]string `json:"storage"`
				OSLocale  string            `json:"osLocale"`
				UserAgent string            `json:"userAgent"`
			}
			if err := decodeArgs(args, &a); err != nil {
				return nil, err
			}
			c.stopUI()
			bus, platform, seed := c.bus, a.Platform, a.Storage
			var disk *webstorage.Store
			var clicks []mock.LoadClick
			var pushes []mock.LoadPush
			if a.Preview != nil {
				pv, err := mock.Parse(*a.Preview)
				if err != nil {
					return nil, err
				}
				c.mu.Lock()
				c.preview = true
				c.mu.Unlock()
				clientkit.LightestFirst()
				bus = bridge.NewBus()
				if err := pv.Register(bus); err != nil {
					return nil, err
				}
				platform = pv.Platform
				seed = map[string]string{}
				for k, v := range a.Storage {
					seed[k] = v
				}
				for k, v := range pv.Storage {
					seed[k] = v
				}
				clicks, pushes = pv.LoadClicks, pv.Pushes
			} else if seed == nil {
				store, err := c.webStorage()
				if store == nil {
					return nil, err
				}
				// An unreadable file still yields an empty store that saves.
				disk, seed = store, store.Snapshot()
			}
			p, err := ui.New(ui.Options{
				Platform:  platform,
				Bus:       bus,
				Storage:   emitStorage{ui.NewMapStorage(seed), c.emit, disk},
				OSLocale:  a.OSLocale,
				UserAgent: a.UserAgent,
				OnFlush:   func(patch dom.Patch) { c.emit("ui.patch", patch) },
			})
			if err != nil {
				return nil, err
			}
			// Set before the loop runs: a panic in one of the page's tasks is
			// logged with the app's own lines, and the page carries on.
			p.Loop().OnPanic = c.pagePanicked
			ctx, cancel := context.WithCancel(context.Background())
			go p.Loop().Run(ctx)
			p.Start()
			var snap dom.Patch
			p.Loop().Call(func() {
				for _, lc := range clicks {
					id := lc.ID
					p.Loop().SetTimeout(func() {
						if n := p.Doc().GetElementByID(id); n != nil {
							n.Click()
						}
					}, float64(lc.DelayMs))
				}
				for _, lp := range pushes {
					lp := lp
					p.Loop().SetTimeout(func() { _ = bus.Send(lp.Channel, lp.Payload) }, float64(lp.DelayMs))
				}
				snap = p.Doc().Snapshot()
			})
			c.mu.Lock()
			c.ui = &uiHost{p: p, cancel: cancel}
			c.mu.Unlock()
			return snap, nil
		},
		"ui.snapshot": func(context.Context, json.RawMessage) (any, error) {
			p, err := c.presenter()
			if err != nil {
				return nil, err
			}
			var snap dom.Patch
			p.Loop().Call(func() { snap = p.Doc().Snapshot() })
			return snap, nil
		},
		"ui.event": func(_ context.Context, args json.RawMessage) (any, error) {
			p, err := c.presenter()
			if err != nil {
				return nil, err
			}
			var ev ui.Event
			if err := decodeArgs(args, &ev); err != nil {
				return nil, err
			}
			p.Loop().Call(func() { err = p.HandleEvent(ev) })
			if err != nil {
				return nil, &callError{Code: CodeBadArguments, Message: err.Error()}
			}
			return nil, nil
		},
		"ui.stop": func(context.Context, json.RawMessage) (any, error) {
			c.stopUI()
			return nil, nil
		},
	}
}

// pagePanicked records a panic the presenter's loop recovered from: in the
// app's log once the main process runs, on stderr before that (a preview).
func (c *Core) pagePanicked(v any, stack []byte) {
	c.mu.Lock()
	sink := c.sink
	c.mu.Unlock()
	if sink == nil {
		fmt.Fprintf(os.Stderr, "[renderer] uncaught panic: %v\n%s\n", v, stack)
		return
	}
	sink.panicked("renderer", v, stack)
}

func (c *Core) presenter() (*ui.Presenter, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ui == nil {
		return nil, &callError{Code: CodeBadArguments, Message: "ui.start has not been called"}
	}
	return c.ui.p, nil
}

func (c *Core) stopUI() {
	c.mu.Lock()
	h := c.ui
	c.ui = nil
	c.mu.Unlock()
	if h != nil {
		h.cancel()
	}
}
