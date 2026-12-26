//go:build linux

package gtkui

import (
	"encoding/json"
	"log"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/linuxos"
	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/mapdraw"
	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/stylesheet"
	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uisession"
	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uitree"
	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/views"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/dom"
)

// Width and Height are the layout the renderer was built for.
const (
	Width  = 640
	Height = 440
)

// Shell is the window the presenter draws into. It holds no logic: every
// click, keystroke and text edit goes to the presenter by element id, and
// every patch is drawn from the mirrored tree. UI thread only, except
// where noted.
type Shell struct {
	win  *gtk.ApplicationWindow
	sess *uisession.Session
	logf func(format string, args ...any)

	css   *gtk.CSSProvider
	theme views.Theme
	first bool

	root    *gtk.Overlay
	bg      *mapLayer
	main    *mainView
	menu    *menuView
	login   *loginView
	loading *loadingView
	flow    *flowView
	screens []*screen
	layers  []layer // the overlay's layers in z order
	// scrim dims the window under the sliding server picker, slide moves
	// it (screen_sheet.go).
	scrim *gtk.Box
	slide pickerSlide
	// backdrop is the modals' blurred backdrop (nil with no blurring screen).
	backdrop *backdrop

	mapData   *mapdraw.Map
	painter   *mapdraw.Painter
	lastFrame time.Time

	fields    map[string]*field
	focusedID string

	// acc tells the hand-built views' widgets what their elements say to
	// assistive technology; live follows the document's live regions
	// (a11y.go).
	acc  accBinder
	live liveRegions

	// clipboardGen counts the copies made, so a timed clear knows whether its
	// own is still the latest.
	clipboardGen int

	// onKey is the host's window.key hook (set by the host).
	onKey func(key string, ctrl, shift, alt, meta bool)
}

// clearClipboardLater empties the clipboard two minutes on, if copy gen is
// still what this app last put there and no other app has taken it.
func (s *Shell) clearClipboardLater(gen int) {
	glib.TimeoutAdd(120_000, func() bool {
		if clipboard := s.win.Clipboard(); s.clipboardGen == gen && clipboard.IsLocal() {
			clipboard.SetText("")
		}
		return false
	})
}

// newShell builds the window's content. The session is started by the
// caller once the window exists.
func newShell(win *gtk.ApplicationWindow, sess *uisession.Session, m *mapdraw.Map) *Shell {
	s := &Shell{win: win, sess: sess, mapData: m, fields: map[string]*field{}, first: true, logf: log.Printf}
	win.AddCSSClass("pangea")
	win.SetResizable(false)

	s.root = gtk.NewOverlay()
	s.root.SetSizeRequest(Width, Height)
	s.bg = newMapLayer(s)
	s.root.SetChild(s.bg)

	s.flow = newFlowView(s)
	s.main = newMainView(s)
	s.menu = newMenuView(s)
	s.login = newLoginView(s)
	s.loading = newLoadingView()
	s.scrim = newScrim()
	s.acc.bind(s.loading.title, "loadingScreen h1")
	// styles.css's z-indexes: the shell (1) with its message (5) and menu
	// (100), the sign-in screen (900), loading (1000); the flow screens
	// slot in between by theirs.
	s.addLayers(
		layer{1, s.main.outer},
		layer{5, s.main.message},
		layer{100, s.menu.root},
		layer{900, s.login.root},
		layer{1000, s.loading.root},
		// Under the server picker (1500), over everything else.
		layer{1500, s.scrim},
	)
	// What the page makes inert or hides is out of a screen reader's reach.
	s.acc.layer(s.main.outer, ".shell")
	s.acc.layer(s.main.message, ".shell")
	s.acc.layer(s.menu.root, ".shell")
	s.acc.layer(s.login.root, "loginScreen")
	s.acc.layer(s.loading.root, "loadingScreen")
	for _, sc := range s.screens {
		s.acc.layer(sc.slot, sc.spec.ID)
	}
	win.SetChild(s.root)

	if m != nil {
		now := time.Now()
		s.painter, _ = mapdraw.New(*m, palette(), false, now)
		s.login.painter, _ = mapdraw.New(*m, palette(), true, now)
	}

	// The orbit turns and the plates drift: redraw the map layers on the
	// frame clock, every frame during a transition and ten times a second
	// outside one. Idle motion is under a pixel in a tenth of a second: at
	// 30 a second an idle window took a quarter of a core. The callback
	// goes with the window: GTK goes on calling a hidden window's tick
	// callbacks, from a timer, sixty times a second.
	var tick uint
	s.root.ConnectMap(func() {
		if tick == 0 {
			tick = s.root.AddTickCallback(s.frame)
		}
	})
	s.root.ConnectUnmap(func() {
		if tick != 0 {
			s.root.RemoveTickCallback(tick)
			tick = 0
		}
	})

	keys := gtk.NewEventControllerKey()
	keys.SetPropagationPhase(gtk.PhaseCapture)
	keys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool {
		key := linuxos.DOMKey(gdk.KeyvalName(keyval), rune(gdk.KeyvalToUnicode(keyval)))
		if key == "" {
			return false
		}
		ctrl := state&gdk.ControlMask != 0
		shift := state&gdk.ShiftMask != 0
		alt := state&gdk.AltMask != 0
		meta := state&(gdk.SuperMask|gdk.MetaMask) != 0
		if s.onKey != nil {
			s.onKey(key, ctrl, shift, alt, meta)
		}
		var target *uitree.Node
		if s.focusedID != "" {
			target = s.sess.Document().Get(s.focusedID)
		}
		s.sess.KeyDown(target, key)
		return false
	})
	win.AddController(keys)

	sess.OnChange(s.changed)
	return s
}

