package mainproc

import (
	"context"
	"encoding/json"
	"math"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/app"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/host"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/loop"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/view"
)

// Tray menu item ids: the shell sends them back in "tray.menu" events.
const (
	TrayItemStatus     = "status"
	TrayItemDetail     = "detail"
	TrayItemConnect    = "connect"
	TrayItemDisconnect = "disconnect"
	TrayItemWindow     = "window"
	TrayItemQuit       = "quit"
)

// Auto-connect needs the tray app on boot to reconnect; Lockdown needs it so the
// user has a way to connect (or lift the lock) on a machine that boots blocked.
func (m *Main) applyLoginItem() error {
	enabled := m.launchAtStartupEnabled || m.lockdownEnabled || m.autoConnectEnabled
	return m.do(func(context.Context) error { return m.d.LoginItem.SetEnabled(enabled) })
}

func (m *Main) getTrayBounds() *view.AnchorRect {
	if !m.tray {
		return nil
	}
	b := m.host.TrayBounds()
	return &view.AnchorRect{X: float64(b.X), Y: float64(b.Y), Width: float64(b.Width), Height: float64(b.Height)}
}

func anchorDisplay(d host.Display) view.AnchorDisplay {
	r := func(x host.Rect) view.AnchorRect {
		return view.AnchorRect{X: float64(x.X), Y: float64(x.Y), Width: float64(x.Width), Height: float64(x.Height)}
	}
	return view.AnchorDisplay{Bounds: r(d.Bounds), WorkArea: r(d.WorkArea)}
}

func (m *Main) getTaskbarPosition() host.Point {
	c := m.host.CursorScreenPoint()
	cursor := &view.AnchorPoint{X: float64(c.X), Y: float64(c.Y)}
	all := m.host.AllDisplays()
	displays := make([]view.AnchorDisplay, len(all))
	for i, d := range all {
		displays[i] = anchorDisplay(d)
	}
	primary := anchorDisplay(m.host.PrimaryDisplay())
	p := view.AnchorPosition(view.AnchorInput{
		Displays:   displays,
		Primary:    primary,
		Cursor:     cursor,
		TrayBounds: m.getTrayBounds(),
		Size:       view.AnchorSize{Width: setWidth, Height: setHeight},
		Platform:   m.platform,
	})
	return host.Point{X: int(p.X), Y: int(p.Y)}
}

func (m *Main) clearAnchorTimers() {
	for _, timer := range m.anchorTimers {
		m.clearTimer(timer)
	}
	m.anchorTimers = nil
}

func (m *Main) applyAnchor() {
	if !m.mainWindow || !m.host.WindowState().Exists {
		return
	}
	pos := m.getTaskbarPosition()
	m.host.SetWindowPosition(pos.X, pos.Y)
}

func (m *Main) windowVisible() bool {
	return m.mainWindow && m.host.WindowState().Visible
}

func (m *Main) keepAnchored() {
	if m.platform != "linux" || !m.anchoredWindow {
		return
	}
	m.clearAnchorTimers()
	m.anchorFixupsLeft = anchorFixupBudget
	for _, delay := range anchorReassertDelaysMs {
		m.anchorTimers = append(m.anchorTimers, m.setTimeout(func() {
			if m.windowVisible() && !m.hiding {
				m.applyAnchor()
			}
		}, delay))
	}
}

// watchDisplayChanges: the shell reports display-added, -removed and
// -metrics-changed as one "screen.changed" event.
func (m *Main) watchDisplayChanges() {
	if !m.anchoredWindow {
		return
	}
	m.watchingDisplays = true
}

func (m *Main) reanchor() {
	if m.windowVisible() && !m.hiding {
		m.applyAnchor()
		m.keepAnchored()
	}
}

