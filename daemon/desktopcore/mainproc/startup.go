package mainproc

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/api"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/app"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/daemonclient"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/daemonproc"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/host"
	dhub "github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/hub"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/store"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/update"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/hub"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/i18n"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/profile"
)

// ── Daemon recovery ────────────────────────────────────────────

// retryOptions is DaemonRetryOptions; allowRestart nil is the default (true).
type retryOptions struct {
	allowRestart *bool
}

func withDaemonRestartOnUnavailable[T any](m *Main, operation func(ctx context.Context) (T, error), action string, options retryOptions) (T, error) {
	// An async function of its own in main.ts: its caller resumes a tick after it returns.
	return awaitCall(m, func() (T, error) { return withDaemonRestart(m, operation, action, options) })
}

func withDaemonRestart[T any](m *Main, operation func(ctx context.Context) (T, error), action string, options retryOptions) (T, error) {
	allowRestart := options.allowRestart == nil || *options.allowRestart
	result, firstError := await(m, operation)
	if firstError == nil {
		return result, nil
	}
	var zero T
	if !isDaemonUnavailableError(firstError) {
		return zero, firstError
	}
	shouldForceRestart := isTokenMissingError(firstError) || isUnauthorizedError(firstError)
	if !allowRestart && !shouldForceRestart {
		return zero, firstError
	}

	now := m.nowMs()
	if now-m.lastDaemonRestartAtMs < daemonRestartBackoffMs {
		return zero, firstError
	}
	m.lastDaemonRestartAtMs = now
	m.consoleWarn("daemon unavailable during "+action+"; attempting restart", firstError)
	if err := m.do(func(ctx context.Context) error {
		return m.d.DaemonProcess.EnsureRunning(ctx, daemonproc.EnsureOptions{ForceRestart: shouldForceRestart})
	}); err != nil {
		return zero, err
	}
	return await(m, operation)
}

func isDaemonUnavailableError(err error) bool {
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "fetch failed") ||
		strings.Contains(message, "failed to fetch") ||
		strings.Contains(message, "econnrefused") ||
		strings.Contains(message, "socket hang up") ||
		strings.Contains(message, "daemon token not found") ||
		strings.Contains(message, "daemon unauthorized")
}

func isTokenMissingError(err error) bool {
	return strings.Contains(strings.ToLower(err.Error()), "daemon token not found")
}

func isUnauthorizedError(err error) bool {
	return strings.Contains(strings.ToLower(err.Error()), "daemon unauthorized")
}

func (m *Main) connectWithRecovery(profileID string) (daemonclient.OkResponse, error) {
	opts := m.connectionOptions()
	firstAttempt, err := withDaemonRestartOnUnavailable(m, func(ctx context.Context) (daemonclient.OkResponse, error) {
		return m.daemon.Connect(ctx, profileID, opts)
	}, "connect", retryOptions{})
	if err != nil {
		return firstAttempt, err
	}
	if firstAttempt.OK {
		return firstAttempt, nil
	}

	if !(m.platform == "darwin" && m.d.IsPackaged) {
		return firstAttempt, nil
	}

	if err := m.do(func(ctx context.Context) error {
		return m.d.DaemonProcess.EnsureRunning(ctx, daemonproc.EnsureOptions{ForceRestart: true})
	}); err != nil {
		m.consoleWarn("mac connect recovery failed", err)
		return firstAttempt, nil
	}
	second, err := await(m, func(ctx context.Context) (daemonclient.OkResponse, error) {
		return m.daemon.Connect(ctx, profileID, opts)
	})
	if err != nil {
		m.consoleWarn("mac connect recovery failed", err)
		return firstAttempt, nil
	}
	return second, nil
}

// ── Launch ─────────────────────────────────────────────────────