func (s *Shell) wireClick(b *gtk.Button, id string) {
	b.ConnectClicked(func() { s.sess.ClickID(id) })
}

// changed draws a snapshot or patch.
func (s *Shell) changed(c uitree.Change) {
	d := s.sess.Document()
	s.applyTheme(views.ThemeOf(d))
	s.loading.update(d)
	s.main.update(d)
	s.menu.update(d)
	s.login.update(d)
	s.updateScreens(d)
	s.acc.apply(d)
	s.announce(s.live.Update(d, c.Replaced))
	if s.painter != nil {
		m := views.MainOf(d)
		now := time.Now()
		if s.first {
			// The first state is drawn where it rests, as the renderer's
			// first paint had no transition to run.
			p, _ := mapdraw.New(*s.mapData, palette(), false, now)
			p.SetState(m.State, m.Offline, now.Add(-time.Hour))
			s.painter = p
		} else {
			s.painter.SetState(m.State, m.Offline, now)
		}
	}
	s.first = false
	for _, r := range c.Requests {
		s.request(r)
	}
	s.bg.QueueDraw()
}

// palette is the map's colours from the current tokens.
func palette() mapdraw.Palette {
	c := func(n string) mapdraw.RGBA { t := token(n); return mapdraw.RGBA{R: t.R, G: t.G, B: t.B, A: t.A} }
	return mapdraw.Palette{Accent: c("accent"), TextMuted: c("text_muted"), Success: c("success"), Danger: c("danger"), Warning: c("warning")}
}