func (m *Main) createWindow() {
	// Without an anchor the window is on its own in the window list, so it needs a
	// frame to move and close by, a taskbar entry, and an icon to be known by.
	var windowIconPath string
	if m.anchoredWindow {
		windowIconPath, _ = m.d.Resources.WindowsAppIconPath()
	} else {
		windowIconPath, _ = m.d.Resources.TrayIconPath()
	}
	opts := host.WindowOptions{
		Width:          setWidth,
		Height:         setHeight,
		Frame:          !m.anchoredWindow,
		UseContentSize: !m.anchoredWindow,
		Resizable:      false,
		SkipTaskbar:    m.anchoredWindow,
		AlwaysOnTop:    m.anchoredWindow,
		// An NSPanel can join another app's fullscreen Space; a plain window can't,
		// so opening the popover from there used to throw the user back to the desktop.
		Panel:    m.macPopover,
		IconPath: windowIconPath,
	}
	if m.anchoredWindow {
		pos := m.getTaskbarPosition()
		opts.X, opts.Y = &pos.X, &pos.Y
	} else {
		opts.Center = true
	}
	m.host.CreateWindow(opts)
	m.setMainWindow(true)

	if m.macPopover {
		// Show on whichever Space is current, fullscreen ones included.
		m.host.SetVisibleOnAllWorkspaces(true)
	}
	// loadFile, and the renderer's console and crash hooks, are the shell's:
	// it draws the presenter (desktopcore/ui), which logs through the core.
}

// onWindowEvent is the handlers createWindow put on mainWindow.
func (m *Main) onWindowEvent(ev host.Event) {
	if !m.mainWindow {
		return
	}
	switch ev.Kind {
	case host.EventWindowClose:
		if m.isQuitting || !m.tray {
			// Not prevented: the window closes, then the app has none.
			m.host.DestroyWindow()
			m.onWindowClosed()
			m.onWindowAllClosed()
			return
		}
		m.hideMainWindow(false)
	case host.EventWindowBlur:
		m.onWindowBlur()
	case host.EventWindowKey:
		m.onBeforeInputEvent(ev.Data)
	case host.EventWindowMove:
		m.onWindowMove()
	case host.EventWindowShow, host.EventWindowHide:
		m.updateTrayMenu()
	}
}

func (m *Main) onWindowClosed() {
	m.setMainWindow(false)
	m.updateTrayMenu()
}

func (m *Main) onWindowBlur() {
	if m.isQuitting || m.daemonRecoveryInProg || m.nativeDialogOpen || m.dockSwitching || !m.anchoredWindow {
		return
	}
	// Wait for any show animation to finish, then hide.
	checkAndHide := func() {
		if !m.isQuitting && !m.nativeDialogOpen && !m.dockSwitching && m.windowVisible() && !m.hiding {
			m.hideMainWindow(false)
		}
	}
	if m.showing {
		// Poll until show animation is done.
		var poll int
		poll = m.setInterval(func() {
			if !m.showing {
				m.clearTimer(poll)
				checkAndHide()
			}
		}, blurPollMs)
		// Safety: if the show animation never finishes, hide anyway.
		m.setTimeout(func() {
			m.clearTimer(poll)
			checkAndHide()
		}, blurSafetyMs)
	} else {
		m.setTimeout(checkAndHide, blurPollMs)
	}
}

func (m *Main) onBeforeInputEvent(data map[string]any) {
	if m.platform == "darwin" {
		return
	}
	if t, ok := data["type"].(string); ok && t != "keyDown" {
		return
	}
	flag := func(k string) bool { b, _ := data[k].(bool); return b }
	if !flag("control") || flag("shift") || flag("alt") || flag("meta") {
		return
	}
	key, _ := data["key"].(string)
	switch clientkit.JSToLowerCase(key) {
	case "q":
		m.isQuitting = true
		m.host.Quit()
	case "h":
		m.hideMainWindow(false)
	}
}

// A WM that drops the window elsewhere gets one correction per move, capped so
// a tiling WM can't turn this into a fight.
func (m *Main) onWindowMove() {
	if m.platform != "linux" || !m.anchoredWindow || m.hiding || m.anchorFixupsLeft <= 0 {
		return
	}
	if !m.windowVisible() {
		return
	}
	p := m.host.WindowPosition()
	want := m.getTaskbarPosition()
	if view.SamePoint(view.AnchorPoint{X: float64(p.X), Y: float64(p.Y)},
		view.AnchorPoint{X: float64(want.X), Y: float64(want.Y)}, view.DefaultSamePointTolerance) {
		return
	}
	m.anchorFixupsLeft--
	m.applyAnchor()
}