// Applies settings.json (hand-editable, so every field is defensively typed)
// onto module state at launch. Mirrors the validation each IPC setter applies.
func (m *Main) applyPersistedSettings(settings any) {
	field := func(key string) any { return get(settings, key) }
	// DoH defaults on, so a saved false is the only value that changes anything.
	if b, ok := field("dohEnabled").(bool); ok {
		m.api.SetDohEnabled(b)
	}
	// Reads the current shape, and migrates the directIpEnabled/directIpOnly
	// pair it replaced. Always yields at least one enabled method.
	methods := field("hubMethods")
	if methods == nil || methods == clientkit.Undefined {
		methods = settings
	}
	m.api.SetHubMethods(hub.NormalizeHubMethods(plain(methods)))
	if field("allowLan") == false {
		m.allowLanEnabled = false
	}
	// Racing defaults on, so a saved false is the only value that changes anything.
	if field("transportRace") == false {
		m.transportRaceEnabled = false
	}
	m.gamingModeEnabled = field("gamingMode") == true
	m.api.SetPostQuantumEnabled(field("postQuantum") == true)
	// settings.json is hand-editable, so this goes through the same normalizer
	// as IPC input — anything unusable falls back to the default.
	m.api.SetWireguardMtu(field("wireguardMtu"))
	if dns := field("customDns"); dns != clientkit.Undefined {
		// Invalid hand-edited settings fall back to the VPN server default.
		_, _ = m.api.SetCustomDns(dns)
	}
	m.api.SetHubInTunnel(field("hubInTunnel") == true)
	if s, ok := field("preferredTransport").(string); ok && pinnableTransports[s] {
		m.preferredTransport = s
	}
	if b, ok := field("launchAtStartup").(bool); ok {
		m.launchAtStartupEnabled = b
	}
	// `alwaysConnected` was both settings at once; installs that predate the
	// split inherit it for each until the user changes one.
	legacy, hasLegacy := field("alwaysConnected").(bool)
	if b, ok := field("lockdown").(bool); ok {
		m.lockdownEnabled = b
	} else if hasLegacy {
		m.lockdownEnabled = legacy
	}
	if b, ok := field("autoConnect").(bool); ok {
		m.autoConnectEnabled = b
	} else if hasLegacy {
		m.autoConnectEnabled = legacy
	}
	if b, ok := field("notifications").(bool); ok {
		m.notificationsEnabled = b
	}
	if b, ok := field("showInDock").(bool); ok {
		m.showInDockEnabled = b
	}
	if b, ok := field("iconMatchesAccent").(bool); ok {
		m.iconMatchesAccentEnabled = b
	}
	if accent := field("iconAccent"); isDockIconAccent(accent) {
		m.iconAccent = accent.(string)
	}
	m.panicWipeEnabled = field("panicWipe") == true
	// Last known good hub IP: the only way to reach the hub once a Lockdown
	// lock is engaged, since the lock permits that IP but blocks DNS and DoH.
	m.api.SetCachedHubIp(field("hubIp"))
	// Was a single object before every node's credentials were cached, so an
	// existing install still has one to migrate.
	m.api.SetCachedHubShadowsocks(field("hubShadowsocks"))
	m.api.SetCachedHubReality(field("hubReality"))
	m.api.SetCachedHubRoutes(field("hubRoutes"))
	m.api.SetCachedCdnEdges(field("cdnEdges"))
	// Edge relays, and the last node list the hub gave us. Both are what stands
	// between a blocked hub and a client with nowhere left to go.
	m.api.SetCachedFrontedEndpoints(field("frontedEndpoints"))
	// The replay guard travels with the switch: without the last accepted seq a
	// reinstall would accept a stale blob it has already moved past.
	m.api.SetDeadDropEnabled(field("deadDrop") != false)
	m.api.SetDeadDropState(field("deadDropSeq"), field("deadDropLastAttempt"))
	m.api.SetDeadDropReserveSeq(field("deadDropReserveSeq"))
	m.api.SetCachedServers(field("servers"))
	m.api.SetCachedSubscription(field("subscription"))
	if s, ok := field("lastServerId").(string); ok {
		m.lastServerID = &s
	}
	if s, ok := field("lastProfileId").(string); ok {
		m.setLastConnectedProfileID(&s)
	}
	if s, ok := field("lastEntryServerId").(string); ok {
		m.lastEntryServerID = &s
	}
	m.multihopPrefs = profile.NormalizeMultihopPrefs(plainMap(field("multihop")))
	m.provisionedProfiles = store.DropExpired(store.ParseProfileRecords(field("provisionedProfiles")), m.nowMs())
	if s, ok := field("locale").(string); ok {
		m.localePref = s
	}
	if field("trayHintShown") == true {
		m.trayHintShown = true
	}
}

// Lock down navigation, new windows, embeds, permissions, and TLS. The
// shell applies the guards; a page's request for a new window comes back as
// "window.open", which onHostEvent answers as setWindowOpenHandler did.
func (m *Main) installSecurityGuards() {
	m.host.InstallSecurityGuards()
}

