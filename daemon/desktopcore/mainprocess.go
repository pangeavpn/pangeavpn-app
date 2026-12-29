package desktopcore

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/json"
	"fmt"
	mathrand "math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/api"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/app"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/appcatalog"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/auth"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/daemonproc"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/diag"
	dhub "github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/hub"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/mainproc"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/netwatch"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/platform"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/store"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/loop"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/update"
)

// The main process: what Electron's main.ts did, ported in package
// mainproc, runs inside the core once the shell says it is ready.
//
// Method
//
//	app.ready {argv?, isPackaged?, execPath?, osRelease?}
//	          Call once, after the shell answers "host.call" events and
//	          sends "host.event"s (its HostService is listening). Builds
//	          the main process over the real daemon, hub client and files
//	          and runs main.ts's boot(): window, tray, settings, IPC
//	          handlers on the bus, the daemon start. argv is the app's
//	          command line (--hidden starts in the tray); isPackaged is
//	          app.isPackaged (default true); execPath process.execPath
//	          (default this executable); osRelease os.release().
//	          Returns {started: bool}: false when Options.NoMainProcess is
//	          set, the presenter runs in preview mode, or it already ran.
//	          On macOS the core asks the shell openedAtLogin and, when it
//	          was, starts hidden as --hidden would (Electron never did).
//
// From then on the IPC channels ("pangea:*") are answered by the port, the
// OS surface goes out as "host.call" events, and the renderer's pushes come
// out as events named after their channel.

type appReadyArgs struct {
	Argv       []string `json:"argv"`
	IsPackaged *bool    `json:"isPackaged"`
	ExecPath   string   `json:"execPath"`
	OSRelease  string   `json:"osRelease"`
}

// mainProcess is the running port and what it needs to stop.
type mainProcess struct {
	m      *mainproc.Main
	api    *api.Client
	cancel context.CancelFunc
}

func (c *Core) appReady(args json.RawMessage) (any, error) {
	var a appReadyArgs
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	c.mu.Lock()
	refuse := c.noMainProcess || c.preview || c.main != nil || c.closed
	if !refuse {
		c.main = &mainProcess{} // claimed; filled below
	}
	c.mu.Unlock()
	if refuse {
		return map[string]bool{"started": false}, nil
	}
	mp := c.startMainProcess(a)
	c.mu.Lock()
	c.main = mp
	c.mu.Unlock()
	return map[string]bool{"started": true}, nil
}

// hubTime is the time by the hub's clock in Unix milliseconds, 0 before the hub has answered.
func (c *Core) hubTime() int64 {
	c.mu.Lock()
	mp := c.main
	c.mu.Unlock()
	if mp == nil || mp.api == nil {
		return 0
	}
	if t := mp.api.HubTime(); !t.IsZero() {
		return t.UnixMilli()
	}
	return 0
}

func (c *Core) stopMainProcess() {
	c.mu.Lock()
	mp := c.main
	c.mu.Unlock()
	if mp != nil && mp.cancel != nil {
		mp.cancel()
	}
}

// consoleSink is the main process's console: stderr, and once boot installs
// it, the size-capped app log file every line also goes to.
type consoleSink struct {
	mu   sync.Mutex
	file *store.LogWriter
}

func (s *consoleSink) install(dir string) {
	s.mu.Lock()
	first := s.file == nil
	if first {
		s.file = store.NewLogWriter(dir, store.DefaultLogMaxBytes, func(part any) string { return diag.SanitizeLog(part) })
	}
	s.mu.Unlock()
	if !first {
		return
	}
	// From here a crash of the core leaves its trace beside the log.
	lastCrash, err := installCrashOutput(dir)
	if err != nil {
		s.write(mainproc.LevelWarn, []any{"[main] a crash of the app's core would not be recorded:", err.Error()})
	}
	if !lastCrash.IsZero() {
		s.write(mainproc.LevelWarn, []any{fmt.Sprintf("[main] the app's core stopped unexpectedly at %s; what it printed is in %s.1", lastCrash.UTC().Format(time.RFC3339), diag.CoreCrashLogName)})
	}
}

