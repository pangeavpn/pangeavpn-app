package mainproc

// The differential replay: a recorder ran the Electron app's real main.ts
// under Node against recording fakes of Electron and of every module that
// reaches outside the process, and wrote what it did in each scenario to
// fixtures.json. This test plays the same scenarios against the Go port,
// with fakes that answer exactly as the recorder's stubs did, and requires
// the same record: every host call, every dependency call with its
// arguments, every push to the renderer, every IPC reply, every console
// line, in the same order, and the same files left behind.
//
// Normalisations, all made on both sides by the fakes themselves:
//   - paths use forward slashes (path.join on win32 gave backslashes);
//   - window opacity is rounded to 1e-9;
//   - an Error printed to the console is "Name: message" (Node printed the
//     stack);
//   - options objects drop false, "", null and undefined fields, as the Go
//     structs' omitempty does;
//   - byte buffers are base64;
//   - queries to Electron (isVisible, getBounds, ...) are not recorded: the Go
//     port asks the shell differently (one windowState call);
//   - tray menu items carry the Go port's ids, by position; the application
//     menu's clickable items are hideWindow and quit; notification ids count
//     from 1;
//   - JSON objects in events compare by value, not key order; files left
//     behind compare as written, key order included, except that the
//     scenarios give a subscription's fields in alphabetical order: the Go
//     port holds SubscriptionInfo as a map (hub.CachedSubscription), so it
//     writes them sorted where main.ts kept the hub's order;
//   - a daemon status always carries killSwitchActive (internal/state
//     sends it), except where a scenario leaves it out on purpose.
//
// main.ts and its recorder left the repository with the Electron app, so
// fixtures.json is what main.ts did, for good: a scenario is added here by
// hand now, with what the Go port should do.

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/api"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/app"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/appcatalog"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/auth"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/daemonclient"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/daemonproc"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/diag"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/host"
	dhub "github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/hub"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/store"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/loop"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/hub"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/profile"
)

const diffEpochMs = 1_700_000_000_000

// ── fixtures ───────────────────────────────────────────────────

type diffErrSpec struct {
	Name    string `json:"name"`
	Message string `json:"message"`
	Status  int    `json:"status"`
	Body    string `json:"body"`
	Code    string `json:"code"`
	Unsent  bool   `json:"unsent"`
}

type diffReply struct {
	Value json.RawMessage `json:"value"`
	Error *diffErrSpec    `json:"error"`
}

type diffScenario struct {
	Name       string            `json:"name"`
	Platform   string            `json:"platform"`
	Argv       []string          `json:"argv"`
	Env        map[string]string `json:"env"`
	IsPackaged bool              `json:"isPackaged"`
	OSLocale   string            `json:"osLocale"`
	Random     []float64         `json:"random"`
	Paths      map[string]string `json:"paths"`
	Resources  map[string]string `json:"resources"`
	Auth       struct {
		Authenticated bool            `json:"authenticated"`
		User          json.RawMessage `json:"user"`
		LicenseKey    *string         `json:"licenseKey"`
		Identity      *struct {
			PrivateKey string `json:"privateKey"`
			PublicKey  string `json:"publicKey"`
		} `json:"identity"`
		NamesWrapKey *string `json:"namesWrapKey"`
	} `json:"auth"`
	Rules                 map[string][]diffReply     `json:"rules"`
	Files                 map[string]string          `json:"files"`
	LoginItem             bool                       `json:"loginItem"`
	CachedServers         json.RawMessage            `json:"cachedServers"`
	HubIP                 *string                    `json:"hubIp"`
	ShortcutTaken         bool                       `json:"shortcutTaken"`
	DaemonTokenUnreadable bool                       `json:"daemonTokenUnreadable"`
	Steps                 []json.RawMessage          `json:"steps"`
	Events                []json.RawMessage          `json:"events"`
	FinalFiles            map[string]json.RawMessage `json:"finalFiles"`
}

type diffStep struct {
	Invoke      string            `json:"invoke"`
	Args        []json.RawMessage `json:"args"`
	Parallel    []diffStep        `json:"parallel"`
	Advance     *float64          `json:"advance"`
	Network     bool              `json:"network"`
	Loopback    *string           `json:"loopback"`
	Hook        string            `json:"hook"`
	Value       json.RawMessage   `json:"value"`
	Event       string            `json:"event"`
	ID          string            `json:"id"`
	Accelerator string            `json:"accelerator"`
}

func TestDifferentialAgainstMainTs(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "differential", "fixtures.json"))
	if err != nil {
		t.Fatal(err)
	}
	var scenarios []diffScenario
	if err := json.Unmarshal(raw, &scenarios); err != nil {
		t.Fatal(err)
	}
	if len(scenarios) == 0 {
		t.Fatal("no scenarios recorded")
	}
	for i := range scenarios {
		sc := &scenarios[i]
		t.Run(sc.Name, func(t *testing.T) { replayScenario(t, sc) })
	}
}

func replayScenario(t *testing.T, sc *diffScenario) {
	w := newDiffWorld(sc)
	m := New(w.deps())
	m.Start()
	w.loop.RunPending()
	for _, rawStep := range sc.Steps {
		w.record(map[string]any{"e": "step", "step": json.RawMessage(rawStep)})
		var st diffStep
		if err := json.Unmarshal(rawStep, &st); err != nil {
			t.Fatal(err)
		}
		w.runStep(m, st)
	}

	got := w.events
	want := make([]any, len(sc.Events))
	for i, e := range sc.Events {
		want[i] = canon(e)
	}
	compareEvents(t, want, got)

	wantFiles := map[string]string{}
	for p, v := range sc.FinalFiles {
		wantFiles[p] = orderedText(v)
	}
	gotFiles := map[string]string{}
	for p, v := range w.vfs {
		if json.Valid([]byte(v)) {
			gotFiles[p] = orderedText(json.RawMessage(v))
		} else {
			s, _ := json.Marshal(v)
			gotFiles[p] = string(s)
		}
	}
	for p, v := range wantFiles {
		if gotFiles[p] != v {
			t.Errorf("file %s:\n got %s\nwant %s", p, gotFiles[p], v)
		}
	}
	for p := range gotFiles {
		if _, ok := wantFiles[p]; !ok {
			t.Errorf("file %s written, main.ts left none: %s", p, gotFiles[p])
		}
	}
}

func compareEvents(t *testing.T, want, got []any) {
	t.Helper()
	n := min(len(want), len(got))
	for i := 0; i < n; i++ {
		a, _ := json.Marshal(want[i])
		b, _ := json.Marshal(got[i])
		if !bytes.Equal(a, b) {
			var ctx strings.Builder
			for j := max(0, i-4); j < i; j++ {
				c, _ := json.Marshal(want[j])
				fmt.Fprintf(&ctx, "  %d  %s\n", j, trimTo(string(c), 300))
			}
			for j := i; j < min(len(want), i+4); j++ {
				c, _ := json.Marshal(want[j])
				fmt.Fprintf(&ctx, "  want %d  %s\n", j, trimTo(string(c), 300))
			}
			for j := i; j < min(len(got), i+4); j++ {
				c, _ := json.Marshal(got[j])
				fmt.Fprintf(&ctx, "  got  %d  %s\n", j, trimTo(string(c), 300))
			}
			t.Fatalf("event %d differs:\n got %s\nwant %s\n%s", i, b, a, ctx.String())
		}
	}
	if len(want) != len(got) {
		var rest strings.Builder
		extra := got
		label := "extra"
		if len(want) > len(got) {
			extra, label = want, "missing"
		}
		for j := n; j < min(len(extra), n+6); j++ {
			c, _ := json.Marshal(extra[j])
			fmt.Fprintf(&rest, "  %s %d  %s\n", label, j, trimTo(string(c), 300))
		}
		t.Fatalf("%d events, main.ts made %d:\n%s", len(got), len(want), rest.String())
	}
}

func trimTo(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}

// canon is a value as JSON carries it, for comparison by value.
func canon(v any) any {
	var raw []byte
	switch t := v.(type) {
	case json.RawMessage:
		raw = t
	default:
		s, ok := clientkit.StringifyJSON(v)
		if !ok {
			return nil
		}
		raw = []byte(s)
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		panic(err)
	}
	return out
}

// orderedText is JSON re-serialised compactly with its key order kept.
func orderedText(raw json.RawMessage) string {
	v, err := clientkit.DecodeOrderedJSON(raw)
	if err != nil {
		return string(raw)
	}
	s, _ := clientkit.StringifyJSON(v)
	return s
}