func (m *Main) onWindowOpenRequest(url string) {
	if app.IsSafeExternalURL(url) {
		m.spawn(func() { _ = m.do(func(context.Context) error { return m.host.OpenExternal(url) }) })
	}
}

// hubProxy is the daemon's Shadowsocks or REALITY hub proxy as the API
// client asks for it. Called off the loop, by the client.
type hubProxy[C any] struct {
	m     *Main
	label string
	start func(ctx context.Context, creds C) (daemonclient.HubProxy, error)
	stop  func(ctx context.Context) (daemonclient.OkResponse, error)
}

func (p hubProxy[C]) Start(ctx context.Context, creds C) (*api.HubProxyEndpoint, error) {
	proxy, err := p.start(ctx, creds)
	if err != nil {
		text := sanitizeLog(err)
		p.m.post(func() { p.m.consoleWarn("Failed to start the "+p.label+" hub proxy:", text) })
		return nil, nil
	}
	return &api.HubProxyEndpoint{Port: proxy.Port, ProxyUsername: proxy.ProxyUsername, ProxyPassword: proxy.ProxyPassword}, nil
}

func (p hubProxy[C]) Stop(ctx context.Context) error {
	_, _ = p.stop(ctx) // best-effort
	return nil
}

// Wires pangeaApiClient's resolved/changed events to disk persistence and the
// renderer, and connects it to the daemon for post-quantum keys and the SS proxy.
// The client calls its hooks from its own goroutines; each lands on the loop.
func (m *Main) wirePangeaApiClient() {
	// Registered before the restore below so a first run with no settings file
	// still persists the hub IP once it is learned.
	m.api.OnHubIp(func(ip string) { m.post(func() { m.spawn(func() { m.persistHubIp(ip) }) }) })
	m.api.OnHubStatusChanged(func(status hub.HubStatus) {
		m.post(func() { m.send(bridge.ChHubStatusChanged, status) })
	})
	m.api.OnHubShadowsocksResolved(func(creds []hub.HubShadowsocksCreds) {
		m.post(func() { m.spawn(func() { m.persistHubShadowsocks(creds) }) })
	})
	m.api.OnHubRealityResolved(func(creds []hub.HubRealityCreds) {
		m.post(func() { m.spawn(func() { m.persistHubReality(creds) }) })
	})
	m.api.OnHubRoutesChanged(func(routes dhub.HubRoutes) {
		m.post(func() { m.spawn(func() { m.persistHubRoutes(routes) }) })
	})
	m.api.OnCdnEdgesChanged(func(edges map[string]api.CdnEdge) {
		m.post(func() { m.spawn(func() { m.persistSetting("cdnEdges", edges, "CDN edge addresses") }) })
	})
	m.api.OnFrontedEndpointsResolved(func(endpoints []string) {
		m.post(func() { m.spawn(func() { m.persistFrontedEndpoints(endpoints) }) })
	})
	m.api.OnDeadDropStateChanged(func(state api.DeadDropState) {
		m.post(func() { m.spawn(func() { m.persistDeadDropState(state) }) })
	})
	m.api.OnServersResolved(func(servers []*clientkit.OrderedJSObject) {
		m.post(func() { m.spawn(func() { m.persistServers(servers) }) })
	})
	m.api.OnSubscriptionResolved(func(cached *hub.CachedSubscription) {
		m.post(func() { m.spawn(func() { m.persistSubscription(cached) }) })
	})

	// Same split for post-quantum key material: the daemon holds it, the
	// client only carries public halves to and from the hub. Every hub request
	// is sealed with it, so launch-time requests wait for the daemon to start.
	m.api.SetPostQuantum(m.daemon)
	m.api.SetDaemonStarted(m.daemonStarted)

	// The daemon owns the proxy; the client only decides when to ask for it.
	m.api.SetShadowsocksHubProxy(hubProxy[hub.HubShadowsocksCreds]{
		m: m, label: "Shadowsocks",
		start: func(ctx context.Context, c hub.HubShadowsocksCreds) (daemonclient.HubProxy, error) {
			return m.daemon.StartSsProxy(ctx, daemonclient.SsProxyProfile{RemoteHost: c.RemoteHost, RemotePort: c.RemotePort, Method: c.Method, Password: c.Password})
		},
		stop: m.daemon.StopSsProxy,
	})
	m.api.SetRealityHubProxy(hubProxy[hub.HubRealityCreds]{
		m: m, label: "REALITY",
		start: func(ctx context.Context, c hub.HubRealityCreds) (daemonclient.HubProxy, error) {
			return m.daemon.StartRealityProxy(ctx, daemonclient.RealityProxyProfile{RemoteHost: c.RemoteHost, RemotePort: c.RemotePort,
				UUID: c.UUID, PublicKey: c.PublicKey, ShortID: c.ShortID, ServerName: c.ServerName})
		},
		stop: m.daemon.StopRealityProxy,
	})
}