func (m *Main) showMainWindow() {
	if !m.mainWindow {
		m.createWindow()
		// createWindow leaves the window hidden (show:false); finish the job.
		m.showMainWindow()
		return
	}
	if m.showing {
		return
	}
	m.hiding = false
	m.showing = true

	var pos *host.Point
	if m.anchoredWindow {
		p := m.getTaskbarPosition()
		pos = &p
	}
	useSlide := m.anchoredWindow && m.platform != "linux"
	slideOffset := 20
	if m.platform == "darwin" {
		slideOffset = -20
	}
	startY := 0
	if pos != nil {
		startY = pos.Y
		if useSlide {
			startY = pos.Y + slideOffset
		}
	}

	m.host.SetWindowOpacity(0)
	if pos != nil {
		m.host.SetWindowBounds(host.Rect{X: pos.X, Y: startY, Width: setWidth, Height: setHeight})
	}

	if m.host.WindowState().Minimized {
		m.host.RestoreWindow()
	}
	if !m.host.WindowState().Visible {
		m.host.ShowWindow()
	}
	m.host.FocusWindow()
	m.keepAnchored()

	interval := float64(showDurationMs) / showSteps
	step := 0
	var timer int
	timer = m.setInterval(func() {
		step++
		t := float64(step) / showSteps
		ease := 1 - math.Pow(1-t, 3)
		if m.mainWindow {
			m.host.SetWindowOpacity(ease)
		}
		if useSlide && pos != nil && m.mainWindow {
			y := int(clientkit.JSRound(float64(startY) + float64(pos.Y-startY)*ease))
			m.host.SetWindowBounds(host.Rect{X: pos.X, Y: y, Width: setWidth, Height: setHeight})
		}
		if step >= showSteps {
			m.clearTimer(timer)
			if m.mainWindow {
				m.host.SetWindowOpacity(1)
			}
			if pos != nil && m.mainWindow {
				m.host.SetWindowBounds(host.Rect{X: pos.X, Y: pos.Y, Width: setWidth, Height: setHeight})
			}
			m.showing = false
		}
	}, interval)

	m.updateTrayMenu()
}

func (m *Main) hideMainWindow(fromTrayClick bool) {
	if !m.mainWindow || !m.host.WindowState().Visible || m.hiding {
		return
	}
	m.hiding = true
	m.showing = false

	start := m.host.WindowPosition()
	useSlide := m.anchoredWindow && m.platform != "linux"
	slideOffset := 20
	if m.platform == "darwin" {
		slideOffset = -20
	}
	endY := start.Y + slideOffset
	interval := float64(hideDurationMs) / hideSteps
	step := 0
	var timer int
	timer = m.setInterval(func() {
		step++
		t := float64(step) / hideSteps
		ease := t * t
		if m.mainWindow {
			m.host.SetWindowOpacity(1 - ease)
		}
		if useSlide && m.mainWindow {
			y := int(clientkit.JSRound(float64(start.Y) + float64(endY-start.Y)*ease))
			m.host.SetWindowBounds(host.Rect{X: start.X, Y: y, Width: setWidth, Height: setHeight})
		}
		if step >= hideSteps {
			m.clearTimer(timer)
			if m.mainWindow {
				m.host.HideWindow()
				m.host.SetWindowOpacity(1)
			}
			m.clearAnchorTimers()
			m.hiding = false
			m.updateTrayMenu()
			m.spawn(func() { m.maybeShowTrayHint(fromTrayClick) })
		}
	}, interval)
}

// The window has no taskbar entry, so a first-time user reads this first
// vanish as a quit. Tell them where it went, once per install.
func (m *Main) maybeShowTrayHint(fromTrayClick bool) {
	conditions := view.TrayHintConditions{
		AlreadyShown:  m.trayHintShown,
		FromTrayClick: fromTrayClick,
		Supported:     m.host.NotificationsSupported(),
	}
	if !view.ShouldShowTrayHint(conditions) {
		return
	}
	// Set before the async write so a second hide mid-write can't double-fire.
	m.trayHintShown = true

	iconPath := ""
	if m.platform != "darwin" {
		iconPath, _ = m.d.Resources.TrayIconPath()
	}
	m.showNotification(host.Notification{
		Title:    m.mt("notify.trayTitle"),
		Body:     m.mt(view.TrayHintBodyKey(m.platform)),
		IconPath: iconPath,
	}, m.showMainWindow)

	m.awaitSettings(m.updateSettings(func(settings *clientkit.OrderedJSObject) {
		settings.Set("trayHintShown", true)
	}, "tray hint flag"))
}

// showNotification is `new Notification(...)`, `.on("click")`, `.show()`.
func (m *Main) showNotification(n host.Notification, onClick func()) {
	m.notificationSeq++
	n.ID = itoa(m.notificationSeq)
	if onClick != nil {
		m.notificationClicks[n.ID] = onClick
	}
	m.host.ShowNotification(n)
}