// decodeOrdered is JSON.parse of a rule's value; absent is undefined.
func decodeOrdered(raw json.RawMessage) any {
	if len(raw) == 0 {
		return clientkit.Undefined
	}
	v, err := clientkit.DecodeOrderedJSON(raw)
	if err != nil {
		panic(err)
	}
	return v
}

// into converts a JS-shaped value to T through JSON.
func into[T any](v any) T {
	var out T
	if v == nil || v == clientkit.Undefined {
		return out
	}
	s, ok := clientkit.StringifyJSON(v)
	if !ok {
		return out
	}
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		panic(fmt.Sprintf("into %T: %v (%s)", out, err, s))
	}
	return out
}

func normPath(p string) string { return strings.ReplaceAll(p, "\\", "/") }

// compact drops an options object's false, "", null and undefined fields.
func compact(v any) any {
	m, ok := canon(v).(map[string]any)
	if !ok {
		return map[string]any{}
	}
	for k, x := range m {
		if x == nil || x == false || x == "" {
			delete(m, k)
		}
	}
	return m
}

func b64OrNull(b []byte) any {
	if b == nil {
		return nil
	}
	return base64.StdEncoding.EncodeToString(b)
}

// ── the world ──────────────────────────────────────────────────

type diffAuth struct {
	authenticated bool
	user          any
	licenseKey    *string
	identity      *auth.IdentityKeyPair
	namesWrapKey  *string
}

type diffWindow struct {
	visible, focused, minimized, destroyed bool
	position                               host.Point
}

type diffWorld struct {
	sc       *diffScenario
	loop     *loop.Loop
	events   []any
	counters map[string]int
	vfs      map[string]string
	auth     diffAuth
	random   int

	loginItem        bool
	networkListeners []func()
	apiHooks         map[string]func(json.RawMessage)
	loopback         *diffLoopback

	// Electron's state, as the stub kept it.
	win           *diffWindow
	tray          bool
	notifications map[string]bool
	shortcuts     map[string]bool
	dockVisible   bool
	appMenu       bool
	listeners     []func(host.Event)

	apiState struct {
		licenseKey     *string
		identityPubkey *string
		doh, deadDrop  bool
		pq             bool
		mtu            int
		customDns      []string
		hubInTunnel    bool
		hubMethods     hub.HubMethods
	}
}

func newDiffWorld(sc *diffScenario) *diffWorld {
	w := &diffWorld{
		sc:            sc,
		loop:          loop.NewVirtual(time.UnixMilli(diffEpochMs)),
		counters:      map[string]int{},
		vfs:           map[string]string{},
		apiHooks:      map[string]func(json.RawMessage){},
		notifications: map[string]bool{},
		shortcuts:     map[string]bool{},
		dockVisible:   true,
		loginItem:     sc.LoginItem,
	}
	for p, v := range sc.Files {
		w.vfs[p] = v
	}
	w.auth.authenticated = sc.Auth.Authenticated
	w.auth.user = decodeOrdered(sc.Auth.User)
	if w.auth.user == clientkit.Undefined {
		w.auth.user = nil
	}
	w.auth.licenseKey = sc.Auth.LicenseKey
	if id := sc.Auth.Identity; id != nil {
		w.auth.identity = &auth.IdentityKeyPair{PrivateKey: id.PrivateKey, PublicKey: id.PublicKey}
	}
	w.auth.namesWrapKey = sc.Auth.NamesWrapKey
	w.apiState.doh = true
	w.apiState.deadDrop = true
	w.apiState.mtu = 1280
	w.apiState.customDns = []string{}
	w.apiState.hubMethods = hub.HubMethods{DirectIP: true, Reality: true, Shadowsocks: true, Fronted: true, Normal: true}
	return w
}

func (w *diffWorld) record(ev map[string]any) { w.events = append(w.events, canon(ev)) }

func (w *diffWorld) call(fn string, args ...any) {
	if args == nil {
		args = []any{}
	}
	w.record(map[string]any{"e": "call", "fn": fn, "args": args})
}

func (w *diffWorld) hostCall(call string, args ...any) {
	if args == nil {
		args = []any{}
	}
	w.record(map[string]any{"e": "host", "call": call, "args": args})
}

func (w *diffWorld) nextReply(fn string) (diffReply, bool) {
	replies := w.sc.Rules[fn]
	if len(replies) == 0 {
		return diffReply{}, false
	}
	used := w.counters[fn]
	w.counters[fn] = used + 1
	return replies[min(used, len(replies)-1)], true
}

// op is the stubs' op(): recorded now, decided now (a scenario rule wins
// over the fake's state), settled a macrotask later by Main.await.
func (w *diffWorld) op(fn string, args []any, compute func() (any, error)) (any, error) {
	w.call(fn, args...)
	if r, ok := w.nextReply(fn); ok {
		if r.Error != nil {
			return nil, makeDiffError(r.Error)
		}
		return decodeOrdered(r.Value), nil
	}
	if compute == nil {
		return clientkit.Undefined, nil
	}
	return compute()
}

// missingFileError is Node's ENOENT, worded as Node words it.
type missingFileError struct{ path string }

func (e *missingFileError) Error() string {
	return fmt.Sprintf("ENOENT: no such file or directory, open '%s'", e.path)
}
func (e *missingFileError) Is(target error) bool { return target == fs.ErrNotExist }

func makeDiffError(s *diffErrSpec) error {
	if s.Unsent {
		left := *s
		left.Unsent = false
		return &api.UnsentError{Err: makeDiffError(&left)}
	}
	switch s.Name {
	case "DaemonHttpError":
		return &daemonclient.DaemonHTTPError{Status: s.Status, Body: s.Body}
	case "AuthError":
		return &api.AuthError{Message: s.Message, Status: s.Status}
	case "LoginRejectedError":
		return &api.LoginRejectedError{Message: s.Message, Status: s.Status}
	case "SubscriptionExpiredError":
		return &api.SubscriptionExpiredError{Message: s.Message}
	case "ConnectCancelledError":
		return &api.ConnectCancelledError{}
	case "HubUnreachableError":
		return &api.HubUnreachableError{Message: s.Message}
	case "HubRequestUnansweredError":
		return &api.HubRequestUnansweredError{Message: s.Message}
	case "ErrPathTimeout":
		return api.ErrPathTimeout
	case "TransportExhaustedError":
		return daemonclient.ErrTransportExhausted
	case "HostOfflineError":
		return daemonclient.ErrHostOffline
	case "TypeError":
		return &api.TypeError{Message: s.Message}
	case "DesktopLinkSealError":
		return &app.DesktopLinkSealError{Message: s.Message}
	case "DesktopLinkCodeError":
		msg := s.Message
		if msg == "" {
			msg = "browser sign-in code was not accepted"
		}
		return &app.DesktopLinkCodeError{Message: msg}
	}
	if s.Code == "ENOENT" {
		return &missingFileError{}
	}
	return errors.New(s.Message)
}