// markDaemonStarted settles daemonStarted once launch has tried to start
// the daemon, whether or not it came up.
func (m *Main) markDaemonStarted() {
	m.daemonStartedOnce.Do(func() { close(m.daemonStarted) })
}

// macOS only. Hidden, the Dock icon and the Cmd+Tab entry go and PangeaVPN
// lives in the menu bar alone; the tray icon is there either way.
func (m *Main) setDockIconVisible(visible bool) {
	if m.platform != "darwin" || m.host.DockVisible() == visible {
		return
	}
	// Keep the popover open across the switch when the toggle was flipped in it.
	refocus := m.mainWindow && m.windowVisible()
	m.dockSwitching = true
	settle := func() {
		if refocus {
			m.host.FocusApp()
			if m.mainWindow {
				m.host.FocusWindow()
			}
		}
		m.setTimeout(func() { m.dockSwitching = false }, dockSwitchSettleMs)
	}
	if visible {
		m.host.SetDockVisible(true)
		// dock.show() settles once macOS has the icon up.
		m.spawn(func() {
			m.hop()
			m.applyDockIcon()
			settle()
		})
	} else {
		m.host.SetDockVisible(false)
		settle()
	}
}

// The accent icon while matching is on, otherwise the app bundle's own. The
// override lasts while the app runs; macOS shows the bundle icon once it quits.
func (m *Main) applyDockIcon() {
	if m.platform != "darwin" {
		return
	}
	var iconPath string
	var ok bool
	if m.iconMatchesAccentEnabled {
		iconPath, ok = m.d.Resources.DockIconPath(m.iconAccent)
	} else {
		iconPath, ok = m.d.Resources.MacAppIconPath()
	}
	if !ok || iconPath == "" {
		return
	}
	m.host.SetDockIcon(iconPath)
}

// Application menu item ids, for "app.menu" clicks.
const (
	appMenuHideWindow = "hideWindow"
	appMenuQuit       = "quit"
)

// Only macOS has a global menu bar; elsewhere this is a strip of chrome
// inside the window, which a tray popover has no use for.
func (m *Main) buildApplicationMenu() {
	if m.platform != "darwin" {
		m.host.SetApplicationMenu(nil)
		return
	}
	m.appMenuClicks = map[string]func(){
		appMenuHideWindow: func() {
			if !m.nativeDialogOpen {
				m.hideMainWindow(false)
			}
		},
		appMenuQuit: func() {
			m.isQuitting = true
			m.host.Quit()
		},
	}
	role := func(r string) host.MenuItem { return host.MenuItem{Role: r, Enabled: true} }
	sep := host.MenuItem{Separator: true, Enabled: true}
	m.host.SetApplicationMenu([]host.MenuItem{
		{Label: "PangeaVPN", Enabled: true, Submenu: []host.MenuItem{
			role("about"),
			sep,
			{ID: appMenuHideWindow, Label: m.mt("menu.hideWindow"), Accelerator: "CmdOrCtrl+H", Enabled: true},
			sep,
			{ID: appMenuQuit, Label: m.mt("menu.quit"), Accelerator: "CmdOrCtrl+Q", Enabled: true},
		}},
		{Label: m.mt("menu.edit"), Enabled: true, Submenu: []host.MenuItem{
			role("undo"), role("redo"), sep, role("cut"), role("copy"), role("paste"), role("selectAll"),
		}},
	})
}