func (m *Main) toggleMainWindowVisibility() {
	if m.nativeDialogOpen {
		if m.mainWindow {
			m.host.FocusWindow()
		}
		return
	}
	if !m.mainWindow || !m.host.WindowState().Visible {
		m.showMainWindow()
		return
	}
	if !m.anchoredWindow && !m.host.WindowState().Focused {
		m.host.ShowWindow()
		m.host.FocusWindow()
		return
	}
	m.hideMainWindow(true)
}

func (m *Main) createTray() {
	if m.tray || (m.platform != "win32" && m.platform != "darwin" && m.platform != "linux") {
		return
	}

	trayIconPath, ok := m.d.Resources.TrayIconPath()
	if !ok {
		m.consoleWarn("tray icon not found; skipping tray setup")
		return
	}

	// nativeImage.createFromPath: the shell loads the file (as a template
	// image when its name says so on macOS, at 18pt; 22px tall on Linux).
	m.trayDefaultImage = trayIconPath
	connectedIconPath, ok := m.d.Resources.ConnectedTrayIconPath()
	if ok {
		m.trayConnectedImage = connectedIconPath
	}

	m.host.CreateTray(m.trayDefaultImage, "")
	m.tray = true
	m.host.SetTrayToolTip("PangeaVPN")

	// On macOS: left-click opens the window directly (no context menu).
	// On Windows/Linux: left-click also toggles the window (tray.click).

	m.startTrayStatusPolling()
	m.updateTrayMenu()
}

func (m *Main) updateTrayImage() {
	if !m.tray || m.trayDefaultImage == "" {
		return
	}
	if m.trayStatusState == "CONNECTED" && m.trayConnectedImage != "" {
		m.host.SetTrayImage(m.trayConnectedImage)
		return
	}
	m.host.SetTrayImage(m.trayDefaultImage)
}

func (m *Main) updateTrayMenu() {
	if !m.tray {
		return
	}

	m.updateTrayImage()

	stateLabel := m.mtState(m.trayStatusState)
	m.host.SetTrayToolTip("PangeaVPN (" + stateLabel + ")")

	// On macOS, don't set a context menu — clicking the icon opens the window directly.
	if m.platform == "darwin" {
		return
	}

	// While the kill switch holds traffic, the raw daemon detail can't tell the
	// user why their internet is down or that Disconnect is the way out.
	killSwitchHolding := m.trayStatusState == "ERROR" && m.trayStatusKillSwitch
	detailLabel := clientkit.JSTrim(m.trayStatusDetail)
	if killSwitchHolding {
		detailLabel = m.mt("tray.blocked")
	} else if detailLabel == "" {
		detailLabel = "-"
	}
	canConnect := !m.trayActionInProgress && (m.trayStatusState == "DISCONNECTED" || m.trayStatusState == "ERROR")
	canDisconnect := !m.trayActionInProgress &&
		(m.trayStatusState == "CONNECTED" || m.trayStatusState == "CONNECTING" || killSwitchHolding ||
			(m.trayStatusState == "ERROR" && m.trayStatusKillSwitchUnset))
	windowVisible := m.windowVisible()
	windowLabel := m.mt("tray.show")
	if windowVisible {
		windowLabel = m.mt("tray.hide")
	}
	m.trayMenuClicks = map[string]func(){
		TrayItemConnect:    func() { m.spawn(m.connectFromTray) },
		TrayItemDisconnect: func() { m.spawn(m.disconnectFromTray) },
		TrayItemWindow: func() {
			if windowVisible {
				if m.nativeDialogOpen {
					if m.mainWindow {
						m.host.FocusWindow()
					}
					return
				}
				m.hideMainWindow(false)
				return
			}
			m.showMainWindow()
		},
		TrayItemQuit: func() {
			m.isQuitting = true
			m.host.Quit()
		},
	}
	separator := host.MenuItem{Separator: true, Enabled: true}
	m.host.SetTrayMenu([]host.MenuItem{
		{ID: TrayItemStatus, Label: m.mt("tray.status", "state", stateLabel), Enabled: false},
		{ID: TrayItemDetail, Label: m.mt("tray.detail", "detail", detailLabel), Enabled: false},
		separator,
		{ID: TrayItemConnect, Label: m.mt("tray.connect"), Enabled: canConnect},
		{ID: TrayItemDisconnect, Label: m.mt("tray.disconnect"), Enabled: canDisconnect},
		separator,
		{ID: TrayItemWindow, Label: windowLabel, Enabled: true},
		separator,
		{ID: TrayItemQuit, Label: m.mt("tray.quit"), Enabled: true},
	})
}