func (w *diffWorld) deps() Deps {
	bus := bridge.NewBus()
	bus.Tap(func(channel string, payload json.RawMessage) {
		w.record(map[string]any{"e": "push", "channel": channel, "payload": payload})
	})
	p := w.sc.Paths
	return Deps{
		Bus:  bus,
		Host: (*diffHost)(w),
		OnHostEvent: func(fn func(host.Event)) {
			w.listeners = append(w.listeners, fn)
		},
		Loop:          w.loop,
		Inline:        true,
		Daemon:        (*diffDaemon)(w),
		DaemonProcess: (*diffDaemonProcess)(w),
		API:           (*diffAPI)(w),
		Auth:          (*diffAuthStore)(w),
		Files:         (*diffFiles)(w),
		Paths: Paths{
			UserStateDir:    p["userState"],
			LegacyStateFile: func(string) (string, bool) { return "", false },
			AppSupportDir:   p["appSupport"],
			AppData:         p["appData"],
			UserData:        p["userData"],
			Logs:            p["logs"],
			CrashDumps:      p["crashDumps"],
			Home:            p["home"],
		},
		Resources:   (*diffResources)(w),
		LoginItem:   (*diffLoginItem)(w),
		Network:     (*diffNetwork)(w),
		Loopback:    (*diffLoopbackStarter)(w),
		DesktopLink: (*diffDesktopLink)(w),
		Diagnostics: (*diffDiagnostics)(w),
		AppCatalog:  (*diffCatalog)(w),
		Updater:     (*diffUpdater)(w),
		PanicWipe: func(ctx store.PanicWipeContext, _ store.PanicWipeActions) error {
			_, err := w.op("panic.wipe", []any{map[string]any{
				"platform": ctx.Platform, "isPackaged": ctx.IsPackaged, "appPid": ctx.AppPID,
				"homeDir": normPath(ctx.HomeDir), "appDataDir": normPath(ctx.AppDataDir), "userDataDir": normPath(ctx.UserDataDir),
				"logsDir": normPath(ctx.LogsDir), "userStateDir": normPath(ctx.UserStateDir),
			}}, nil)
			return err
		},
		SpawnDetached: func(file string, args []string) error {
			w.call("spawnDetached", file, args)
			return nil
		},
		InstallLogSink: func(dir string) { w.call("log.installSink", normPath(dir)) },
		Log: func(level LogLevel, parts []any) {
			texts := make([]string, len(parts))
			for i, part := range parts {
				texts[i] = diffFormatPart(part)
			}
			w.record(map[string]any{"e": "log", "level": string(level), "text": strings.Join(texts, " ")})
		},
		X25519: func() ([]byte, []byte, error) {
			priv := bytes.Repeat([]byte{0x11}, 32)
			key, err := ecdh.X25519().NewPrivateKey(priv)
			if err != nil {
				return nil, nil, err
			}
			return priv, key.PublicKey().Bytes(), nil
		},
		Random: func() float64 {
			r := w.sc.Random[w.random%len(w.sc.Random)]
			w.random++
			return r
		},
		Platform:   w.sc.Platform,
		Arch:       "x64",
		OSRelease:  "10.0.1",
		ExecPath:   "/app/PangeaVPN.exe",
		Pid:        4242,
		Argv:       w.sc.Argv,
		Env:        w.sc.Env,
		Version:    "1.2.3",
		IsPackaged: w.sc.IsPackaged,
	}
}

// diffFormatPart is the recorder's formatPart.
func diffFormatPart(part any) string {
	switch t := part.(type) {
	case string:
		return t
	case nil:
		return "null"
	case error:
		return errText(t)
	}
	if part == clientkit.Undefined {
		return "undefined"
	}
	s, ok := clientkit.StringifyJSON(part)
	if !ok {
		return "undefined"
	}
	return s
}

// ── steps ──────────────────────────────────────────────────────

func (w *diffWorld) runStep(m *Main, st diffStep) {
	switch {
	case st.Parallel != nil:
		w.loop.Post(func() {
			for _, one := range st.Parallel {
				w.invoke(m, one)
			}
		})
		w.loop.RunPending()
		return
	case st.Invoke != "":
		w.loop.Post(func() { w.invoke(m, st) })
		w.loop.RunPending()
		return
	case st.Advance != nil:
		w.loop.Advance(time.Duration(*st.Advance * float64(time.Millisecond)))
		return
	case st.Network:
		for _, fn := range slices.Clone(w.networkListeners) {
			fn()
		}
		w.loop.RunPending()
		return
	case st.Loopback != nil:
		if w.loopback != nil {
			w.loopback.settle(*st.Loopback, nil)
		}
		w.loop.RunPending()
		return
	case st.Hook != "":
		if fn := w.apiHooks[st.Hook]; fn != nil {
			fn(st.Value)
		}
		w.loop.RunPending()
		return
	}
	switch st.Event {
	case "tray.click":
		if w.tray {
			w.dispatch(host.EventTrayClick, nil)
		}
	case "tray.menu":
		if w.tray {
			w.dispatch(host.EventTrayMenu, map[string]any{"id": st.ID})
		}
	case "app.menu":
		if w.appMenu {
			w.dispatch(host.EventAppMenu, map[string]any{"id": st.ID})
		}
	case "window.blur":
		if w.win != nil {
			w.win.focused = false
			w.dispatch(host.EventWindowBlur, nil)
		}
	case "window.show":
		if w.win != nil {
			w.dispatch(host.EventWindowShow, nil)
		}
	case "window.hide":
		if w.win != nil {
			w.dispatch(host.EventWindowHide, nil)
		}
	case "window.move":
		if w.win != nil {
			w.dispatch(host.EventWindowMove, nil)
		}
	case "window.close":
		if w.win != nil && !w.win.destroyed {
			w.dispatch(host.EventWindowClose, nil)
		}
	case "notification.click":
		if w.notifications[st.ID] {
			w.dispatch(host.EventNotificationClick, map[string]any{"id": st.ID})
		}
	case "shortcut":
		if w.shortcuts[st.Accelerator] {
			w.dispatch(host.EventShortcut, map[string]any{"accelerator": st.Accelerator})
		}
	case "app.secondInstance":
		w.dispatch(host.EventSecondInstance, map[string]any{"argv": []any{}})
	case "app.activate":
		w.dispatch(host.EventActivate, nil)
	case "app.beforeQuit":
		w.dispatch(host.EventBeforeQuit, nil)
	case "screen.changed":
		w.dispatch(host.EventDisplaysChanged, nil)
	default:
		panic("unknown step " + st.Event)
	}
	w.loop.RunPending()
}

func (w *diffWorld) dispatch(kind string, data map[string]any) {
	for _, l := range slices.Clone(w.listeners) {
		l(host.Event{Kind: kind, Data: data})
	}
}

func (w *diffWorld) invoke(m *Main, st diffStep) {
	m.Invoke(st.Invoke, st.Args, func(v any, err error) {
		if err != nil {
			w.record(map[string]any{"e": "reply", "channel": st.Invoke, "error": err.Error()})
			return
		}
		w.record(map[string]any{"e": "reply", "channel": st.Invoke, "value": v})
	})
}

// ── Electron ───────────────────────────────────────────────────

type diffHost diffWorld

var (
	diffCursor     = host.Point{X: 1800, Y: 1060}
	diffDisplay    = host.Display{ID: 1, Bounds: host.Rect{Width: 1920, Height: 1080}, WorkArea: host.Rect{Width: 1920, Height: 1040}, ScaleFactor: 1}
	diffTrayBounds = host.Rect{X: 1790, Y: 1044, Width: 24, Height: 32}
)

func (h *diffHost) w() *diffWorld { return (*diffWorld)(h) }

