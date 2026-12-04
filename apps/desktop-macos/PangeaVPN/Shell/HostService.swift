import AppKit
import UniformTypeIdentifiers
import UserNotifications

/// Carries out desktopcore/host's calls on macOS: what Electron's
/// BrowserWindow, Tray, Notification, globalShortcut, dialog, shell, screen,
/// app and app.dock did for main.ts. Calls arrive as "host.call" core events;
/// those with an id are answered with "host.reply". What macOS does on its
/// own (status item clicks, key/resign, hot keys, sleep and wake, display
/// changes) goes back as "host.event".
///
/// Coordinates cross in Electron's DIPs: points from the primary display's
/// top-left corner (ScreenGeometry).
final class HostService: NSObject, NSWindowDelegate, UNUserNotificationCenterDelegate {
    private let core: PangeaCore
    /// Builds the window's content (the presenter's views) when main.ts creates it.
    private let makeContent: () -> NSView
    /// Told when the window is (re)created, so the shell can follow it.
    var onWindow: ((NSWindow) -> Void)?

    private(set) var window: NSWindow?
    private var statusItem: NSStatusItem?
    private var trayMenu: [[String: Any]] = []
    private var notificationsReady = false
    private var observers: [NSObjectProtocol] = []
    private var keyMonitor: Any?
    /// Set once main.ts asked to quit, so closing is no longer vetoed.
    private(set) var quitting = false
    private(set) var createWindowCalled = false