func (m *Main) startTrayStatusPolling() {
	if m.trayStatusTimer != 0 {
		return
	}
	m.spawn(func() { m.refreshTrayStatus() })
	m.trayStatusTimer = m.setInterval(func() {
		m.spawn(func() { m.refreshTrayStatus() })
	}, trayStatusPollMs)
}

func (m *Main) stopTrayStatusPolling() {
	if m.trayStatusTimer == 0 {
		return
	}
	m.clearTimer(m.trayStatusTimer)
	m.trayStatusTimer = 0
}

// One notification per transition, decided by the pure table in
// statusNotifications; silent so a status flap never dings the user.
func (m *Main) maybeNotifyStatusChange() {
	next := app.StatusSnapshot{
		State:            m.trayStatusState,
		Reconnecting:     m.trayStatusReconnecting,
		KillSwitchActive: m.trayStatusKillSwitch,
	}
	prev := m.lastNotifiedStatus
	m.lastNotifiedStatus = &next
	if !m.notificationsEnabled || !m.host.NotificationsSupported() {
		return
	}
	// The status is already on screen when the window is open, so don't also toast it.
	if m.mainWindow {
		st := m.host.WindowState()
		if st.Visible && !m.host.WindowState().Minimized {
			return
		}
	}
	kind := app.StatusNotificationKindFor(prev, next)
	if kind == app.NotifyNone {
		return
	}
	iconPath := ""
	if m.platform != "darwin" {
		iconPath, _ = m.d.Resources.TrayIconPath()
	}
	m.showNotification(host.Notification{
		Title: m.mt("notify." + string(kind) + "Title"),
		Body:  m.mt("notify." + string(kind) + "Body"),
		// Blocked internet is the one status worth a ding.
		Silent:   kind != app.NotifyBlocking,
		IconPath: iconPath,
	}, m.showMainWindow)
}

// refreshTrayStatus returns the in-flight refresh's promise: concurrent
// callers share one fetch.
func (m *Main) refreshTrayStatus() {
	_, _ = m.awaitPromise(m.refreshTrayStatusPromise())
}

func (m *Main) refreshTrayStatusPromise() *loop.Promise {
	if m.trayStatusRefresh != nil {
		return m.trayStatusRefresh
	}
	run := m.async(func() (any, error) {
		func() {
			defer func() {
				m.maybeNotifyStatusChange()
				m.updateTrayMenu()
			}()
			raw, err := withDaemonRestartOnUnavailable(m, func(ctx context.Context) (json.RawMessage, error) {
				return m.daemon.GetStatusJSON(ctx)
			}, "tray status", retryOptions{allowRestart: boolPtr(false)})
			var status any
			if err == nil {
				status, err = parseJSON(raw)
			}
			if err != nil {
				m.trayStatusState = "ERROR"
				m.trayStatusDetail = "daemon unavailable"
				m.trayStatusReconnecting = false
				return
			}
			m.trayStatusState = clientkit.JSString(get(status, "state"))
			m.trayStatusDetail = jsStringOr(get(status, "detail"))
			m.trayStatusReconnecting = clientkit.JSTruthy(get(status, "reconnecting"))
			m.trayStatusOffline = clientkit.JSTruthy(get(status, "offline"))
			m.trayStatusKillSwitch = get(status, "killSwitchActive") == true
			m.trayStatusKillSwitchUnset = get(status, "killSwitchActive") == clientkit.Undefined
			if clientkit.JSTruthy(get(status, "transportsExhausted")) {
				m.spawn(m.rotateAwayFromBlockedServer)
			}
		}()
		return nil, nil
	})
	// run.finally(() => { trayStatusRefreshPromise = null })
	chained := m.loop.NewPromise()
	run.Then(func(v any, err error) {
		m.trayStatusRefresh = nil
		if err != nil {
			chained.Reject(err)
		} else {
			chained.Resolve(v)
		}
	})
	m.trayStatusRefresh = chained
	return chained
}

// jsStringOr is a daemon string field, "" when it is not one.
func jsStringOr(v any) string {
	s, _ := v.(string)
	return s
}

func boolPtr(b bool) *bool { return &b }