// panicked records a panic a loop recovered from (one task of the main
// process or of the page failed; the app carries on). Printed alone it would
// go to an output a windowed app does not have.
func (s *consoleSink) panicked(where string, v any, stack []byte) {
	s.write(mainproc.LevelError, []any{fmt.Sprintf("[%s] uncaught panic: %v\n%s", where, v, stack)})
}

func (s *consoleSink) write(level mainproc.LogLevel, parts []any) {
	texts := make([]string, len(parts))
	for i, p := range parts {
		if str, ok := p.(string); ok {
			texts[i] = str
		} else {
			texts[i] = diag.SanitizeLog(p)
		}
	}
	fmt.Fprintln(os.Stderr, strings.Join(texts, " "))
	// console.info was never one of the methods the file sink wrapped.
	if level == mainproc.LevelInfo {
		return
	}
	s.mu.Lock()
	file := s.file
	s.mu.Unlock()
	if file != nil {
		file.Write(store.LogLevel(level), parts)
	}
}

func (c *Core) startMainProcess(a appReadyArgs) *mainProcess {
	h := currentHost()
	if c.mainHost != nil {
		h = c.mainHost(h)
	}
	if a.IsPackaged != nil {
		h.IsPackaged = *a.IsPackaged
	}
	if a.ExecPath != "" {
		h.ExecPath = a.ExecPath
	}
	nodePlatform := update.NodePlatform()
	sink := &consoleSink{}
	warnf := func(format string, args ...any) { sink.write(mainproc.LevelWarn, []any{fmt.Sprintf(format, args...)}) }
	logf := func(format string, args ...any) { sink.write(mainproc.LevelLog, []any{fmt.Sprintf(format, args...)}) }

	daemon := c.daemon
	client := api.New(api.Options{AppVersion: c.version, Logf: logf})
	manager := daemonproc.NewManager(daemonproc.Deps{
		Host: h,
		Status: func(ctx context.Context) error {
			_, err := daemon.GetStatus(ctx)
			return err
		},
		Pid:   os.Getpid(),
		Warnf: warnf,
	})
	l := loop.New()
	l.OnPanic = func(v any, stack []byte) { sink.panicked("main", v, stack) }
	c.mu.Lock()
	c.sink = sink
	c.mu.Unlock()
	catalog := appcatalog.CreateAppCatalog(nodePlatform, appcatalog.Deps{
		ExecPath: h.ExecPath,
		Home:     h.Home,
		Getenv:   h.Getenv,
		Logf:     logf,
	})
	env := map[string]string{}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = v
		}
	}
	argv := a.Argv
	if argv == nil {
		argv = os.Args
	}
	// macOS gives a login item no arguments, so the hidden start --hidden
	// asks for elsewhere is the app noticing it was opened at login. (The
	// Electron app never managed this and always showed its window.)
	if h.GOOS == "darwin" && c.host.OpenedAtLogin() {
		argv = append(slices.Clone(argv), "--hidden")
	}
	// __dirname of the compiled main.ts: resourcePaths looked for icons
	// relative to it.
	mainModuleDir := filepath.Join(h.ResourcesPath, "app.asar", "dist", "main")
	deps := mainproc.Deps{
		Bus:           c.bus,
		Host:          c.host,
		OnHostEvent:   c.host.OnEvent,
		Loop:          l,
		Daemon:        daemon,
		DaemonProcess: manager,
		API:           client,
		Auth:          auth.New(h, store.DefaultSecureStore()),
		Files:         osFiles{h},
		Paths: mainproc.Paths{
			UserStateDir:    h.UserStateDir(),
			LegacyStateFile: h.LegacyStateFilePath,
			AppSupportDir:   h.AppSupportDir(),
			AppData:         h.AppData,
			UserData:        h.UserData(),
			Logs:            h.Logs(),
			CrashDumps:      h.CrashDumps(),
			Home:            h.Home,
		},
		Resources:   resources{h, mainModuleDir},
		LoginItem:   loginItem{&platform.LoginItem{Host: h, Mac: c.host, Warnf: warnf}},
		Network:     networkWatcher{netwatch.New(netwatch.Options{Warnf: warnf})},
		Loopback:    loopback{},
		DesktopLink: desktopLink{},
		Diagnostics: diagnostics{},
		AppCatalog:  catalog,
		Updater: &updater{bus: c.bus, deps: update.Deps{
			AppVersion:   c.version,
			OpenExternal: c.host.OpenExternal,
			Warnf:        warnf,
		}},
		PanicWipe: store.PerformPanicWipe,
		SpawnDetached: func(file string, args []string) error {
			cmd := exec.Command(file, args...)
			detach(cmd)
			if err := cmd.Start(); err != nil {
				return err
			}
			return cmd.Process.Release()
		},
		InstallLogSink: sink.install,
		Log:            sink.write,
		X25519: func() ([]byte, []byte, error) {
			key, err := ecdh.X25519().GenerateKey(rand.Reader)
			if err != nil {
				return nil, nil, err
			}
			return key.Bytes(), key.PublicKey().Bytes(), nil
		},
		Random:     mathrand.Float64,
		Platform:   nodePlatform,
		Arch:       update.NodeArch(),
		OSRelease:  a.OSRelease,
		ExecPath:   h.ExecPath,
		Pid:        os.Getpid(),
		Argv:       argv,
		Env:        env,
		Version:    c.version,
		IsPackaged: h.IsPackaged,
	}
	if c.mainDeps != nil {
		c.mainDeps(&deps)
	}
	m := mainproc.New(deps)
	ctx, cancel := context.WithCancel(context.Background())
	go l.Run(ctx)
	m.Start()
	return &mainProcess{m: m, api: client, cancel: cancel}
}