    init(core: PangeaCore, makeContent: @escaping () -> NSView) {
        self.core = core
        self.makeContent = makeContent
        super.init()
        core.onEvent { [weak self] event in
            guard event.type == "host.call", let call = event.data as? [String: Any] else { return }
            // Served while quitting too, when DispatchQueue.main is not.
            MainLoop.async {
                self?.handle(call)
            }
        }
        HotKeys.shared.onFire = { [weak self] accel in
            self?.send("shortcut", ["accelerator": accel])
        }
        watchSystem()
        if Bundle.main.bundleIdentifier != nil {
            // Set early, so a click on a notification from an earlier run
            // that launches the app still reaches main.ts.
            UNUserNotificationCenter.current().delegate = self
            notificationsReady = true
        }
        keyMonitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [weak self] e in
            self?.reportKey(e)
            return e
        }
    }

    // MARK: dispatch

    private func handle(_ call: [String: Any]) {
        let id = JSON.int64(call["id"]) ?? 0
        let method = JSON.string(call["method"]) ?? ""
        let args = JSON.array(call["args"])
        run(method, args) { [weak self] result, error in
            if let error {
                ShellLog.write("host: \(method) failed: \(error)")
            }
            guard let self, id != 0 else { return }
            var reply: [String: Any] = ["id": id]
            if let error {
                reply["error"] = error
            } else if let result {
                reply["result"] = result
            }
            self.core.callAsync("host.reply", reply)
        }
    }

    /// Runs one host call on the main thread; `done` gets (result, error).
    func run(_ method: String, _ args: [Any], done: @escaping (Any?, String?) -> Void) {
        func arg(_ i: Int) -> Any? { i < args.count ? args[i] : nil }
        func str(_ i: Int) -> String { JSON.string(arg(i)) ?? "" }
        switch method {
        case "createWindow":
            createWindow(WindowSpec(json: JSON.object(arg(0)) ?? [:]))
            done(nil, nil)
        case "setWindowBounds":
            setBounds(JSON.object(arg(0)) ?? [:])
            done(nil, nil)
        case "setWindowPosition":
            setPosition(x: JSON.double(arg(0)) ?? 0, y: JSON.double(arg(1)) ?? 0)
            done(nil, nil)
        case "windowPosition":
            done(windowPosition(), nil)
        case "setWindowOpacity":
            window?.alphaValue = CGFloat(max(0, min(1, JSON.double(arg(0)) ?? 1)))
            done(nil, nil)
        case "showWindow":
            showWindow()
            done(nil, nil)
        case "hideWindow":
            hideWindow()
            done(nil, nil)
        case "focusWindow":
            focusWindow()
            done(nil, nil)
        case "restoreWindow":
            if window?.isMiniaturized == true {
                window?.deminiaturize(nil)
            }
            done(nil, nil)
        case "windowState":
            done(windowState(), nil)
        case "setVisibleOnAllWorkspaces":
            setVisibleOnAllWorkspaces(JSON.bool(arg(0)) ?? false)
            done(nil, nil)
        case "cursorScreenPoint":
            done(ScreenGeometry.electronPoint(NSEvent.mouseLocation), nil)
        case "primaryDisplay":
            if let s = NSScreen.screens.first {
                done(ScreenGeometry.display(s), nil)
            } else {
                done(nil, "no display")
            }
        case "allDisplays":
            done(NSScreen.screens.map { ScreenGeometry.display($0) }, nil)
        case "createTray":
            createTray(iconPath: str(0), toolTip: str(1), done: done)
        case "setTrayImage":
            if let error = setTrayImage(str(0)) {
                done(nil, error)
            } else {
                done(nil, nil)
            }
        case "setTrayToolTip":
            statusItem?.button?.toolTip = str(0)
            done(nil, nil)
        case "setTrayMenu":
            trayMenu = JSON.array(arg(0)).compactMap { $0 as? [String: Any] }
            done(nil, nil)
        case "trayBounds":
            done(trayBounds(), nil)
        case "destroyTray":
            destroyTray()
            done(nil, nil)
        case "notificationsSupported":
            done(true, nil)
        case "showNotification":
            showNotification(JSON.object(arg(0)) ?? [:])
            done(nil, nil)
        case "registerShortcut":
            done(HotKeys.shared.register(str(0)), nil)
        case "unregisterShortcut":
            HotKeys.shared.unregister(str(0))
            done(nil, nil)
        case "isShortcutRegistered":
            done(HotKeys.shared.isRegistered(str(0)), nil)
        case "showOpenDialog":
            showOpenDialog(JSON.object(arg(0)) ?? [:], done: done)
        case "openExternal":
            done(nil, openExternal(str(0)))
        case "openPath":
            done(openPath(str(0)), nil)
        case "readShortcutLink":
            // shell.readShortcutLink is Windows-only; Electron threw elsewhere.
            done(nil, "readShortcutLink is only supported on Windows")
        case "fileIcon":
            let (url, error) = fileIcon(str(0), size: str(1))
            done(url, error)
        case "locale":
            done(Self.locale(), nil)
        case "setAppUserModelId":
            // A Windows taskbar identity; nothing to do on macOS.
            done(nil, nil)
        case "focusApp":
            NSApp.activate(ignoringOtherApps: true)
            done(nil, nil)
        case "quit":
            done(nil, nil)
            quit()
        case "relaunch":
            done(nil, nil)
            relaunch(JSON.array(arg(0)).compactMap { $0 as? String })
        case "setDockVisible":
            setDockVisible(JSON.bool(arg(0)) ?? true)
            done(nil, nil)
        case "setDockIcon":
            setDockIcon(str(0))
            done(nil, nil)
        case "dockVisible":
            done(NSApp.activationPolicy() == .regular, nil)
        case "destroyWindow":
            destroyWindow()
            done(nil, nil)
        case "installSecurityGuards":
            // main.ts locked down Chromium's web contents (new windows,
            // navigation, webviews, permissions, certificate errors).
            // Native views do none of that; links go out by openExternal.
            done(nil, nil)
        case "setApplicationMenu":
            let items = arg(0) is NSNull || arg(0) == nil
                ? nil : JSON.array(arg(0)).compactMap { $0 as? [String: Any] }
            AppMenu.install(items) { [weak self] id in
                self?.send("app.menu", ["id": id])
            }
            done(nil, nil)
        case "setOpenAtLogin":
            done(nil, LoginItem.set(JSON.bool(arg(0)) ?? false))
        case "openAtLogin":
            done(LoginItem.enabled, nil)
        case "openedAtLogin":
            done(LoginItem.openedAtLogin, nil)
        default:
            done(nil, "unknown host call \(method)")
        }
    }

    /// host.event: something the OS did.
    func send(_ kind: String, _ data: [String: Any]? = nil) {
        var e: [String: Any] = ["kind": kind]
        if let data {
            e["data"] = data
        }
        core.callAsync("host.event", e)
    }

    // MARK: BrowserWindow

    private func createWindow(_ spec: WindowSpec) {
        createWindowCalled = true
        let old = window
        let content = old?.contentView ?? makeContent()
        old?.contentView = NSView()
        let w = WindowFactory.make(spec, content: content)
        w.delegate = self
        // spec.iconPath: BrowserWindow's icon does nothing on macOS (the
        // Dock shows the app's), so it is not applied here either.
        window = w
        if let old {
            old.delegate = nil
            old.orderOut(nil)
        }
        onWindow?(w)
    }

    /// BrowserWindow.destroy: the window goes for good; the app stays (the
    /// tray keeps it), and a later createWindow builds a new one.
    private func destroyWindow() {
        guard let w = window else { return }
        window = nil
        w.delegate = nil
        w.orderOut(nil)
        w.close()
    }

    /// Creates the window as main.ts would, for the preview and for a core
    /// whose main-process port does not drive the host yet.
    func adoptDefaultWindow(_ spec: WindowSpec) {
        createWindow(spec)
        createWindowCalled = false
    }

    private func setBounds(_ r: [String: Any]) {
        guard let w = window else { return }
        let rect = ScreenGeometry.cocoaRect(
            x: JSON.double(r["x"]) ?? Double(w.frame.minX),
            y: JSON.double(r["y"]) ?? 0,
            width: JSON.double(r["width"]) ?? Double(w.frame.width),
            height: JSON.double(r["height"]) ?? Double(w.frame.height)
        )
        w.setFrame(rect, display: true)
    }

    private func setPosition(x: Double, y: Double) {
        window?.setFrameTopLeftPoint(NSPoint(x: x, y: ScreenGeometry.primaryHeight - y))
    }

    private func windowPosition() -> [String: Any] {
        guard let w = window else { return ["x": 0, "y": 0] }
        return ScreenGeometry.electronPoint(NSPoint(x: w.frame.minX, y: w.frame.maxY))
    }

    private func showWindow() {
        guard let w = window else { return }
        let wasVisible = w.isVisible
        if w is NSPanel {
            // A non-activating panel takes key without pulling the app forward.
            w.orderFrontRegardless()
            w.makeKey()
        } else {
            w.makeKeyAndOrderFront(nil)
        }
        if !wasVisible {
            send("window.show")
        }
    }

    private func hideWindow() {
        guard let w = window else { return }
        let wasVisible = w.isVisible
        w.orderOut(nil)
        if wasVisible {
            send("window.hide")
        }
    }

    private func focusWindow() {
        guard let w = window else { return }
        if !(w is NSPanel) {
            NSApp.activate(ignoringOtherApps: true)
        }
        if w.isMiniaturized {
            w.deminiaturize(nil)
        }
        w.makeKeyAndOrderFront(nil)
    }

    private func windowState() -> [String: Any] {
        guard let w = window else {
            return ["exists": false, "visible": false, "focused": false, "minimized": false]
        }
        return [
            "exists": true,
            "visible": w.isVisible,
            "focused": w.isKeyWindow,
            "minimized": w.isMiniaturized,
        ]
    }

    private func setVisibleOnAllWorkspaces(_ visible: Bool) {
        guard let w = window else { return }
        // Electron: visibleOnFullScreen with skipTransformProcessType, so the
        // window joins every Space, fullscreen ones included.
        if visible {
            w.collectionBehavior.insert(.canJoinAllSpaces)
            w.collectionBehavior.insert(.fullScreenAuxiliary)
        } else {
            w.collectionBehavior.remove(.canJoinAllSpaces)
            w.collectionBehavior.remove(.fullScreenAuxiliary)
        }
    }

    // MARK: NSWindowDelegate

    func windowDidBecomeKey(_ notification: Notification) {
        send("window.focus")
    }

    func windowDidResignKey(_ notification: Notification) {
        send("window.blur")
    }

    func windowDidMove(_ notification: Notification) {
        send("window.move")
    }

    func windowShouldClose(_ sender: NSWindow) -> Bool {
        if quitting {
            return true
        }
        // main.ts decides what closing means (hide to the tray, or quit).
        send("window.close")
        return false
    }

    /// keyDown before the UI sees it (Electron's before-input-event).
    private func reportKey(_ e: NSEvent) {
        guard e.window === window, window != nil else { return }
        let flags = e.modifierFlags
        send("window.key", [
            "key": Self.domKey(e),
            "control": flags.contains(.control),
            "shift": flags.contains(.shift),
            "alt": flags.contains(.option),
            "meta": flags.contains(.command),
        ])
    }

    /// KeyboardEvent.key for an NSEvent: named keys by their DOM names,
    /// otherwise the character typed without modifiers.
    static func domKey(_ e: NSEvent) -> String {
        switch Int(e.keyCode) {
        case 53: return "Escape"
        case 36, 76: return "Enter"
        case 48: return "Tab"
        case 49: return " "
        case 51: return "Backspace"
        case 117: return "Delete"
        case 126: return "ArrowUp"
        case 125: return "ArrowDown"
        case 123: return "ArrowLeft"
        case 124: return "ArrowRight"
        case 115: return "Home"
        case 119: return "End"
        case 116: return "PageUp"
        case 121: return "PageDown"
        case 122: return "F1"
        case 120: return "F2"
        case 99: return "F3"
        case 118: return "F4"
        case 96: return "F5"
        case 97: return "F6"
        case 98: return "F7"
        case 100: return "F8"
        case 101: return "F9"
        case 109: return "F10"
        case 103: return "F11"
        case 111: return "F12"
        default:
            return e.charactersIgnoringModifiers ?? ""
        }
    }

    // MARK: Tray

    private func createTray(iconPath: String, toolTip: String, done: (Any?, String?) -> Void) {
        if statusItem == nil {
            let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
            if let button = item.button {
                button.target = self
                button.action = #selector(trayClicked(_:))
                button.sendAction(on: [.leftMouseUp, .rightMouseUp])
            }
            statusItem = item
        }
        statusItem?.button?.toolTip = toolTip
        if let error = setTrayImage(iconPath) {
            done(nil, error)
            return
        }
        done(nil, nil)
    }

    /// Electron's loadTrayImage: a template (its file name says so) keeps
    /// its @2x sibling and is drawn by the menu bar; anything else is
    /// scaled to 18pt tall.
    private func setTrayImage(_ path: String) -> String? {
        guard let image = Self.loadTrayImage(path) else {
            return "failed loading tray icon: \(path)"
        }
        statusItem?.button?.image = image
        statusItem?.button?.imagePosition = .imageOnly
        return nil
    }

    static func loadTrayImage(_ path: String) -> NSImage? {
        guard !path.isEmpty, let image = NSImage(contentsOfFile: path) else { return nil }
        let template = path.lowercased().contains("template")
        if template {
            let ns = path as NSString
            let hiPath = ns.deletingPathExtension + "@2x." + ns.pathExtension
            if let data = FileManager.default.contents(atPath: hiPath), let rep = NSBitmapImageRep(data: data) {
                rep.size = image.size
                image.addRepresentation(rep)
            }
        } else if image.size.height > 0 {
            let scale = 18 / image.size.height
            image.size = NSSize(width: image.size.width * scale, height: 18)
        }
        image.isTemplate = template
        return image
    }

    /// Electron's tray on macOS: a click is "click"; a right or control
    /// click opens the context menu when one is set.
    @objc private func trayClicked(_ sender: Any?) {
        let event = NSApp.currentEvent
        let secondary = event?.type == .rightMouseUp || (event?.modifierFlags.contains(.control) ?? false)
        if secondary && !trayMenu.isEmpty {
            showTrayMenu()
            return
        }
        send("tray.click")
    }

    private func showTrayMenu() {
        guard let button = statusItem?.button else { return }
        let menu = NSMenu()
        menu.autoenablesItems = false
        for item in trayMenu {
            if JSON.bool(item["separator"]) == true {
                menu.addItem(.separator())
                continue
            }
            let mi = NSMenuItem(title: JSON.string(item["label"]) ?? "", action: #selector(trayMenuChosen(_:)), keyEquivalent: "")
            mi.target = self
            mi.isEnabled = JSON.bool(item["enabled"]) ?? false
            mi.representedObject = JSON.string(item["id"]) ?? ""
            menu.addItem(mi)
        }
        menu.popUp(positioning: nil, at: NSPoint(x: 0, y: button.bounds.height + 4), in: button)
    }

    @objc private func trayMenuChosen(_ sender: NSMenuItem) {
        send("tray.menu", ["id": (sender.representedObject as? String) ?? ""])
    }

    private func trayBounds() -> [String: Any] {
        guard let frame = statusItem?.button?.window?.frame else {
            return ["x": 0, "y": 0, "width": 0, "height": 0]
        }
        return ScreenGeometry.electronRect(frame)
    }

    private func destroyTray() {
        if let item = statusItem {
            NSStatusBar.system.removeStatusItem(item)
        }
        statusItem = nil
    }

    // MARK: Notification

    private func showNotification(_ n: [String: Any]) {
        let center = UNUserNotificationCenter.current()
        if !notificationsReady {
            center.delegate = self
            notificationsReady = true
        }
        let id = JSON.string(n["id"]) ?? ""
        let content = UNMutableNotificationContent()
        content.title = JSON.string(n["title"]) ?? ""
        content.body = JSON.string(n["body"]) ?? ""
        content.userInfo = ["id": id]
        if JSON.bool(n["silent"]) != true {
            content.sound = .default
        }
        // Each notification stands alone, as Electron's did; a reused id
        // would replace the previous one.
        let request = UNNotificationRequest(identifier: UUID().uuidString, content: content, trigger: nil)
        center.requestAuthorization(options: [.alert, .sound]) { granted, error in
            if let error {
                ShellLog.write("notification: authorization failed: \(error.localizedDescription)")
            }
            guard granted else {
                ShellLog.write("notification: not authorized")
                return
            }
            center.add(request) { error in
                if let error {
                    ShellLog.write("notification: add failed: \(error.localizedDescription)")
                }
            }
        }
    }

    func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        willPresent notification: UNNotification,
        withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void
    ) {
        // Electron showed notifications while the app was frontmost too.
        completionHandler([.banner, .sound])
    }

    func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        didReceive response: UNNotificationResponse,
        withCompletionHandler completionHandler: @escaping () -> Void
    ) {
        let id = response.notification.request.content.userInfo["id"] as? String ?? ""
        DispatchQueue.main.async { [weak self] in
            self?.send("notification.click", ["id": id])
        }
        completionHandler()
    }

    // MARK: dialog and shell

    private func showOpenDialog(_ o: [String: Any], done: @escaping (Any?, String?) -> Void) {
        let props = Set(JSON.array(o["properties"]).compactMap { $0 as? String })
        let panel = NSOpenPanel()
        let wantsDirs = props.contains("openDirectory")
        panel.canChooseDirectories = wantsDirs
        panel.canChooseFiles = props.contains("openFile") || !wantsDirs
        panel.allowsMultipleSelection = props.contains("multiSelections")
        panel.showsHiddenFiles = props.contains("showHiddenFiles")
        panel.treatsFilePackagesAsDirectories = props.contains("treatPackageAsDirectory")
        panel.canCreateDirectories = props.contains("createDirectory")
        if let title = JSON.string(o["title"]), !title.isEmpty {
            panel.message = title
        }
        if let label = JSON.string(o["buttonLabel"]), !label.isEmpty {
            panel.prompt = label
        }
        if let path = JSON.string(o["defaultPath"]), !path.isEmpty {
            var isDir: ObjCBool = false
            if FileManager.default.fileExists(atPath: path, isDirectory: &isDir), isDir.boolValue {
                panel.directoryURL = URL(fileURLWithPath: path)
            } else {
                panel.directoryURL = URL(fileURLWithPath: path).deletingLastPathComponent()
                panel.nameFieldStringValue = (path as NSString).lastPathComponent
            }
        }
        var types: [UTType] = []
        var any = false
        for f in JSON.array(o["filters"]) {
            guard let filter = f as? [String: Any] else { continue }
            for ext in JSON.array(filter["extensions"]).compactMap({ $0 as? String }) {
                if ext == "*" {
                    any = true
                } else if let t = UTType(filenameExtension: ext) {
                    types.append(t)
                }
            }
        }
        if !types.isEmpty && !any {
            panel.allowedContentTypes = types
        }
        NSApp.activate(ignoringOtherApps: true)
        panel.begin { response in
            let paths = response == .OK ? panel.urls.map { $0.path } : []
            done(["canceled": response != .OK || paths.isEmpty, "filePaths": paths], nil)
        }
    }

    /// shell.openExternal: nil on success, else the error text.
    private func openExternal(_ raw: String) -> String? {
        guard let url = URL(string: raw), url.scheme != nil else {
            return "Invalid URL: \(raw)"
        }
        if !NSWorkspace.shared.open(url) {
            return "Failed to open: \(raw)"
        }
        return nil
    }

    /// shell.openPath: "" on success, else the error text.
    private func openPath(_ path: String) -> String {
        guard FileManager.default.fileExists(atPath: path) else {
            return "Failed to open path"
        }
        return NSWorkspace.shared.open(URL(fileURLWithPath: path)) ? "" : "Failed to open path"
    }

    /// app.getFileIcon(path, {size}) as a PNG data URL: small 16, normal 32;
    /// "large" is not supported on macOS and Electron drew it at 32.
    private func fileIcon(_ path: String, size: String) -> (String?, String?) {
        let px: CGFloat = size == "small" ? 16 : 32
        let icon = NSWorkspace.shared.icon(forFile: path)
        guard let rep = NSBitmapImageRep(
            bitmapDataPlanes: nil, pixelsWide: Int(px), pixelsHigh: Int(px),
            bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false,
            colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0
        ) else {
            return (nil, "Failed to get file icon")
        }
        rep.size = NSSize(width: px, height: px)
        NSGraphicsContext.saveGraphicsState()
        NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: rep)
        icon.draw(in: NSRect(x: 0, y: 0, width: px, height: px), from: .zero, operation: .copy, fraction: 1)
        NSGraphicsContext.restoreGraphicsState()
        guard let png = rep.representation(using: .png, properties: [:]) else {
            return (nil, "Failed to get file icon")
        }
        return ("data:image/png;base64," + png.base64EncodedString(), nil)
    }

    /// app.getLocale(): the first preferred language, as a BCP 47 tag.
    static func locale() -> String {
        if let first = Locale.preferredLanguages.first, !first.isEmpty {
            return first
        }
        return Locale.current.identifier.replacingOccurrences(of: "_", with: "-")
    }

    // MARK: app

    private func quit() {
        quitting = true
        NSApp.terminate(nil)
    }

    /// app.relaunch: a new instance once this one has gone (the new one
    /// would otherwise find this one running and hand over to it).
    private func relaunch(_ args: [String]) {
        let script = "pid=$1; shift; app=$1; shift; while kill -0 \"$pid\" 2>/dev/null; do sleep 0.2; done; exec /usr/bin/open -n \"$app\" --args \"$@\""
        let p = Process()
        p.executableURL = URL(fileURLWithPath: "/bin/sh")
        p.arguments = ["-c", script, "relaunch", String(ProcessInfo.processInfo.processIdentifier), Bundle.main.bundlePath] + args
        do {
            try p.run()
        } catch {
            ShellLog.write("host: relaunch failed: \(error.localizedDescription)")
        }
        quit()
    }

    /// app.dock.show / hide: the Dock icon and the Cmd-Tab entry come and go
    /// with the activation policy; the status item stays either way.
    private func setDockVisible(_ visible: Bool) {
        let policy: NSApplication.ActivationPolicy = visible ? .regular : .accessory
        if NSApp.activationPolicy() != policy {
            NSApp.setActivationPolicy(policy)
        }
    }

    /// app.dock.setIcon. An empty path goes back to the bundle's icon.
    private func setDockIcon(_ path: String) {
        if path.isEmpty {
            NSApp.applicationIconImage = nil
            return
        }
        guard let image = NSImage(contentsOfFile: path) else {
            ShellLog.write("host: failed loading dock icon: \(path)")
            return
        }
        NSApp.applicationIconImage = image
    }

    // MARK: OS events

    private func watchSystem() {
        let ws = NSWorkspace.shared.notificationCenter
        observers.append(ws.addObserver(forName: NSWorkspace.willSleepNotification, object: nil, queue: .main) { [weak self] _ in
            self?.send("power.suspend")
        })
        observers.append(ws.addObserver(forName: NSWorkspace.didWakeNotification, object: nil, queue: .main) { [weak self] _ in
            self?.send("power.resume")
        })
        observers.append(NotificationCenter.default.addObserver(
            forName: NSApplication.didChangeScreenParametersNotification, object: nil, queue: .main
        ) { [weak self] _ in
            self?.send("screen.changed")
        })
    }

    func dispose() {
        for o in observers {
            NSWorkspace.shared.notificationCenter.removeObserver(o)
            NotificationCenter.default.removeObserver(o)
        }
        observers.removeAll()
        if let keyMonitor {
            NSEvent.removeMonitor(keyMonitor)
        }
        keyMonitor = nil
        HotKeys.shared.unregisterAll()
        destroyTray()
    }

    /// Marks the coming termination as asked for, so windowShouldClose lets go.
    func markQuitting() {
        quitting = true
    }
}