func (h *diffHost) CreateWindow(opts host.WindowOptions) {
	win := &diffWindow{}
	if opts.X != nil {
		win.position = host.Point{X: *opts.X, Y: *opts.Y}
	}
	h.win = win
	opts.IconPath = normPath(opts.IconPath)
	h.w().hostCall("createWindow", opts)
}
func (h *diffHost) SetWindowBounds(r host.Rect) {
	if h.win != nil {
		h.win.position = host.Point{X: r.X, Y: r.Y}
	}
	h.w().hostCall("setWindowBounds", r)
}
func (h *diffHost) SetWindowPosition(x, y int) {
	if h.win != nil {
		h.win.position = host.Point{X: x, Y: y}
	}
	h.w().hostCall("setWindowPosition", x, y)
}
func (h *diffHost) WindowPosition() host.Point {
	if h.win == nil {
		return host.Point{}
	}
	return h.win.position
}
func (h *diffHost) SetWindowOpacity(o float64) {
	h.w().hostCall("setWindowOpacity", math.Round(o*1e9)/1e9)
}
func (h *diffHost) ShowWindow() {
	if h.win != nil {
		h.win.visible, h.win.focused = true, true
	}
	h.w().hostCall("showWindow")
}
func (h *diffHost) HideWindow() {
	if h.win != nil {
		h.win.visible, h.win.focused = false, false
	}
	h.w().hostCall("hideWindow")
}
func (h *diffHost) FocusWindow() {
	if h.win != nil {
		h.win.focused = true
	}
	h.w().hostCall("focusWindow")
}
func (h *diffHost) RestoreWindow() {
	if h.win != nil {
		h.win.minimized = false
	}
	h.w().hostCall("restoreWindow")
}
func (h *diffHost) WindowState() host.WindowState {
	if h.win == nil || h.win.destroyed {
		return host.WindowState{}
	}
	return host.WindowState{Exists: true, Visible: h.win.visible, Focused: h.win.focused, Minimized: h.win.minimized}
}
func (h *diffHost) SetVisibleOnAllWorkspaces(v bool) { h.w().hostCall("setVisibleOnAllWorkspaces", v) }
func (h *diffHost) DestroyWindow() {
	h.w().hostCall("destroyWindow")
	if h.win != nil {
		h.win.destroyed, h.win.visible = true, false
	}
}
func (h *diffHost) InstallSecurityGuards()        { h.w().hostCall("installSecurityGuards") }
func (h *diffHost) CursorScreenPoint() host.Point { return diffCursor }
func (h *diffHost) PrimaryDisplay() host.Display  { return diffDisplay }
func (h *diffHost) AllDisplays() []host.Display   { return []host.Display{diffDisplay} }
func (h *diffHost) CreateTray(iconPath, toolTip string) {
	h.tray = true
	h.w().hostCall("createTray", normPath(iconPath), toolTip)
}
func (h *diffHost) SetTrayImage(iconPath string) { h.w().hostCall("setTrayImage", normPath(iconPath)) }
func (h *diffHost) SetTrayToolTip(text string)   { h.w().hostCall("setTrayToolTip", text) }
func (h *diffHost) SetTrayMenu(items []host.MenuItem) {
	h.w().hostCall("setTrayMenu", items)
}
func (h *diffHost) TrayBounds() host.Rect { return diffTrayBounds }
func (h *diffHost) DestroyTray() {
	h.w().hostCall("destroyTray")
	h.tray = false
}
func (h *diffHost) NotificationsSupported() bool { return true }
func (h *diffHost) ShowNotification(n host.Notification) {
	h.notifications[n.ID] = true
	n.IconPath = normPath(n.IconPath)
	h.w().hostCall("showNotification", n)
}
func (h *diffHost) RegisterShortcut(accelerator string) bool {
	h.w().hostCall("registerShortcut", accelerator)
	ok := !h.sc.ShortcutTaken
	if ok {
		h.shortcuts[accelerator] = true
	}
	return ok
}
func (h *diffHost) UnregisterShortcut(accelerator string) {
	h.w().hostCall("unregisterShortcut", accelerator)
	delete(h.shortcuts, accelerator)
}
func (h *diffHost) IsShortcutRegistered(accelerator string) bool { return h.shortcuts[accelerator] }
func (h *diffHost) ShowOpenDialog(opts host.OpenDialogOptions) host.OpenDialogResult {
	h.w().hostCall("showOpenDialog", opts)
	if r, ok := h.w().nextReply("host.showOpenDialog"); ok {
		return into[host.OpenDialogResult](decodeOrdered(r.Value))
	}
	return host.OpenDialogResult{Canceled: true, FilePaths: []string{}}
}
func (h *diffHost) OpenExternal(url string) error {
	h.w().hostCall("openExternal", url)
	return nil
}
func (h *diffHost) OpenPath(p string) string {
	h.w().hostCall("openPath", normPath(p))
	if r, ok := h.w().nextReply("host.openPath"); ok {
		return into[string](decodeOrdered(r.Value))
	}
	return ""
}
func (h *diffHost) ReadShortcutLink(string) (host.ShortcutLink, error) {
	return host.ShortcutLink{}, errors.New("no shortcut links here")
}
func (h *diffHost) FileIcon(string, string) (string, error) { return "", errors.New("no icons here") }
func (h *diffHost) Locale() string                          { return h.sc.OSLocale }
func (h *diffHost) SetAppUserModelID(id string)             { h.w().hostCall("setAppUserModelId", normPath(id)) }
func (h *diffHost) FocusApp()                               { h.w().hostCall("focusApp") }
func (h *diffHost) Quit()                                   { h.w().hostCall("quit") }
func (h *diffHost) Relaunch(args []string)                  { h.w().hostCall("relaunch", args) }
func (h *diffHost) SetDockVisible(visible bool) {
	h.dockVisible = visible
	h.w().hostCall("setDockVisible", visible)
}
func (h *diffHost) SetDockIcon(iconPath string) { h.w().hostCall("setDockIcon", normPath(iconPath)) }
func (h *diffHost) DockVisible() bool           { return h.dockVisible }
func (h *diffHost) SetOpenAtLogin(enabled bool) error {
	h.w().hostCall("setOpenAtLogin", enabled)
	return nil
}
func (h *diffHost) OpenAtLogin() (bool, error) { return false, nil }
func (h *diffHost) OpenedAtLogin() bool        { return false }
func (h *diffHost) SetApplicationMenu(items []host.MenuItem) {
	if items == nil {
		h.w().hostCall("setApplicationMenu", nil)
		return
	}
	h.appMenu = true
	h.w().hostCall("setApplicationMenu", items)
}

var _ host.Host = (*diffHost)(nil)

// ── daemon ─────────────────────────────────────────────────────

type diffDaemon diffWorld

func (d *diffDaemon) w() *diffWorld { return (*diffWorld)(d) }

func (d *diffDaemon) ok(fn string, args ...any) (daemonclient.OkResponse, error) {
	v, err := d.w().op(fn, args, nil)
	if err != nil {
		return daemonclient.OkResponse{}, err
	}
	return into[daemonclient.OkResponse](v), nil
}

func (d *diffDaemon) raw(fn string, args ...any) (json.RawMessage, error) {
	v, err := d.w().op(fn, args, nil)
	if err != nil {
		return nil, err
	}
	s, ok := clientkit.StringifyJSON(v)
	if !ok {
		return nil, nil
	}
	return json.RawMessage(s), nil
}

func (d *diffDaemon) PQOffer(context.Context) (*dhub.PostQuantumOffer, error) {
	d.w().call("daemon.pqOffer")
	return nil, nil
}
func (d *diffDaemon) PQFinish(context.Context, string, dhub.PostQuantumAnswer) (string, error) {
	d.w().call("daemon.pqFinish")
	return "", errors.New("no post-quantum here")
}
func (d *diffDaemon) PQEncapsulate(context.Context, string, string) (*dhub.Encapsulation, error) {
	d.w().call("daemon.pqEncapsulate")
	return nil, nil
}
func (d *diffDaemon) GetStatusJSON(context.Context) (json.RawMessage, error) {
	return d.raw("daemon.getStatus")
}
func (d *diffDaemon) Connect(_ context.Context, id string, opts daemonclient.ConnectOptions) (daemonclient.OkResponse, error) {
	return d.ok("daemon.connect", id, compact(opts))
}
func (d *diffDaemon) Switch(_ context.Context, id string, opts daemonclient.ConnectOptions) (daemonclient.OkResponse, error) {
	return d.ok("daemon.switch", id, compact(opts))
}
func (d *diffDaemon) Disconnect(_ context.Context, opts daemonclient.DisconnectOptions) (daemonclient.OkResponse, error) {
	return d.ok("daemon.disconnect", compact(opts))
}
func (d *diffDaemon) GetLogs(_ context.Context, since *float64) (json.RawMessage, error) {
	var s any
	if since != nil {
		s = *since
	}
	return d.raw("daemon.getLogs", s)
}
func (d *diffDaemon) GetFileLogs(context.Context, *float64) (json.RawMessage, error) {
	return d.raw("daemon.getFileLogs")
}
func (d *diffDaemon) GetCrashLog(context.Context, *float64) (string, error) {
	v, err := d.w().op("daemon.getCrashLog", nil, nil)
	return into[string](v), err
}
func (d *diffDaemon) Survey(_ context.Context, targets []profile.SurveyTarget) ([]string, error) {
	// The targets as JSON.stringify wrote them, key order and all.
	raw, err := json.Marshal(targets)
	if err != nil {
		return nil, err
	}
	v, err := d.w().op("daemon.survey", []any{decodeOrdered(raw)}, func() (any, error) { return []any{}, nil })
	if err != nil {
		return nil, err
	}
	lines := []string{}
	if list, ok := v.([]any); ok {
		for _, line := range list {
			lines = append(lines, clientkit.JSString(line))
		}
	}
	return lines, nil
}
func (d *diffDaemon) GetConfig(context.Context) (json.RawMessage, error) {
	return d.raw("daemon.getConfig")
}
func (d *diffDaemon) SetConfig(_ context.Context, profiles json.RawMessage) (daemonclient.OkResponse, error) {
	return d.ok("daemon.setConfig", profiles)
}
func (d *diffDaemon) PermitHosts(_ context.Context, hosts []string) (daemonclient.OkResponse, error) {
	if hosts == nil {
		hosts = []string{}
	}
	return d.ok("daemon.permitHosts", hosts)
}
func (d *diffDaemon) EngageKillSwitch(_ context.Context, opts daemonclient.EngageKillSwitchOptions) (daemonclient.OkResponse, error) {
	return d.ok("daemon.engageKillSwitch", compact(opts))
}
func (d *diffDaemon) ClearKillSwitch(context.Context) (daemonclient.OkResponse, error) {
	return d.ok("daemon.clearKillSwitch")
}
func (d *diffDaemon) ClearTransportMemory(context.Context) (daemonclient.OkResponse, error) {
	return d.ok("daemon.clearTransportMemory")
}
func (d *diffDaemon) SelfUninstall(_ context.Context, pid float64) (daemonclient.OkResponse, error) {
	return d.ok("daemon.selfUninstall", pid)
}
func (d *diffDaemon) InstallUpdate(_ context.Context, pkgPath, sha256 string) error {
	_, err := d.w().op("daemon.installUpdate", []any{pkgPath, sha256}, nil)
	return err
}
func (d *diffDaemon) GetSplitTunnel(context.Context) (*daemonclient.SplitTunnelConfig, error) {
	v, err := d.w().op("daemon.getSplitTunnel", nil, nil)
	if err != nil || v == nil || v == clientkit.Undefined {
		return nil, err
	}
	c := into[daemonclient.SplitTunnelConfig](v)
	return &c, nil
}
func (d *diffDaemon) SetSplitTunnel(_ context.Context, body daemonclient.SplitTunnelWriteBody, _ *daemonclient.SplitTunnelConfig) (*daemonclient.SplitTunnelResult, error) {
	v, err := d.w().op("daemon.setSplitTunnel", []any{body}, nil)
	if err != nil || v == nil || v == clientkit.Undefined {
		return nil, err
	}
	r := into[struct {
		OK      bool                              `json:"ok"`
		Config  daemonclient.SplitTunnelConfig    `json:"config"`
		Invalid []daemonclient.SplitTunnelInvalid `json:"invalid"`
	}](v)
	return &daemonclient.SplitTunnelResult{OK: r.OK, Config: r.Config, Invalid: r.Invalid}, nil
}
func (d *diffDaemon) StartSsProxy(_ context.Context, p daemonclient.SsProxyProfile) (daemonclient.HubProxy, error) {
	v, err := d.w().op("daemon.startSsProxy", []any{p}, nil)
	return into[daemonclient.HubProxy](v), err
}
func (d *diffDaemon) StopSsProxy(context.Context) (daemonclient.OkResponse, error) {
	return d.ok("daemon.stopSsProxy")
}
func (d *diffDaemon) StartRealityProxy(_ context.Context, p daemonclient.RealityProxyProfile) (daemonclient.HubProxy, error) {
	v, err := d.w().op("daemon.startRealityProxy", []any{p}, nil)
	return into[daemonclient.HubProxy](v), err
}
func (d *diffDaemon) StopRealityProxy(context.Context) (daemonclient.OkResponse, error) {
	return d.ok("daemon.stopRealityProxy")
}

