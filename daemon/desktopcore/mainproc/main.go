// Package mainproc is apps/desktop/src/main/main.ts, the Electron main
// process, ported to Go function by function. Names and order follow
// main.ts (Go-cased), so the two read side by side:
//
//	main.go      module state, the loop plumbing, and boot()/the app events
//	window.go    window, anchor, tray, tray hint and status notifications
//	connect.go   rotation, network recovery, tray connect and the provision flows
//	settings.go  settings.json, the register*Setting helpers, sanitisers
//	signin.go    the connect IPC, sign-in, sign-out and browser sign-in
//	handlers.go  every ipcMain.handle, on the bridge.Bus
//	startup.go   daemon recovery, applyPersistedSettings, the API client's
//	             wiring, the Dock, the app menu, the daemon start and panic wipe
//
// main.ts ran on one thread with async functions. The port runs on a
// loop.Loop with the same model (see desktopcore/ui/loop): each async
// function is a task that runs until it awaits, and each await of
// something outside main.ts (the daemon, the hub, a file) is one macrotask,
// as a settled I/O promise was. Electron calls go to host.Host; IPC
// handlers are registered on bridge.Bus with main.ts's channels and reply
// shapes.
package mainproc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/api"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/app"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/daemonclient"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/diag"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/host"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/store"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/loop"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/hub"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/i18n"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/profile"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/view"
)

const (
	setWidth                = 640
	setHeight               = 440
	daemonRestartBackoffMs  = 5000
	maxSetConfigProfiles    = 64
	browserSignInTTLMs      = 10 * 60 * 1000
	trayStatusPollMs        = 4000
	showDurationMs          = 180
	showSteps               = 12
	hideDurationMs          = 150
	hideSteps               = 10
	anchorFixupBudget       = 8
	dockSwitchSettleMs      = 500
	blurPollMs              = 30
	blurSafetyMs            = 500
	panicQuitDelayMs        = 1200
	diagnosticsUploadTimeMs = 30000
)

// Linux WMs place a frameless window where they like as they map it, and some
// keep nudging it after, so the anchor has to be re-asserted rather than set once.
var anchorReassertDelaysMs = []float64{0, 60, 180, 400}

// Mirrors ACCENT_NAMES in renderer/accentThemes.ts; each has a build/dock icon.
var dockIconAccents = []string{"terra", "purple", "ocean", "emerald", "rose"}

func isDockIconAccent(value any) bool {
	s, ok := value.(string)
	if !ok {
		return false
	}
	for _, a := range dockIconAccents {
		if a == s {
			return true
		}
	}
	return false
}

// The transports a user may pin; anything else is "auto".
var pinnableTransports = map[string]bool{
	"cloak": true, "naive": true, "reality": true, "hysteria2": true, "shadowsocks": true, "tectonic": true,
	"anytls": true, "tuic": true, "wss": true, "cdn": true, "cdnws": true, "snowflake": true, "wireguard": true,
}

// browserSignInSession is BrowserSignInSession.
type browserSignInSession struct {
	keys     app.DesktopLinkKeys
	loopback LoopbackCallback
	busy     bool
}

// pendingCredential is pendingBrowserCredential.
type pendingCredential struct {
	token     string
	namesWrap []byte
}