// Ensures the daemon is running and, on first launch with no persisted lock
// state, re-engages Lockdown. Fire-and-forget: boot() does not await this.
func (m *Main) runDaemonStartupSequence() {
	err := func() error {
		err := m.do(func(ctx context.Context) error {
			return m.d.DaemonProcess.EnsureRunning(ctx, daemonproc.EnsureOptions{})
		})
		m.markDaemonStarted()
		if err != nil {
			return err
		}
		// The daemon outlives the app, so its transport memory has to be dropped
		// here rather than on quit, which a crash or force-kill never reaches.
		if _, err := await(m, func(ctx context.Context) (daemonclient.OkResponse, error) {
			return m.daemon.ClearTransportMemory(ctx)
		}); err != nil {
			m.consoleWarn("failed to clear transport memory on startup", sanitizeLog(err))
		}

		// Covers the case where no lock state was persisted yet; the daemon
		// re-applies persisted locks itself. No-ops if already up or engaged.
		if !m.lockdownEnabled {
			return nil
		}
		raw, err := await(m, func(ctx context.Context) (json.RawMessage, error) { return m.daemon.GetStatusJSON(ctx) })
		if err != nil {
			return err
		}
		status, err := parseJSON(raw)
		if err != nil {
			return err
		}
		if st := get(status, "state"); st != "CONNECTED" && st != "CONNECTING" {
			opts := daemonclient.EngageKillSwitchOptions{ProfileID: deref(m.lastConnectedProfileID), AllowLAN: m.allowLanEnabled}
			_, err := await(m, func(ctx context.Context) (daemonclient.OkResponse, error) {
				return m.daemon.EngageKillSwitch(ctx, opts)
			})
			return err
		}
		return nil
	}()
	if err != nil {
		m.consoleError("failed to ensure daemon / engage lockdown on startup", sanitizeLog(err))
		// Lockdown could not be confirmed engaged — surface it rather than let
		// the UI keep reporting the kill switch as active while traffic flows.
		if m.lockdownEnabled {
			m.trayStatusState = "ERROR"
			m.trayStatusDetail = "lockdown failed to engage"
			m.updateTrayMenu()
			m.send("lockdown:engage-failed", nil)
		}
	}
}

// ── Panic wipe ─────────────────────────────────────────────────

func (m *Main) buildPanicContext() store.PanicWipeContext {
	return store.PanicWipeContext{
		Platform:     m.platform,
		IsPackaged:   m.d.IsPackaged,
		AppPID:       float64(m.d.Pid),
		HomeDir:      m.d.Paths.Home,
		AppDataDir:   m.d.Paths.AppData,
		UserDataDir:  m.d.Paths.UserData,
		LogsDir:      m.d.Paths.Logs,
		UserStateDir: m.d.Paths.UserStateDir,
	}
}

func (m *Main) notifyPanic(phase store.PanicPhase) {
	if !m.host.NotificationsSupported() {
		return
	}
	key := "panicStart"
	switch phase {
	case store.PanicDone:
		key = "panicDone"
	case store.PanicError:
		key = "panicFailed"
	}
	// A failed toast must never block the wipe.
	m.notificationSeq++
	m.host.ShowNotification(host.Notification{
		ID:     itoa(m.notificationSeq),
		Title:  m.mt("notify." + key + "Title"),
		Body:   m.mt("notify." + key + "Body"),
		Silent: true,
	})
}

// Panic removal: disconnect, lower the kill switch, erase local state, and
// uninstall. Bound to a hardcoded global shortcut, inert until opted in. The
// wipe runs off the loop; its steps that touch main-process state post back.
func (m *Main) triggerPanicWipe() {
	if m.panicInProgress {
		return
	}
	m.panicInProgress = true
	m.isQuitting = true
	m.attempts.Cancel()
	ctx := m.buildPanicContext()
	onLoop := func(fn func()) {
		if m.d.Inline {
			fn()
			return
		}
		m.loop.Call(fn)
	}
	actions := store.PanicWipeActions{
		LowerLock: func() error {
			bg := context.Background()
			if _, err := m.daemon.Disconnect(bg, daemonclient.DisconnectOptions{KeepKillSwitch: false, Reason: "panic-wipe"}); err != nil {
				text := sanitizeLog(err)
				onLoop(func() { m.consoleWarn("panic wipe: disconnect failed", text) })
			}
			if _, err := m.daemon.ClearKillSwitch(bg); err != nil {
				text := sanitizeLog(err)
				onLoop(func() { m.consoleWarn("panic wipe: clear kill switch failed", text) })
			}
			return nil
		},
		RequestDaemonUninstall: func(appPID float64) error {
			_, err := m.daemon.SelfUninstall(context.Background(), appPID)
			return err
		},
		StopDaemonProcess: func() error { m.d.DaemonProcess.Stop(); return nil },
		RemoveLoginItem:   func() error { return m.d.LoginItem.SetEnabled(false) },
		RemovePath:        func(target string) error { return m.files.RemoveAll(target) },
		SpawnDetached: func(file string, args []string) error {
			if m.d.SpawnDetached == nil {
				return nil
			}
			return m.d.SpawnDetached(file, args)
		},
		Notify: func(phase store.PanicPhase) error {
			onLoop(func() { m.notifyPanic(phase) })
			return nil
		},
		Quit: func() error {
			onLoop(func() { m.setTimeout(func() { m.host.Quit() }, panicQuitDelayMs) })
			return nil
		},
		Logf: func(message string) error {
			onLoop(func() { m.consoleWarn(message) })
			return nil
		},
	}
	_ = m.do(func(context.Context) error { return m.d.PanicWipe(ctx, actions) })
}