var _ Daemon = (*diffDaemon)(nil)

type diffDaemonProcess diffWorld

func (d *diffDaemonProcess) EnsureRunning(_ context.Context, o daemonproc.EnsureOptions) error {
	_, err := (*diffWorld)(d).op("daemonProcess.ensureRunning", []any{map[string]any{"forceRestart": o.ForceRestart}}, nil)
	return err
}
func (d *diffDaemonProcess) RestartElevated(_ context.Context, onElevationComplete func()) error {
	_, err := (*diffWorld)(d).op("daemonProcess.restartElevated", nil, func() (any, error) {
		onElevationComplete()
		return clientkit.Undefined, nil
	})
	return err
}
func (d *diffDaemonProcess) Stop()                       { (*diffWorld)(d).call("daemonProcess.stop") }
func (d *diffDaemonProcess) DaemonTokenUnreadable() bool { return d.sc.DaemonTokenUnreadable }

// ── PangeaApiClient ────────────────────────────────────────────

type diffAPI diffWorld

func (a *diffAPI) w() *diffWorld { return (*diffWorld)(a) }

func (a *diffAPI) cachedServers() []any {
	v := decodeOrdered(a.sc.CachedServers)
	list, _ := v.([]any)
	if list == nil {
		return []any{}
	}
	return list
}