// Main is main.ts's module state. Every field is touched on the loop only,
// except where noted.
type Main struct {
	d      Deps
	loop   *loop.Loop
	bus    *bridge.Bus
	host   host.Host
	daemon Daemon
	api    API
	auth   Auth
	files  Files
	log    func(level LogLevel, parts []any)

	platform string
	locale   i18n.Locale

	// handlers are the ipcMain.handle registrations, by channel.
	handlers map[string]func(args []any) (any, error)
	// inflight counts blocking calls running off the loop.
	inflight atomic.Int64

	mainWindow             bool
	tray                   bool
	isQuitting             bool
	trayStatusState        string
	trayStatusDetail       string
	trayStatusReconnecting bool
	trayStatusOffline      bool
	trayStatusKillSwitch   bool
	// trayStatusKillSwitchUnset: the status had no killSwitchActive (a daemon
	// from before it), which main.ts kept as undefined: a Disconnect item
	// whose enabled is undefined is enabled.
	trayStatusKillSwitchUnset bool
	trayActionInProgress      bool
	trayStatusRefresh         *loop.Promise
	trayStatusTimer           int
	lastConnectedProfileID    *string
	trayDefaultImage          string
	trayConnectedImage        string
	lastDaemonRestartAtMs     float64
	daemonRecoveryInProg      bool
	// A native dialog takes focus from the popover; hiding it then would strand the dialog.
	nativeDialogOpen bool
	trayHintShown    bool

	managedProfileID  *string
	lastServerID      *string
	lastEntryServerID *string
	multihopPrefs     profile.MultihopPrefs
	// Hub-registered WireGuard peers still worth reusing, keyed by profile id.
	provisionedProfiles      store.ProfileRecords
	registeredProfileID      string // the last one registered in this run: the only key the hub still has
	connectionAttemptRunning bool
	allowLanEnabled          bool
	// Auto mode dials transports in parallel unless this is switched off.
	transportRaceEnabled bool
	// Tectonic copies light traffic onto a second lane each way; off by default for cover.
	gamingModeEnabled      bool
	launchAtStartupEnabled bool
	// Lockdown (kill switch while disconnected) and auto-connect (reconnect on
	// launch/drop) shipped as one "alwaysConnected" toggle, migrated on load below.
	lockdownEnabled    bool
	autoConnectEnabled bool
	// OS notifications on connection status changes; on by default, off in Settings.
	notificationsEnabled bool
	// macOS only: off hides the Dock icon, leaving PangeaVPN in the menu bar alone.
	showInDockEnabled bool
	// macOS only: the Dock icon takes the accent colour, as the iOS Home Screen
	// icon does.
	iconMatchesAccentEnabled bool
	iconAccent               string
	// Switching the Dock icon deactivates the app for a moment, which the popover
	// would otherwise take for the user clicking away.
	dockSwitching bool
	// Panic wipe: the global removal shortcut is inert until the user opts in.
	panicWipeEnabled bool
	// "auto", or one transport only, or "wireguard".
	preferredTransport string
	// Stored language preference: a locale code, or "system" to follow the OS.
	localePref   string
	hiddenLaunch bool

	watchingDisplays bool
	anchoredWindow   bool
	macPopover       bool
	anchorTimers     []int
	anchorFixupsLeft int
	showing          bool
	hiding           bool

	lastNotifiedStatus *app.StatusSnapshot
	notificationSeq    int
	notificationClicks map[string]func()

	serverRotationInFlight bool
	lastServerRotationAtMs float64
	networkRecoverInProg   bool
	lastNetworkRecoverAtMs float64
	// Set by an explicit Disconnect, cleared by any deliberate connect.
	userDisconnected bool

	attempts app.AttemptTracker

	settingsWriteChain *loop.Promise

	browserSignIn            *browserSignInSession
	pendingBrowserCredential *pendingCredential

	splitWriter *splitTunnelWriter
	catalog     AppCatalog

	trayMenuClicks map[string]func()
	appMenuClicks  map[string]func()

	// daemonStarted is closed once launch has tried to start the daemon.
	daemonStarted     chan struct{}
	daemonStartedOnce sync.Once

	panicInProgress  bool
	panicLastPressMs float64

	// shared is read off the loop (the window resolver the updater calls,
	// the SNI probe's preferred profile).
	shared struct {
		sync.Mutex
		mainWindow             bool
		lastConnectedProfileID *string
		// lastExhaustionSurvey: the survey taken when every transport last
		// failed, kept for the next report.
		lastExhaustionSurvey *string
	}
	lastExhaustionSurveyAtMs float64
}