// ── Adapters: the real modules behind mainproc.Deps ────────────

type osFiles struct{ h platform.Host }

func (osFiles) ReadFile(p string) ([]byte, error)         { return os.ReadFile(p) }
func (osFiles) WriteFile(p string, data []byte) error     { return os.WriteFile(p, data, 0o666) }
func (osFiles) Rename(from, to string) error              { return os.Rename(from, to) }
func (osFiles) MkdirAll(p string) error                   { return os.MkdirAll(p, 0o777) }
func (osFiles) RemoveAll(p string) error                  { return os.RemoveAll(p) }
func (f osFiles) EnsureUserStateDir() (string, error)     { return f.h.EnsureUserStateDir() }
func (osFiles) ReadSecret(p string) (string, bool)        { return store.ReadSecret(p) }
func (osFiles) WriteSecret(p, value string) error         { return store.WriteSecret(p, value) }
func (osFiles) WriteSettings(primary string, s any) error { return store.WriteSettings(primary, s) }
func (osFiles) ReadSettings(paths store.SettingsPaths) (json.RawMessage, error) {
	return store.ReadSettings(paths)
}

type resources struct {
	h   platform.Host
	dir string
}

func (r resources) WindowsAppIconPath() (string, bool)    { return r.h.WindowsAppIconPath(r.dir) }
func (r resources) TrayIconPath() (string, bool)          { return r.h.TrayIconPath(r.dir) }
func (r resources) ConnectedTrayIconPath() (string, bool) { return r.h.ConnectedTrayIconPath(r.dir) }
func (r resources) MacAppIconPath() (string, bool)        { return r.h.MacAppIconPath(r.dir) }
func (r resources) DockIconPath(accent string) (string, bool) {
	return r.h.DockIconPath(r.dir, accent)
}