// Registers the shortcut only while the setting is on; a second press within the
// window wipes, so a single stray chord never does. False if the chord could not be taken.
func (m *Main) applyPanicShortcut() bool {
	if !m.panicWipeEnabled {
		if m.host.IsShortcutRegistered(store.PanicWipeAccelerator) {
			m.host.UnregisterShortcut(store.PanicWipeAccelerator)
		}
		return true
	}
	if m.host.IsShortcutRegistered(store.PanicWipeAccelerator) {
		return true
	}
	ok := m.host.RegisterShortcut(store.PanicWipeAccelerator)
	if !ok {
		m.consoleWarn("could not register panic shortcut " + store.PanicWipeAccelerator)
	}
	return ok
}

// onPanicShortcut is the callback globalShortcut.register was given.
func (m *Main) onPanicShortcut() {
	now := m.nowMs()
	if now-m.panicLastPressMs <= store.PanicDoublePressWindowMS {
		m.panicLastPressMs = 0
		m.spawn(m.triggerPanicWipe)
		return
	}
	m.panicLastPressMs = now
}

// ── boot and app events ────────────────────────────────────────

// boot is main.ts's boot(), from app.whenReady() on. Run it as a task.
func (m *Main) boot() {
	// app.whenReady(): the shell is up.
	m.hop()

	// A packaged app's stdout goes nowhere, so tee it to a file support can ask for.
	if m.d.InstallLogSink != nil {
		m.d.InstallLogSink(m.d.Paths.Logs)
	}

	// Toasts are attributed to the AUMID's Start Menu shortcut, which only an
	// install has — an unpackaged run must claim electron.exe, not the shipped id.
	if m.d.IsPackaged {
		m.host.SetAppUserModelID("com.pangea.pangeavpn")
	} else {
		m.host.SetAppUserModelID(m.d.ExecPath)
	}

	m.installSecurityGuards()

	m.wirePangeaApiClient()

	// Restore persisted settings
	if raw, err := m.readStateFile("settings.json"); err == nil {
		if settings, err := parseJSON(raw); err == nil && settings != nil {
			m.applyPersistedSettings(settings)
		}
	}

	// Before any window exists. Without LSUIElement the icon still shows while
	// the app launches, which keeps the Dock-on default free of any flicker.
	m.setDockIconVisible(m.showInDockEnabled)
	m.applyDockIcon()

	// Resolve the display locale for the tray/menu (built below). The language
	// is fixed for this run; changing it applies on the next launch.
	m.locale = i18n.ResolveMainLocale(m.localePref, m.host.Locale())

	// Reconcile OS login-item state with our persisted preference (handles reinstalls).
	if err := m.applyLoginItem(); err != nil {
		m.consoleWarn("Failed to reconcile login item:", err)
	}

	if savedKey, ok := mustAwait(m, m.auth.LoadLicenseKey); ok && savedKey != "" {
		m.api.SetLicenseKey(savedKey)
		// A browser sign-in can't derive the device-names wrap key; restore the one it was handed.
		if app.IsAppToken(&savedKey) {
			key, _ := mustAwait(m, m.auth.LoadNamesWrapKey)
			m.api.SetNamesWrapKey(key)
		}
	}

	// Restore persistent identity keypair (if exists from previous sign-in)
	if identityKeys, ok := mustAwait(m, m.auth.LoadIdentityKeyPair); ok {
		m.api.SetIdentityPubkey(identityKeys.PublicKey)
	}

	// Off the startup path: the window must not wait on a hub that may be blocked.
	m.refreshSubscriptionCache("launch")

	m.buildApplicationMenu()

	m.registerIpcHandlers()
	m.createWindow()
	// A resolver, not a snapshot, so this stays correct across window recreates.
	if m.d.Updater != nil {
		m.d.Updater.Setup(
			func() bool {
				m.shared.Lock()
				defer m.shared.Unlock()
				return m.shared.mainWindow
			},
			m.api.HubPathReady,
			func(ctx context.Context, timeoutMs float64) (int, any, error) {
				status, body, err := m.api.AnonymousRequest(ctx, "GET", latestReleaseRoute(m.d.Version), nil, timeoutMs)
				return status, body, err
			},
			m.daemon.InstallUpdate,
		)
	}
	m.createTray()
	m.applyPanicShortcut()
	m.watchDisplayChanges()
	if !m.hiddenLaunch {
		m.showMainWindow()
	}
	m.spawn(m.runDaemonStartupSequence)

	m.d.Network.Start()
	m.d.Network.OnChange(func() {
		m.post(func() {
			m.spawn(func() {
				if err := m.recoverFromNetworkChange(); err != nil {
					m.consoleWarn("network recovery failed:", sanitizeLog(err))
				}
			})
		})
	})
}