// New builds the main process. Nothing runs until Boot.
func New(d Deps) *Main {
	l := d.Loop
	if l == nil {
		l = loop.New()
	}
	if d.Log == nil {
		d.Log = func(LogLevel, []any) {}
	}
	m := &Main{
		d:        d,
		loop:     l,
		bus:      d.Bus,
		host:     d.Host,
		daemon:   d.Daemon,
		api:      d.API,
		auth:     d.Auth,
		files:    d.Files,
		log:      d.Log,
		platform: d.Platform,
		locale:   i18n.DefaultLocale,
		handlers: map[string]func([]any) (any, error){},

		trayStatusState:          "DISCONNECTED",
		trayStatusDetail:         "idle",
		provisionedProfiles:      store.NewProfileRecords(),
		allowLanEnabled:          true,
		transportRaceEnabled:     true,
		notificationsEnabled:     true,
		showInDockEnabled:        true,
		iconMatchesAccentEnabled: true,
		iconAccent:               "terra",
		preferredTransport:       "auto",
		localePref:               "system",
		notificationClicks:       map[string]func(){},
		trayMenuClicks:           map[string]func(){},
		appMenuClicks:            map[string]func(){},
		daemonStarted:            make(chan struct{}),
		settingsWriteChain:       l.Resolved(nil),
	}
	for _, arg := range d.Argv {
		if isHiddenLaunchArg(arg) {
			m.hiddenLaunch = true
			break
		}
	}
	// Wayland refuses to let a client place its own window, so there the popover
	// becomes an ordinary window that closes to the tray instead of a tray anchor.
	m.anchoredWindow = view.CanAnchorWindow(d.Env, d.Platform, d.Argv)
	m.macPopover = m.anchoredWindow && d.Platform == "darwin"
	return m
}

// Loop is the main process's thread.
func (m *Main) Loop() *loop.Loop { return m.loop }

// ── Loop plumbing ──────────────────────────────────────────────

// await runs op off the loop and parks the running task until it returns:
// one macrotask, as awaiting a promise that I/O settles was. Must be called
// from a task (loop.Async / loop.Go).
func await[T any](m *Main, op func(ctx context.Context) (T, error)) (T, error) {
	p := m.loop.NewPromise()
	type result struct {
		v   T
		err error
	}
	settle := func(r result) {
		m.loop.Post(func() {
			if r.err != nil {
				p.Reject(r.err)
			} else {
				p.Resolve(r.v)
			}
		})
	}
	if m.d.Inline {
		v, err := op(context.Background())
		settle(result{v, err})
	} else {
		m.inflight.Add(1)
		go func() {
			defer m.inflight.Add(-1)
			v, err := op(context.Background())
			settle(result{v, err})
		}()
	}
	v, err := m.loop.Await(p)
	if err != nil {
		var zero T
		return zero, err
	}
	// A nil interface T (an `any` op that answered nil) does not assert.
	out, _ := v.(T)
	return out, nil
}

// awaitCtx is await with the caller's context (an attempt's signal).
func awaitCtx[T any](m *Main, ctx context.Context, op func(ctx context.Context) (T, error)) (T, error) {
	return await(m, func(context.Context) (T, error) { return op(ctx) })
}

// do is await for a call with no value.
func (m *Main) do(op func(ctx context.Context) error) error {
	_, err := await(m, func(ctx context.Context) (struct{}, error) { return struct{}{}, op(ctx) })
	return err
}

// hop is one macrotask with nothing behind it: a promise the OS settles
// (dock.show()).
func (m *Main) hop() {
	_ = m.do(func(context.Context) error { return nil })
}

// awaitPromise is `await p` on a promise made on the loop.
func (m *Main) awaitPromise(p *loop.Promise) (any, error) { return m.loop.Await(p) }

// awaitCall is `await asyncFn()`: fn runs now as its own async function, and
// the caller resumes a microtask after fn returns, as awaiting its promise
// did. Where another task runs alongside (a settings write a connect left
// behind), that tick decides which of them reaches the daemon first.
func awaitCall[T any](m *Main, fn func() (T, error)) (T, error) {
	type result struct {
		v   T
		err error
	}
	p := m.async(func() (any, error) {
		v, err := fn()
		return result{v, err}, nil
	})
	v, err := m.awaitPromise(p)
	r, ok := v.(result)
	if !ok {
		var zero T
		return zero, err
	}
	return r.v, r.err
}