type loginItem struct{ l *platform.LoginItem }

func (l loginItem) SetEnabled(enabled bool) error { return l.l.SetEnabled(enabled) }
func (l loginItem) IsEnabled() (bool, error)      { return l.l.IsEnabled(), nil }

type networkWatcher struct{ w *netwatch.Watcher }

func (n networkWatcher) Start()             { n.w.Start() }
func (n networkWatcher) OnChange(fn func()) { n.w.OnChange(func(string) { fn() }) }

type loopback struct{}

func (loopback) Start(opts app.LoopbackOptions) (mainproc.LoopbackCallback, error) {
	cb, err := app.StartLoopbackCallback(opts)
	if err != nil {
		return nil, err
	}
	return loopbackCallback{cb}, nil
}

type loopbackCallback struct{ cb *app.LoopbackCallback }

func (l loopbackCallback) Port() int { return l.cb.Port }
func (l loopbackCallback) Close()    { l.cb.Close() }
func (l loopbackCallback) OnCode(fn func(code string, err error)) {
	go func() { fn(l.cb.Code(context.Background())) }()
}

type desktopLink struct{}

func (desktopLink) GenerateKeys() (app.DesktopLinkKeys, error) { return app.GenerateDesktopLinkKeys() }
func (desktopLink) NewState() string                           { return app.NewDesktopLinkState() }
func (desktopLink) OpenSeal(sealed any, keys app.DesktopLinkKeys) (string, error) {
	return app.OpenDesktopLinkSeal(sealed, keys)
}
func (desktopLink) OpenNamesWrap(sealed any, keys app.DesktopLinkKeys) ([]byte, error) {
	return app.OpenDesktopLinkNamesWrap(sealed, keys)
}

type diagnostics struct{}

func (diagnostics) Collect(ctx context.Context, sources diag.Sources) (*diag.Payload, error) {
	return diag.CollectDiagnostics(ctx, sources)
}
func (diagnostics) Spool(payload *diag.Payload, dir string) (string, error) {
	return diag.SpoolDiagnostics(payload, dir)
}
func (diagnostics) Upload(ctx context.Context, payload *diag.Payload, options diag.UploadOptions) diag.UploadResult {
	return diag.UploadDiagnostics(ctx, payload, options)
}
func (diagnostics) WindowsHostSnapshot(ctx context.Context) (string, error) {
	return diag.CollectWindowsHostSnapshot(ctx)
}
func (diagnostics) DarwinHostSnapshot(ctx context.Context, targets []dhub.SniProbeTarget, snis []string) (string, error) {
	probes := make([]func(context.Context) (string, error), len(targets))
	for i, target := range targets {
		probes[i] = func(ctx context.Context) (string, error) { return dhub.CollectSniProbe(ctx, target, snis), nil }
	}
	return diag.CollectDarwinHostSnapshot(ctx, probes)
}

// updater is setupAutoUpdater: the update module over the bus.
type updater struct {
	bus  *bridge.Bus
	deps update.Deps
	u    *update.Updater
}

type updateHub struct {
	ready func() bool
	fetch func(ctx context.Context, timeoutMs float64) (int, any, error)
}

func (h updateHub) Ready() bool { return h.ready() }
func (h updateHub) FetchLatest(ctx context.Context, timeoutMs float64) (int, any, error) {
	return h.fetch(ctx, timeoutMs)
}

func (u *updater) Setup(window func() bool, hubReady func() bool,
	fetchLatest func(ctx context.Context, timeoutMs float64) (int, any, error),
	install func(ctx context.Context, pkgPath, sha256 string) error) {
	deps := u.deps
	deps.Window = func() update.Window {
		if window() {
			return u.bus
		}
		return nil
	}
	deps.Hub = updateHub{hubReady, fetchLatest}
	deps.MacInstaller = install
	u.u = update.Setup(deps)
	u.u.Register(u.bus)
}