func (a *diffAPI) GetServers(context.Context) ([]any, error) {
	v, err := a.w().op("api.getServers", nil, func() (any, error) { return a.cachedServers(), nil })
	if err != nil {
		return nil, err
	}
	list, _ := v.([]any)
	return list, nil
}
func (a *diffAPI) Provision(_ context.Context, serverID, entryServerID string) (*clientkit.OrderedJSObject, error) {
	v, err := a.w().op("api.provision", []any{serverID, entryServerID}, func() (any, error) {
		id := "auto-" + serverID
		if entryServerID != "" {
			id += "-via-" + entryServerID
		}
		o := clientkit.NewOrderedJSObject()
		o.Set("id", id)
		o.Set("name", serverID)
		o.Set("server", serverID+".example")
		return o, nil
	})
	if err != nil {
		return nil, err
	}
	o, _ := v.(*clientkit.OrderedJSObject)
	return o, nil
}
func (a *diffAPI) GetHubIp() (string, bool) {
	if a.sc.HubIP == nil {
		return "", false
	}
	return *a.sc.HubIP, true
}
func (a *diffAPI) GetCachedServers() []*clientkit.OrderedJSObject {
	var out []*clientkit.OrderedJSObject
	for _, s := range a.cachedServers() {
		if o, ok := s.(*clientkit.OrderedJSObject); ok {
			out = append(out, o)
		}
	}
	return out
}
func (a *diffAPI) GetWireguardMtu() int     { return a.apiState.mtu }
func (a *diffAPI) GetCustomDns() []string   { return a.apiState.customDns }
func (a *diffAPI) GetHubInTunnel() bool     { return a.apiState.hubInTunnel }
func (a *diffAPI) RetryHubNow()             { a.w().call("api.retryHubNow") }
func (a *diffAPI) ClearCache()              { a.w().call("api.clearCache") }
func (a *diffAPI) HubPathReady() bool       { return false }
func (a *diffAPI) IsDohEnabled() bool       { return a.apiState.doh }
func (a *diffAPI) GetDeadDropEnabled() bool { return a.apiState.deadDrop }
func (a *diffAPI) IsPostQuantumEnabled() bool {
	return a.apiState.pq
}
func (a *diffAPI) GetHubMethods() hub.HubMethods { return a.apiState.hubMethods }
func (a *diffAPI) GetHubStatus() hub.HubStatus {
	return hub.HubStatus{Methods: a.apiState.hubMethods}
}
func (a *diffAPI) TokenLogin(_ context.Context, token string) (*api.TokenLoginResponse, error) {
	v, err := a.w().op("api.tokenLogin", []any{token}, func() (any, error) {
		o := clientkit.NewOrderedJSObject()
		o.Set("vpnAccessToken", token)
		u := clientkit.NewOrderedJSObject()
		u.Set("id", "u1")
		o.Set("user", u)
		return o, nil
	})
	if err != nil {
		return nil, err
	}
	o, _ := v.(*clientkit.OrderedJSObject)
	tok, _ := o.Get("vpnAccessToken")
	s, _ := tok.(string)
	return &api.TokenLoginResponse{VPNAccessToken: s, Data: o}, nil
}
func (a *diffAPI) RegisterDevice(_ context.Context, pub, name string) (*clientkit.OrderedJSObject, error) {
	v, err := a.w().op("api.registerDevice", []any{pub, name}, func() (any, error) {
		o := clientkit.NewOrderedJSObject()
		o.Set("friendlyName", name)
		return o, nil
	})
	if err != nil {
		return nil, err
	}
	o, _ := v.(*clientkit.OrderedJSObject)
	return o, nil
}
func (a *diffAPI) DeregisterDevice(_ context.Context, pub string) error {
	_, err := a.w().op("api.deregisterDevice", []any{pub}, nil)
	return err
}
func (a *diffAPI) SetIdentityPubkey(k string) {
	a.w().call("api.setIdentityPubkey", k)
	a.apiState.identityPubkey = &k
}
func (a *diffAPI) IdentityPubkey() (string, bool) {
	if a.apiState.identityPubkey == nil {
		return "", false
	}
	return *a.apiState.identityPubkey, true
}
func (a *diffAPI) GetLicenseKey() (string, bool) {
	if a.apiState.licenseKey == nil {
		return "", false
	}
	return *a.apiState.licenseKey, true
}
func (a *diffAPI) SetLicenseKey(k string) {
	a.w().call("api.setLicenseKey", k)
	a.apiState.licenseKey = &k
}
func (a *diffAPI) RevokeAppToken(context.Context) error {
	_, err := a.w().op("api.revokeAppToken", nil, nil)
	return err
}
func (a *diffAPI) RevokeUnusedAppToken(_ context.Context, token string) error {
	_, err := a.w().op("api.revokeUnusedAppToken", []any{token}, nil)
	return err
}
func (a *diffAPI) SetNamesWrapKey(k []byte) { a.w().call("api.setNamesWrapKey", b64OrNull(k)) }
func (a *diffAPI) RedeemDesktopLink(_ context.Context, code string) (*api.RedeemedDesktopLink, error) {
	v, err := a.w().op("api.redeemDesktopLink", []any{code}, func() (any, error) {
		o := clientkit.NewOrderedJSObject()
		o.Set("sealed", "seal:"+diffAppToken)
		o.Set("namesWrapSealed", "wrap:names")
		return o, nil
	})
	if err != nil {
		return nil, err
	}
	r := into[struct {
		Sealed          string  `json:"sealed"`
		NamesWrapSealed *string `json:"namesWrapSealed"`
	}](v)
	return &api.RedeemedDesktopLink{Sealed: r.Sealed, NamesWrapSealed: r.NamesWrapSealed}, nil
}
func (a *diffAPI) GetSubscription(context.Context) (any, error) {
	v, err := a.w().op("api.getSubscription", nil, func() (any, error) { return nil, nil })
	return v, err
}
func (a *diffAPI) AnonymousRequest(_ context.Context, method, route string, _ any, _ float64) (int, any, error) {
	v, err := a.w().op("api.anonymousRequest", []any{method, route}, func() (any, error) {
		o := clientkit.NewOrderedJSObject()
		o.Set("status", float64(200))
		o.Set("body", clientkit.NewOrderedJSObject())
		return o, nil
	})
	if err != nil {
		return 0, nil, err
	}
	o, _ := v.(*clientkit.OrderedJSObject)
	status, _ := o.Get("status")
	body, _ := o.Get("body")
	n, _ := status.(float64)
	return int(n), body, nil
}
func (a *diffAPI) ListDevices(context.Context) ([]any, error) {
	v, err := a.w().op("api.listDevices", nil, func() (any, error) { return []any{}, nil })
	if err != nil {
		return nil, err
	}
	list, _ := v.([]any)
	return list, nil
}
func (a *diffAPI) RemoveDevice(_ context.Context, id string) error {
	_, err := a.w().op("api.removeDevice", []any{id}, nil)
	return err
}
func (a *diffAPI) RenameDevice(_ context.Context, id string, name any) error {
	if name == clientkit.Undefined {
		name = nil
	}
	_, err := a.w().op("api.renameDevice", []any{id, name}, nil)
	return err
}
func (a *diffAPI) TestHubMethod(method hub.HubMethod) hub.HubMethodTestResult {
	v, err := a.w().op("api.testHubMethod", []any{method}, func() (any, error) {
		return hub.HubMethodTestResult{Method: method, OK: true}, nil
	})
	if err != nil {
		return hub.HubMethodTestResult{Method: method}
	}
	return into[hub.HubMethodTestResult](v)
}
func (a *diffAPI) SetDohEnabled(v bool) {
	a.w().call("api.setDohEnabled", v)
	a.apiState.doh = v
}
func (a *diffAPI) SetHubMethods(m hub.HubMethods) {
	a.w().call("api.setHubMethods", m)
	a.apiState.hubMethods = m
}
func (a *diffAPI) SetDeadDropEnabled(v bool) {
	a.w().call("api.setDeadDropEnabled", v)
	a.apiState.deadDrop = v
}
func (a *diffAPI) SetPostQuantumEnabled(v bool) {
	a.w().call("api.setPostQuantumEnabled", v)
	a.apiState.pq = v
}
func (a *diffAPI) SetWireguardMtu(v any) int {
	a.w().call("api.setWireguardMtu", v)
	f, ok := v.(float64)
	if ok && f == math.Trunc(f) && f >= 1280 && f <= 1500 {
		a.apiState.mtu = int(f)
	} else {
		a.apiState.mtu = 1280
	}
	return a.apiState.mtu
}
func (a *diffAPI) SetCustomDns(v any) ([]string, error) {
	a.w().call("api.setCustomDns", v)
	list, ok := v.([]any)
	if !ok {
		return nil, &api.TypeError{Message: "customDns must be a list of addresses"}
	}
	out := []string{}
	for _, x := range list {
		s, isStr := x.(string)
		if !isStr {
			return nil, &api.TypeError{Message: "customDns must be a list of addresses"}
		}
		out = append(out, s)
	}
	a.apiState.customDns = out
	return out, nil
}
func (a *diffAPI) SetHubInTunnel(v any) {
	a.w().call("api.setHubInTunnel", v)
	a.apiState.hubInTunnel = v == true
}
func (a *diffAPI) SetCachedHubIp(v any)            { a.w().call("api.setCachedHubIp", v) }
func (a *diffAPI) SetCachedHubShadowsocks(v any)   { a.w().call("api.setCachedHubShadowsocks", v) }
func (a *diffAPI) SetCachedHubReality(v any)       { a.w().call("api.setCachedHubReality", v) }
func (a *diffAPI) SetCachedHubRoutes(v any)        { a.w().call("api.setCachedHubRoutes", v) }
func (a *diffAPI) SetCachedFrontedEndpoints(v any) { a.w().call("api.setCachedFrontedEndpoints", v) }

// The TS client has no reserve floor, so this call is not part of the recording.
func (a *diffAPI) SetDeadDropReserveSeq(any) {}

// Nor did it keep edge addresses: recorded only when there are any.
func (a *diffAPI) SetCachedCdnEdges(v any) {
	if v != clientkit.Undefined {
		a.w().call("api.setCachedCdnEdges", v)
	}
}
func (a *diffAPI) SetDeadDropState(seq, last any) { a.w().call("api.setDeadDropState", seq, last) }
func (a *diffAPI) SetCachedServers(v any)         { a.w().call("api.setCachedServers", v) }
func (a *diffAPI) SetCachedSubscription(v any)    { a.w().call("api.setCachedSubscription", v) }

func diffHook[T any](a *diffAPI, name string, fn func(T)) {
	a.apiHooks[name] = func(raw json.RawMessage) { fn(into[T](decodeOrdered(raw))) }
}

func (a *diffAPI) OnHubIp(fn func(string))                   { diffHook(a, "onHubIp", fn) }
func (a *diffAPI) OnHubStatusChanged(fn func(hub.HubStatus)) { diffHook(a, "onHubStatusChanged", fn) }
func (a *diffAPI) OnFrontedEndpointsResolved(fn func([]string)) {
	diffHook(a, "onFrontedEndpointsResolved", fn)
}
func (a *diffAPI) OnDeadDropStateChanged(fn func(api.DeadDropState)) {
	diffHook(a, "onDeadDropStateChanged", fn)
}
func (a *diffAPI) OnHubShadowsocksResolved(fn func([]hub.HubShadowsocksCreds)) {
	diffHook(a, "onHubShadowsocksResolved", fn)
}
func (a *diffAPI) OnHubRealityResolved(fn func([]hub.HubRealityCreds)) {
	diffHook(a, "onHubRealityResolved", fn)
}
func (a *diffAPI) OnHubRoutesChanged(fn func(dhub.HubRoutes)) {
	a.apiHooks["onHubRoutesChanged"] = func(raw json.RawMessage) { fn(dhub.RestoreHubRoutes(raw)) }
}
func (a *diffAPI) OnCdnEdgesChanged(fn func(map[string]api.CdnEdge)) {
	diffHook(a, "onCdnEdgesChanged", fn)
}
func (a *diffAPI) OnServersResolved(fn func([]*clientkit.OrderedJSObject)) {
	a.apiHooks["onServersResolved"] = func(raw json.RawMessage) {
		var out []*clientkit.OrderedJSObject
		list, _ := decodeOrdered(raw).([]any)
		for _, s := range list {
			if o, ok := s.(*clientkit.OrderedJSObject); ok {
				out = append(out, o)
			}
		}
		fn(out)
	}
}
func (a *diffAPI) OnSubscriptionResolved(fn func(*hub.CachedSubscription)) {
	a.apiHooks["onSubscriptionResolved"] = func(raw json.RawMessage) {
		s := into[hub.CachedSubscription](decodeOrdered(raw))
		fn(&s)
	}
}
func (a *diffAPI) SetPostQuantum(dhub.PostQuantumProvider) { a.w().call("api.setPostQuantum") }
func (a *diffAPI) SetDaemonStarted(<-chan struct{})        { a.w().call("api.setDaemonStarted") }
func (a *diffAPI) SetShadowsocksHubProxy(api.ShadowsocksHubProxy) {
	a.w().call("api.setShadowsocksHubProxy")
}
func (a *diffAPI) SetRealityHubProxy(api.RealityHubProxy) { a.w().call("api.setRealityHubProxy") }