// spawn is `void asyncFn()`: it runs fn as a task now, until its first await.
func (m *Main) spawn(fn func()) { m.loop.Go(fn) }

// async runs fn as an async function and returns its promise.
func (m *Main) async(fn func() (any, error)) *loop.Promise {
	return m.loop.Async(func() any {
		v, err := fn()
		if err != nil {
			loop.Throw(err)
		}
		return v
	})
}

// post queues fn on the loop from any goroutine (an OS event, a hook).
func (m *Main) post(fn func()) { m.loop.Post(fn) }

func (m *Main) nowMs() float64 { return m.loop.NowMs() }

// nodeDelay is how Node reads a timer delay: anything below 1ms, above
// 2^31-1 or not a number is 1ms (a browser lets 0 be 0).
func nodeDelay(ms float64) float64 {
	if !(ms >= 1 && ms <= 2147483647) {
		return 1
	}
	return ms
}

func (m *Main) setTimeout(fn func(), ms float64) int  { return m.loop.SetTimeout(fn, nodeDelay(ms)) }
func (m *Main) setInterval(fn func(), ms float64) int { return m.loop.SetInterval(fn, nodeDelay(ms)) }
func (m *Main) clearTimer(id int)                     { m.loop.ClearTimeout(id) }

// ── console ────────────────────────────────────────────────────

func (m *Main) consoleLog(parts ...any)   { m.log(LevelLog, consoleParts(parts)) }
func (m *Main) consoleInfo(parts ...any)  { m.log(LevelInfo, consoleParts(parts)) }
func (m *Main) consoleWarn(parts ...any)  { m.log(LevelWarn, consoleParts(parts)) }
func (m *Main) consoleError(parts ...any) { m.log(LevelError, consoleParts(parts)) }

// consoleParts renders errors as console printed an Error's first line.
func consoleParts(parts []any) []any {
	out := make([]any, len(parts))
	for i, p := range parts {
		if err, ok := p.(error); ok {
			out[i] = errText(err)
		} else {
			out[i] = p
		}
	}
	return out
}

// errName is the JS class name the TS error carried.
func errName(err error) string {
	var (
		dh  *daemonclient.DaemonHTTPError
		ae  *api.AuthError
		lr  *api.LoginRejectedError
		se  *api.SubscriptionExpiredError
		cc  *api.ConnectCancelledError
		hu  *api.HubUnreachableError
		hr  *api.HubRequestUnansweredError
		te  *api.TypeError
		dse *app.DesktopLinkSealError
		dce *app.DesktopLinkCodeError
		lce *app.LoopbackClosedError
	)
	switch {
	case errors.Is(err, daemonclient.ErrTransportExhausted):
		return "TransportExhaustedError"
	case errors.Is(err, daemonclient.ErrHostOffline):
		return "HostOfflineError"
	case errors.As(err, &dh):
		return "DaemonHttpError"
	case errors.As(err, &ae):
		return "AuthError"
	case errors.As(err, &lr):
		return "LoginRejectedError"
	case errors.As(err, &se):
		return "SubscriptionExpiredError"
	case errors.As(err, &cc):
		return "ConnectCancelledError"
	case errors.As(err, &hu):
		return "HubUnreachableError"
	case errors.As(err, &hr):
		return "HubRequestUnansweredError"
	case errors.As(err, &te):
		return "TypeError"
	case errors.As(err, &dse):
		return "DesktopLinkSealError"
	case errors.As(err, &dce):
		return "DesktopLinkCodeError"
	case errors.As(err, &lce):
		return "LoopbackClosedError"
	}
	var named interface{ JSName() string }
	if errors.As(err, &named) {
		return named.JSName()
	}
	return "Error"
}

// errText is String(err): "Name: message".
func errText(err error) string { return errName(err) + ": " + err.Error() }

func sanitizeLog(v any) string { return diag.SanitizeLog(v) }

// jsError is `new Error(message)` thrown by main.ts itself.
type jsError struct{ msg string }

func (e *jsError) Error() string { return e.msg }