// onWindowAllClosed is app.on("window-all-closed").
func (m *Main) onWindowAllClosed() {
	if m.platform != "darwin" {
		m.host.Quit()
	}
}

// onBeforeQuit is app.on("before-quit"). Synchronous and never cancelled:
// macOS asks the app to quit before a restart or shutdown, and preventDefault()
// here answers no, so macOS reports that PangeaVPN interrupted the restart.
func (m *Main) onBeforeQuit() {
	m.isQuitting = true
	m.stopTrayStatusPolling()
	if m.tray {
		m.host.DestroyTray()
	}
	m.tray = false
	m.trayDefaultImage = ""
	m.trayConnectedImage = ""

	// Quitting the app is not Disconnect: the daemon keeps the session and its
	// lock, and a spawned dev daemon leaves both for its next start to resume.
	m.d.DaemonProcess.Stop()
}

// onHostEvent routes what the OS did to the handlers main.ts registered.
// Loop only.
func (m *Main) onHostEvent(ev host.Event) {
	str := func(key string) string {
		s, _ := ev.Data[key].(string)
		return s
	}
	switch ev.Kind {
	case host.EventTrayClick:
		if m.tray {
			m.toggleMainWindowVisibility()
		}
	case host.EventTrayMenu:
		if fn := m.trayMenuClicks[str("id")]; fn != nil && m.tray {
			fn()
		}
	case host.EventAppMenu:
		if fn := m.appMenuClicks[str("id")]; fn != nil {
			fn()
		}
	case host.EventNotificationClick:
		if fn := m.notificationClicks[str("id")]; fn != nil {
			fn()
		}
	case host.EventShortcut:
		if str("accelerator") == store.PanicWipeAccelerator && m.panicWipeEnabled {
			m.onPanicShortcut()
		}
	case host.EventDisplaysChanged:
		if m.watchingDisplays {
			m.reanchor()
		}
	case host.EventSecondInstance, host.EventActivate:
		m.showMainWindow()
	case host.EventBeforeQuit:
		m.onBeforeQuit()
	case host.EventWindowOpen:
		m.onWindowOpenRequest(str("url"))
	case host.EventWindowClose, host.EventWindowBlur, host.EventWindowKey, host.EventWindowMove,
		host.EventWindowShow, host.EventWindowHide, host.EventWindowFocus:
		m.onWindowEvent(ev)
	}
}

// Start is the module's top level: the darwin keychain switch is Electron's
// own, the single-instance lock the shell's (a second launch arrives as
// "app.secondInstance"), so what is left is subscribing to the OS's events
// and boot(). The loop must be running (or driven, in a test).
func (m *Main) Start() {
	if m.d.OnHostEvent != nil {
		m.d.OnHostEvent(func(ev host.Event) { m.post(func() { m.onHostEvent(ev) }) })
	}
	m.post(func() { m.spawn(m.boot) })
}

// latestReleaseRoute is latestReleaseRoute(LATEST_ROUTE, app.getVersion()).
func latestReleaseRoute(version string) string {
	return app.LatestReleaseRoute(update.LatestRoute, version)
}