// applyTheme reloads the stylesheet when the theme, accent or direction
// changes.
func (s *Shell) applyTheme(t views.Theme) {
	if t == s.theme && s.css != nil {
		return
	}
	s.theme = t
	tokens = stylesheet.Tokens(t)
	display := gdk.DisplayGetDefault()
	if s.css == nil {
		s.css = gtk.NewCSSProvider()
		// A rule GTK cannot parse is dropped quietly; say which.
		s.css.ConnectParsingError(func(section *gtk.CSSSection, err error) {
			s.logf("stylesheet: %s: %v", section.String(), err)
		})
		gtk.StyleContextAddProviderForDisplay(display, s.css, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
	}
	s.css.LoadFromString(stylesheet.CSS(t))
	scheme := adw.ColorSchemeForceDark
	if t.Light {
		scheme = adw.ColorSchemeForceLight
	}
	adw.StyleManagerGetDefault().SetColorScheme(scheme)
	setClass(s.win, "light", t.Light)
	setClass(s.win, "rtl", t.RTL)
	for _, st := range regionStyles {
		// window.pangea.region-ledger and its kin: GTK CSS has no
		// :root[data-region-style].
		setClass(s.win, "region-"+st, regionStyleOf(t) == st)
	}
	dir := gtk.TextDirLTR
	if t.RTL {
		dir = gtk.TextDirRTL
	}
	if s.root.Direction() != dir {
		gtk.WidgetSetDefaultDirection(dir)
		s.root.SetDirection(dir)
	}
	if s.painter != nil {
		s.painter.SetPalette(palette())
	}
	if s.login.painter != nil {
		s.login.painter.SetPalette(palette())
	}
	s.bg.QueueDraw()
	s.login.aside.QueueDraw()
}

// frame is the root's tick: the map layers' frame pacing.
func (s *Shell) frame(gtk.Widgetter, gdk.FrameClocker) bool {
	now := time.Now()
	busy := s.painter != nil && s.painter.Transitioning(now)
	if busy || now.Sub(s.lastFrame) >= 100*time.Millisecond {
		s.lastFrame = now
		// Not while a modal's opaque backdrop hides it (coverUnder).
		if s.main.root.Visible() && s.bg.Opacity() > 0 {
			s.bg.QueueDraw()
		}
		if s.login.root.Visible() {
			s.login.aside.QueueDraw()
		}
	}
	return true
}

// request carries out a shell request (focus, select, caret, clipboard).
func (s *Shell) request(r dom.Request) {
	var f *field
	if n := s.sess.Document().ByNID(r.NID); n != nil && n.ID != "" {
		f = s.fields[n.ID]
	}
	switch r.Kind {
	case "focus":
		if f != nil {
			f.e.GrabFocus()
		} else if !s.flow.focusNID(r.NID, false) {
			// One of the hand-built views' controls: where the focus
			// returns when an overlay closes.
			s.acc.focus(s.sess.Document(), r.NID)
		}
	case "select":
		if f != nil {
			f.e.GrabFocus()
			f.e.SelectRegion(0, -1)
		} else {
			s.flow.focusNID(r.NID, true)
		}
	case "setSelectionRange":
		if f != nil {
			start, _ := r.Data["start"].(float64)
			end, _ := r.Data["end"].(float64)
			f.e.SelectRegion(int(start), int(end))
		}
	case "clipboard":
		if text, ok := r.Data["text"].(string); ok {
			s.win.Clipboard().SetText(text)
			s.clipboardGen++
			if secret, _ := r.Data["secret"].(bool); secret {
				s.clearClipboardLater(s.clipboardGen)
			}
		}
	case "scrollTop":
		// The main and sign-in screens do not scroll; the flow view's
		// scrollers do.
		top, _ := r.Data["top"].(float64)
		s.flow.scrollTop(r.NID, top)
	case "scrollIntoView":
		block, _ := r.Data["block"].(string)
		s.flow.scrollIntoView(r.NID, block)
	}
}

// field is an <input> drawn as a gtk.Entry. Edits go to the presenter as
// input events with the caret; the presenter's value comes back in
// patches, and is only written when it differs, so typing is not
// interrupted.
type field struct {
	s        *Shell
	id       string
	e        *gtk.Entry
	applying bool
	pending  bool
}

func (s *Shell) newField(id string, classes ...string) *field {
	f := &field{s: s, id: id, e: gtk.NewEntry()}
	for _, c := range classes {
		f.e.AddCSSClass(c)
	}
	f.e.ConnectChanged(func() {
		if f.applying || f.pending {
			return
		}
		// The caret moves after "changed": read both once it has.
		f.pending = true
		glib.IdleAdd(func() {
			f.pending = false
			n := s.sess.Document().Get(id)
			s.sess.Input(n, f.e.Text(), f.e.Position())
		})
	})
	focus := gtk.NewEventControllerFocus()
	focus.ConnectEnter(func() {
		s.focusedID = id
		s.sess.Focus(s.sess.Document().Get(id))
	})
	focus.ConnectLeave(func() {
		if s.focusedID == id {
			s.focusedID = ""
		}
	})
	f.e.AddController(focus)
	s.fields[id] = f
	return f
}

func (f *field) apply(v views.Field) {
	f.applying = true
	defer func() { f.applying = false }()
	if f.e.Visible() != v.Shown {
		f.e.SetVisible(v.Shown)
	}
	if f.e.Sensitive() != v.Enabled {
		f.e.SetSensitive(v.Enabled)
	}
	if f.e.PlaceholderText() != v.Placeholder {
		f.e.SetPlaceholderText(v.Placeholder)
	}
	if f.e.MaxLength() != v.MaxLength {
		f.e.SetMaxLength(v.MaxLength)
	}
	if !f.pending && f.e.Text() != v.Value {
		pos := f.e.Position()
		f.e.SetText(v.Value)
		f.e.SetPosition(min(pos, len([]rune(v.Value))))
	}
}

// loadingView is #loadingScreen: a title and a message on the base colour.
type loadingView struct {
	root           *gtk.Box
	title, message *gtk.Label
}

func newLoadingView() *loadingView {
	v := &loadingView{root: box(true, 8, "loading-screen")}
	v.root.SetVisible(false)
	inner := box(true, 8)
	inner.SetVExpand(true)
	inner.SetVAlign(gtk.AlignCenter)
	inner.SetHAlign(gtk.AlignCenter)
	v.title = label("", "loading-title")
	v.title.SetXAlign(0.5)
	v.message = label("", "loading-message")
	v.message.SetXAlign(0.5)
	inner.Append(v.title)
	inner.Append(v.message)
	v.root.Append(inner)
	return v
}

func (v *loadingView) update(d *uitree.Document) {
	l := views.LoadingOf(d)
	v.root.SetVisible(l.Shown)
	setText(v.title, l.Title)
	setText(v.message, l.Message)
}

// loadMap asks the core for the drift map's geometry.
func loadMap(c uisession.Core) *mapdraw.Map {
	var raw json.RawMessage
	if err := uisession.Call(c, "view.driftMap", nil, &raw); err != nil {
		log.Printf("view.driftMap: %v", err)
		return nil
	}
	var m mapdraw.Map
	if err := json.Unmarshal(raw, &m); err != nil {
		log.Printf("view.driftMap: %v", err)
		return nil
	}
	return &m
}