var _ API = (*diffAPI)(nil)

// ── auth ───────────────────────────────────────────────────────

type diffAuthStore diffWorld

func (s *diffAuthStore) w() *diffWorld { return (*diffWorld)(s) }

func (s *diffAuthStore) LoginWithToken(token string, user any) (auth.AuthState, error) {
	v, err := s.w().op("auth.loginWithToken", []any{token}, func() (any, error) {
		s.auth.authenticated = true
		if user == clientkit.Undefined {
			user = nil
		}
		s.auth.user = user
		return auth.AuthState{Authenticated: true, User: user}, nil
	})
	if err != nil {
		return auth.AuthState{}, err
	}
	st, _ := v.(auth.AuthState)
	return st, nil
}
func (s *diffAuthStore) GetAuthState() auth.AuthState {
	v, _ := s.w().op("auth.getAuthState", nil, func() (any, error) {
		return auth.AuthState{Authenticated: s.auth.authenticated, User: s.auth.user}, nil
	})
	st, _ := v.(auth.AuthState)
	return st
}
func (s *diffAuthStore) Logout() {
	_, _ = s.w().op("auth.logout", nil, func() (any, error) {
		s.auth.authenticated, s.auth.user = false, nil
		return clientkit.Undefined, nil
	})
}
func (s *diffAuthStore) SaveLicenseKey(key string) error {
	_, err := s.w().op("auth.saveLicenseKey", []any{key}, func() (any, error) {
		s.auth.licenseKey = &key
		return clientkit.Undefined, nil
	})
	return err
}
func (s *diffAuthStore) LoadLicenseKey() (string, bool) {
	v, err := s.w().op("auth.loadLicenseKey", nil, func() (any, error) {
		if s.auth.licenseKey == nil {
			return nil, nil
		}
		return *s.auth.licenseKey, nil
	})
	k, ok := v.(string)
	return k, ok && err == nil
}
func (s *diffAuthStore) ClearLicenseKey() {
	_, _ = s.w().op("auth.clearLicenseKey", nil, func() (any, error) {
		s.auth.licenseKey = nil
		return clientkit.Undefined, nil
	})
}
func (s *diffAuthStore) SaveIdentityKeyPair(keys auth.IdentityKeyPair) error {
	_, err := s.w().op("auth.saveIdentityKeyPair", []any{map[string]any{"privateKey": keys.PrivateKey, "publicKey": keys.PublicKey}}, func() (any, error) {
		s.auth.identity = &keys
		return clientkit.Undefined, nil
	})
	return err
}
func (s *diffAuthStore) LoadIdentityKeyPair() (auth.IdentityKeyPair, bool) {
	v, err := s.w().op("auth.loadIdentityKeyPair", nil, func() (any, error) {
		if s.auth.identity == nil {
			return nil, nil
		}
		return *s.auth.identity, nil
	})
	k, ok := v.(auth.IdentityKeyPair)
	return k, ok && err == nil
}
func (s *diffAuthStore) SaveNamesWrapKey(key []byte) error {
	enc, _ := b64OrNull(key).(string)
	_, err := s.w().op("auth.saveNamesWrapKey", []any{b64OrNull(key)}, func() (any, error) {
		s.auth.namesWrapKey = &enc
		return clientkit.Undefined, nil
	})
	return err
}
func (s *diffAuthStore) LoadNamesWrapKey() ([]byte, bool) {
	v, err := s.w().op("auth.loadNamesWrapKey", nil, func() (any, error) {
		if s.auth.namesWrapKey == nil || *s.auth.namesWrapKey == "" {
			return nil, nil
		}
		b, _ := base64.StdEncoding.DecodeString(*s.auth.namesWrapKey)
		return b, nil
	})
	b, ok := v.([]byte)
	return b, ok && err == nil
}
func (s *diffAuthStore) ClearNamesWrapKey() {
	_, _ = s.w().op("auth.clearNamesWrapKey", nil, func() (any, error) {
		s.auth.namesWrapKey = nil
		return clientkit.Undefined, nil
	})
}

var _ Auth = (*diffAuthStore)(nil)

// ── files ──────────────────────────────────────────────────────

type diffFiles diffWorld

func (f *diffFiles) w() *diffWorld { return (*diffWorld)(f) }

func (f *diffFiles) ReadFile(p string) ([]byte, error) {
	p = normPath(p)
	v, err := f.w().op("fs.readFile", []any{p}, func() (any, error) {
		raw, ok := f.vfs[p]
		if !ok {
			return nil, &missingFileError{path: p}
		}
		return raw, nil
	})
	if err != nil {
		return nil, err
	}
	s, _ := v.(string)
	return []byte(s), nil
}
func (f *diffFiles) WriteFile(p string, data []byte) error {
	p = normPath(p)
	_, err := f.w().op("fs.writeFile", []any{p}, func() (any, error) {
		f.vfs[p] = string(data)
		return clientkit.Undefined, nil
	})
	return err
}
func (f *diffFiles) Rename(from, to string) error {
	from, to = normPath(from), normPath(to)
	_, err := f.w().op("fs.rename", []any{from, to}, func() (any, error) {
		raw, ok := f.vfs[from]
		if !ok {
			return nil, &missingFileError{path: from}
		}
		delete(f.vfs, from)
		f.vfs[to] = raw
		return clientkit.Undefined, nil
	})
	return err
}
func (f *diffFiles) MkdirAll(p string) error {
	_, err := f.w().op("fs.mkdir", []any{normPath(p)}, nil)
	return err
}
func (f *diffFiles) RemoveAll(p string) error {
	p = normPath(p)
	_, err := f.w().op("fs.rm", []any{p}, func() (any, error) {
		delete(f.vfs, p)
		return clientkit.Undefined, nil
	})
	return err
}
func (f *diffFiles) ReadSettings(paths store.SettingsPaths) (json.RawMessage, error) {
	p := normPath(paths.Primary)
	v, err := f.w().op("fs.readSettings", []any{p}, func() (any, error) {
		raw, ok := f.vfs[p]
		if !ok || !json.Valid([]byte(raw)) {
			return clientkit.NewOrderedJSObject(), nil
		}
		return decodeOrdered(json.RawMessage(raw)), nil
	})
	if err != nil {
		return nil, err
	}
	s, _ := clientkit.StringifyJSON(v)
	return json.RawMessage(s), nil
}
func (f *diffFiles) WriteSettings(primary string, settings any) error {
	p := normPath(primary)
	_, err := f.w().op("fs.writeSettings", []any{p, settings}, func() (any, error) {
		s, _ := clientkit.StringifyJSON(settings)
		f.vfs[p] = s
		return clientkit.Undefined, nil
	})
	return err
}
func (f *diffFiles) EnsureUserStateDir() (string, error) {
	v, err := f.w().op("fs.ensureUserStateDir", nil, func() (any, error) { return f.sc.Paths["userState"], nil })
	s, _ := v.(string)
	return s, err
}
func (f *diffFiles) ReadSecret(p string) (string, bool) {
	p = normPath(p)
	v, err := f.w().op("secret.read", []any{p}, func() (any, error) {
		raw, ok := f.vfs[p]
		if !ok || !strings.HasPrefix(raw, "secret:") {
			return nil, nil
		}
		return strings.TrimPrefix(raw, "secret:"), nil
	})
	s, ok := v.(string)
	return s, ok && err == nil
}
func (f *diffFiles) WriteSecret(p, value string) error {
	p = normPath(p)
	_, err := f.w().op("secret.write", []any{p, value}, func() (any, error) {
		f.vfs[p] = "secret:" + value
		return clientkit.Undefined, nil
	})
	return err
}

var _ Files = (*diffFiles)(nil)

// ── the OS modules ─────────────────────────────────────────────

type diffResources diffWorld