func newError(format string, args ...any) error {
	if len(args) == 0 {
		return &jsError{msg: format}
	}
	return &jsError{msg: fmt.Sprintf(format, args...)}
}

// isConnectCancelled is `err instanceof ConnectCancelledError`.
func isConnectCancelled(err error) bool {
	var cc *api.ConnectCancelledError
	return errors.As(err, &cc)
}

func isAuthError(err error) bool {
	var ae *api.AuthError
	return errors.As(err, &ae)
}

func isDaemonHTTPError(err error) bool {
	var dh *daemonclient.DaemonHTTPError
	return errors.As(err, &dh)
}

// ── i18n ───────────────────────────────────────────────────────

// mt is the main process's translate, in the locale fixed at boot.
func (m *Main) mt(key string, params ...string) string {
	var p map[string]string
	if len(params) > 0 {
		p = map[string]string{}
		for i := 0; i+1 < len(params); i += 2 {
			p[params[i]] = params[i+1]
		}
	}
	return i18n.MT(m.locale, key, p)
}

func (m *Main) mtState(state string) string { return i18n.MTState(m.locale, state) }

// ── shared reads ───────────────────────────────────────────────

func (m *Main) setMainWindow(exists bool) {
	m.mainWindow = exists
	m.shared.Lock()
	m.shared.mainWindow = exists
	m.shared.Unlock()
}

func (m *Main) setLastConnectedProfileID(id *string) {
	m.lastConnectedProfileID = id
	m.shared.Lock()
	m.shared.lastConnectedProfileID = id
	m.shared.Unlock()
}

// ── small JS helpers ───────────────────────────────────────────

func strPtr(s string) *string { return &s }

// joinPath is path.join.
func joinPath(parts ...string) string { return filepath.Join(parts...) }

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// orNil is a *string as JSON: the value or null.
func orNil(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

func itoa(n int) string { return strconv.Itoa(n) }

// obj builds an ordered object from key/value pairs, skipping Undefined.
func obj(kv ...any) *clientkit.OrderedJSObject {
	o := clientkit.NewOrderedJSObject()
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] == clientkit.Undefined {
			continue
		}
		o.Set(kv[i].(string), kv[i+1])
	}
	return o
}

// get reads a property of a parsed JSON value; Undefined when absent.
func get(v any, key string) any {
	if o, ok := v.(*clientkit.OrderedJSObject); ok {
		if x, ok := o.Get(key); ok {
			return x
		}
	}
	return clientkit.Undefined
}

func getString(v any, key string) (string, bool) {
	s, ok := get(v, key).(string)
	return s, ok
}

// plain turns parsed JSON into encoding/json's shapes (maps), for the
// clientkit normalisers that take those.
func plain(v any) any {
	switch t := v.(type) {
	case *clientkit.OrderedJSObject:
		out := map[string]any{}
		for _, k := range t.Keys() {
			x, _ := t.Get(k)
			out[k] = plain(x)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = plain(x)
		}
		return out
	}
	return v
}

// parseJSON is JSON.parse with ordered objects.
func parseJSON(raw []byte) (any, error) {
	v, err := clientkit.DecodeOrderedJSON(raw)
	if err != nil {
		return nil, &api.SyntaxError{Message: err.Error()}
	}
	return v, nil
}

// toJSON is JSON.stringify for a value bound for the daemon.
func toJSON(v any) json.RawMessage {
	s, ok := clientkit.StringifyJSON(v)
	if !ok {
		return json.RawMessage("null")
	}
	return json.RawMessage(s)
}

// profilesOf reads a daemon config's profiles.
func profilesOf(config any) []any {
	list, _ := get(config, "profiles").([]any)
	return list
}

func idOf(p any) string {
	s, _ := getString(p, "id")
	return s
}

func isHiddenLaunchArg(arg string) bool {
	return arg == "--hidden" || arg == "--start-minimized"
}

// hubMethodOf narrows an IPC argument to a hub method name.
func hubMethodOf(v any) (hub.HubMethod, bool) {
	if !hub.IsHubMethod(v) {
		return "", false
	}
	return hub.HubMethod(v.(string)), true
}