func (r *diffResources) get(key string) (string, bool) {
	v, ok := r.sc.Resources[key]
	return v, ok && v != ""
}
func (r *diffResources) WindowsAppIconPath() (string, bool) { return r.get("windowsAppIcon") }
func (r *diffResources) TrayIconPath() (string, bool)       { return r.get("trayIcon") }
func (r *diffResources) ConnectedTrayIconPath() (string, bool) {
	return r.get("connectedTrayIcon")
}
func (r *diffResources) MacAppIconPath() (string, bool) { return r.get("macAppIcon") }
func (r *diffResources) DockIconPath(accent string) (string, bool) {
	dir, ok := r.get("dockIcons")
	if !ok {
		return "", false
	}
	return dir + "/" + accent + ".png", true
}

type diffLoginItem diffWorld

func (l *diffLoginItem) SetEnabled(enabled bool) error {
	_, err := (*diffWorld)(l).op("loginItem.setEnabled", []any{enabled}, func() (any, error) {
		l.loginItem = enabled
		return clientkit.Undefined, nil
	})
	return err
}
func (l *diffLoginItem) IsEnabled() (bool, error) {
	v, err := (*diffWorld)(l).op("loginItem.isEnabled", nil, func() (any, error) { return l.loginItem, nil })
	b, _ := v.(bool)
	return b, err
}

type diffNetwork diffWorld

func (n *diffNetwork) Start()             { (*diffWorld)(n).call("network.start") }
func (n *diffNetwork) OnChange(fn func()) { n.networkListeners = append(n.networkListeners, fn) }

type diffLoopback struct {
	w       *diffWorld
	onCode  func(string, error)
	settled bool
	code    string
	err     error
}

func (l *diffLoopback) settle(code string, err error) {
	if l.settled {
		return
	}
	l.settled, l.code, l.err = true, code, err
	if l.onCode != nil {
		l.onCode(code, err)
	}
}
func (l *diffLoopback) Port() int { return 41234 }
func (l *diffLoopback) OnCode(fn func(string, error)) {
	l.onCode = fn
	if l.settled {
		fn(l.code, l.err)
	}
}
func (l *diffLoopback) Close() {
	l.w.call("loopback.close")
	l.settle("", &app.LoopbackClosedError{Reason: "closed"})
}

type diffLoopbackStarter diffWorld

func (s *diffLoopbackStarter) Start(opts app.LoopbackOptions) (LoopbackCallback, error) {
	w := (*diffWorld)(s)
	var text any
	if opts.Text != nil {
		text = map[string]any{"done": opts.Text.Done, "invalid": opts.Text.Invalid}
	}
	v, err := w.op("loopback.start", []any{map[string]any{"state": opts.State, "timeoutMs": opts.TimeoutMs, "text": text}}, func() (any, error) {
		cb := &diffLoopback{w: w}
		w.loopback = cb
		return cb, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(*diffLoopback), nil
}

const diffAppToken = "pgt1_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

type diffDesktopLink diffWorld

func (d *diffDesktopLink) GenerateKeys() (app.DesktopLinkKeys, error) {
	(*diffWorld)(d).call("link.generateKeys")
	pub := bytes.Repeat([]byte{0x22}, 32)
	return app.DesktopLinkKeys{PublicKey: pub, K: base64.RawURLEncoding.EncodeToString(pub)}, nil
}
func (d *diffDesktopLink) NewState() string { return "state-1" }
func (d *diffDesktopLink) OpenSeal(sealed any, _ app.DesktopLinkKeys) (string, error) {
	if s, ok := sealed.(string); ok && strings.HasPrefix(s, "seal:") {
		return strings.TrimPrefix(s, "seal:"), nil
	}
	return "", &app.DesktopLinkSealError{Message: "the sign-in could not be opened"}
}
func (d *diffDesktopLink) OpenNamesWrap(sealed any, _ app.DesktopLinkKeys) ([]byte, error) {
	if s, ok := sealed.(string); ok && strings.HasPrefix(s, "wrap:") {
		return []byte(strings.TrimPrefix(s, "wrap:")), nil
	}
	return nil, &app.DesktopLinkSealError{Message: "the names wrap key could not be opened"}
}

type diffDiagnostics diffWorld

func (d *diffDiagnostics) Collect(_ context.Context, s diag.Sources) (*diag.Payload, error) {
	var note any
	if s.Note != nil {
		note = *s.Note
	}
	v, err := (*diffWorld)(d).op("diag.collect", []any{map[string]any{
		"appVersion": s.AppVersion, "platform": s.Platform, "arch": s.Arch, "osRelease": s.OSRelease,
		"logDir": normPath(s.LogDir), "appSupportDir": normPath(s.AppSupportDir), "crashDumpsDir": normPath(s.CrashDumpsDir),
		"logFileName": s.LogFileName, "hostSnapshot": s.HostSnapshot != nil, "note": note,
	}}, func() (any, error) { return &diag.Payload{Sections: []diag.Section{}}, nil })
	if err != nil {
		return nil, err
	}
	if p, ok := v.(*diag.Payload); ok {
		return p, nil
	}
	p := into[diag.Payload](v)
	return &p, nil
}
func (d *diffDiagnostics) Spool(_ *diag.Payload, dir string) (string, error) {
	v, err := (*diffWorld)(d).op("diag.spool", []any{normPath(dir)}, func() (any, error) { return "/logs/report.json", nil })
	s, _ := v.(string)
	return s, err
}
func (d *diffDiagnostics) Upload(context.Context, *diag.Payload, diag.UploadOptions) diag.UploadResult {
	v, err := (*diffWorld)(d).op("diag.upload", nil, func() (any, error) {
		return diag.UploadResult{OK: true, ReportCode: "R-1"}, nil
	})
	if err != nil {
		return diag.UploadResult{Reason: "unreachable"}
	}
	if r, ok := v.(diag.UploadResult); ok {
		return r
	}
	return into[diag.UploadResult](v)
}
func (d *diffDiagnostics) WindowsHostSnapshot(context.Context) (string, error) { return "", nil }
func (d *diffDiagnostics) DarwinHostSnapshot(context.Context, []dhub.SniProbeTarget, []string) (string, error) {
	return "", nil
}

type diffCatalog diffWorld

var diffGame = appcatalog.AppEntry{ID: "game", Name: "Game", Rule: `C:\Apps\game.exe`, Exe: `C:\Apps\game.exe`, Kind: "exe"}

func (c *diffCatalog) List(refresh bool) ([]appcatalog.AppEntry, error) {
	v, err := (*diffWorld)(c).op("catalog.list", []any{refresh}, func() (any, error) {
		return []appcatalog.AppEntry{diffGame}, nil
	})
	if err != nil {
		return nil, err
	}
	return into[[]appcatalog.AppEntry](v), nil
}
func (c *diffCatalog) Describe(rules []string) ([]appcatalog.AppEntry, error) {
	v, err := (*diffWorld)(c).op("catalog.describe", []any{rules}, func() (any, error) {
		out := []appcatalog.AppEntry{}
		for _, r := range rules {
			e := diffGame
			e.ID, e.Rule = r, r
			out = append(out, e)
		}
		return out, nil
	})
	if err != nil {
		return nil, err
	}
	return into[[]appcatalog.AppEntry](v), nil
}
func (c *diffCatalog) Icons(keys []string) []appcatalog.AppIcon {
	v, err := (*diffWorld)(c).op("catalog.icons", []any{keys}, func() (any, error) {
		out := []appcatalog.AppIcon{}
		for _, k := range keys {
			out = append(out, appcatalog.AppIcon{Key: k, Icon: "data:image/png;base64,AA=="})
		}
		return out, nil
	})
	if err != nil {
		return nil
	}
	return into[[]appcatalog.AppIcon](v)
}
func (c *diffCatalog) DialogOptions() appcatalog.OpenDialogOptions {
	return appcatalog.OpenDialogOptions{Title: "Choose an app", ButtonLabel: "Add", Properties: []string{"openFile"}}
}
func (c *diffCatalog) DescribePick(picked string) (appcatalog.BrowseResult, error) {
	v, err := (*diffWorld)(c).op("catalog.describePick", []any{normPath(picked)}, func() (any, error) {
		e := diffGame
		e.Exe = picked
		return appcatalog.BrowseResult{OK: true, Entry: &e}, nil
	})
	if err != nil {
		return appcatalog.BrowseResult{}, err
	}
	return into[appcatalog.BrowseResult](v), nil
}

type diffUpdater diffWorld

func (u *diffUpdater) Setup(func() bool, func() bool, func(context.Context, float64) (int, any, error),
	func(context.Context, string, string) error) {
	(*diffWorld)(u).call("updater.setup")
}
