import AppKit
import SwiftUI

/// The app's lifecycle. The Go core (desktopcore) is main.ts: it drives the
/// window, status item, hot key and Dock through HostService, and the
/// presenter draws the renderer's tree, which RootView turns into views.
///
/// Electron's app had no LSUIElement: it started as a regular app with a
/// Dock icon and main.ts hid the icon (setDockVisible) when "Show in Dock"
/// was off. The activation policy does the same here.
final class AppDelegate: NSObject, NSApplicationDelegate {
    private let launch = LaunchOptions.parse(CommandLine.arguments)
    private var core: PangeaCore?
    private var session: UiSession?
    private var shell: PresenterShell?
    private var host: HostService?
    private var previewWindow: NSWindow?
    private var secondInstanceObserver: NSObjectProtocol?
    private var terminating = false

    private var version: String {
        Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0.0.0"
    }

    func applicationWillFinishLaunching(_ notification: Notification) {
        ShellLog.write("app: starting \(version) argv=\(launch.argv.dropFirst().joined(separator: " "))")
        if launch.preview == nil && launch.hostSelfTest == nil {
            if SingleInstance.handOff(argv: launch.argv) {
                exit(0)
            }
        }
        NSApp.setActivationPolicy(.regular)
    }

    func applicationDidFinishLaunching(_ notification: Notification) {
        let core = PangeaCore(version: version)
        self.core = core
        DriftMapData.load(core)
        let session = UiSession(core: core)
        self.session = session
        let shell = PresenterShell(session: session)
        self.shell = shell
        MainMenu.install(core: core, hide: { [weak self] in self?.hideFromMenu() })
        if launch.preview != nil {
            ParityFrames.enabled = true
            Fonts.logLineMetrics()
            if launch.inkGrid {
                InkGrid.log()
            }
        }

        if launch.preview == nil {
            let host = HostService(core: core) { [weak self] in
                self?.makeContent() ?? NSView()
            }
            host.onWindow = { [weak self] w in
                self?.shell?.attach(w)
                self?.writeWindowId(w)
            }
            self.host = host
            secondInstanceObserver = SingleInstance.listen { [weak host] argv in
                host?.send("app.secondInstance", ["argv": argv])
            }
        }

        core.startEvents()

        if let file = launch.hostSelfTest, let host = self.host {
            HostSelfTest.run(host: host, file: file)
            return
        }

        // click=<step>,<step>…: run in turn after load, as the parity
        // oracle's --eval runs them in the renderer (the shell's, not sent on).
        var preview = launch.preview
        var clicks: [String] = []
        if let query = preview {
            var parts = query.split(separator: "&").map(String.init)
            if let i = parts.firstIndex(where: { $0.hasPrefix("click=") }) {
                let list = String(parts[i].dropFirst("click=".count))
                clicks = (list.removingPercentEncoding ?? list).split(separator: ",").map(String.init)
                parts.remove(at: i)
                preview = parts.joined(separator: "&")
            }
        }

        if launch.preview != nil {
            startSession(preview: preview)
            showPreviewWindow()
            for (i, id) in clicks.enumerated() {
                DispatchQueue.main.asyncAfter(deadline: .now() + 0.7 * Double(i + 1)) { [weak session] in
                    ShellLog.write("ui: preview click \(id)")
                    if id == "end=.shell" {
                        // The oracle scrolls the page to its end; the
                        // presenter knows nothing of it.
                        self.shell?.scroll.scrollIntoView(MainScreen.end)
                    }
                    session?.previewStep(id)
                }
            }
        } else {
            // main.ts, in Go: it registers the IPC handlers the page calls
            // and creates the window and tray through the host, so the page
            // starts once it has answered. Async: boot asks the host things
            // (openedAtLogin) that are answered on this thread.
            LoginItem.captureLaunch()
            core.callAsync("app.ready", Self.readyArgs(launch.argv)) { [weak self] result in
                var started = false
                if case .success(let r) = result {
                    started = JSON.bool(JSON.object(r)?["started"]) == true
                }
                ShellLog.write("app: main process \(started ? "started" : "did not start")")
                self?.startSession(preview: nil)
                if !started {
                    self?.fallbackWindowIfNeeded()
                }
            }
        }

        if let seconds = launch.quitAfter {
            DispatchQueue.main.asyncAfter(deadline: .now() + seconds) {
                NSApp.terminate(nil)
            }
        }
    }

    private func startSession(preview: String?) {
        do {
            try session?.start(preview: preview, osLocale: HostService.locale())
        } catch {
            ShellLog.write("app: ui.start failed: \(error.localizedDescription)")
        }
    }

    /// app.ready's arguments: process.argv, process.execPath and os.release()
    /// (the Darwin kernel's version, as Node reports it).
    private static func readyArgs(_ argv: [String]) -> [String: Any] {
        var size = 0
        sysctlbyname("kern.osrelease", nil, &size, nil, 0)
        var buf = [CChar](repeating: 0, count: max(size, 1))
        sysctlbyname("kern.osrelease", &buf, &size, nil, 0)
        return [
            "argv": argv,
            "isPackaged": true,
            "execPath": Bundle.main.executablePath ?? CommandLine.arguments.first ?? "",
            "osRelease": String(cString: buf),
        ]
    }

    private func makeContent() -> NSView {
        guard let session = self.session, let shell = self.shell else { return NSView() }
        let root = launch.inkGrid && launch.preview != nil ? AnyView(InkGrid()) : AnyView(RootView(session: session, shell: shell))
        let view = NSHostingView(rootView: root)
        // The window's size is main's (createWindow, setWindowBounds). By
        // default the hosting view sets the window's minimum to its own,
        // which counts the hidden title bar's inset: 640x472, not 440.
        view.sizingOptions = []
        view.frame = NSRect(x: 0, y: 0, width: 640, height: 440)
        return view
    }

    /// The preview: the window main.ts would open, centred, with no host.
    private func showPreviewWindow() {
        var spec = WindowSpec()
        spec.width = 640
        spec.height = 440
        spec.frame = false
        spec.useContentSize = true
        spec.center = true
        let w = WindowFactory.make(spec, content: makeContent())
        previewWindow = w
        shell?.attach(w)
        w.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
        writeWindowId(w)
    }

    private func fallbackWindowIfNeeded() {
        guard let host = self.host, host.window == nil, !host.createWindowCalled else { return }
        ShellLog.write("app: the core asked for no window in 3s (main.ts port not driving the host yet); showing one")
        var spec = WindowSpec()
        spec.width = 640
        spec.height = 440
        spec.frame = true
        spec.useContentSize = true
        spec.center = true
        host.adoptDefaultWindow(spec)
        host.window?.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
    }

    private func writeWindowId(_ w: NSWindow) {
        guard let file = launch.windowIdFile else { return }
        // The window number is assigned once the window is on screen.
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.5) {
            let text = "\(w.windowNumber)\n"
            FileManager.default.createFile(atPath: file, contents: Data(text.utf8))
            ShellLog.write("app: window id \(w.windowNumber) -> \(file)")
        }
    }

    /// The app menu's Hide item (main.ts: hideMainWindow on Cmd+H). There is
    /// no host event for the application menu, so the shell hides the window
    /// itself and reports it as a hide.
    private func hideFromMenu() {
        if let w = host?.window ?? previewWindow, w.isVisible {
            w.orderOut(nil)
            host?.send("window.hide")
        }
    }

    // MARK: NSApplicationDelegate

    /// Electron's "activate" (a Dock click); main decides what it shows.
    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows flag: Bool) -> Bool {
        host?.send("app.activate")
        return false
    }

    func application(_ application: NSApplication, open urls: [URL]) {
        for url in urls {
            host?.send("app.openUrl", ["url": url.absoluteString])
        }
    }

    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool {
        false
    }

    /// before-quit: main.ts's handler runs before the app goes. It is sent
    /// for every way of quitting (the menu, the host's quit, a logout), as
    /// Electron emitted it for each, and waited on for up to 3s.
    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        guard let core = self.core, host != nil, !terminating else { return .terminateNow }
        terminating = true
        ShellLog.write("app: before-quit")
        host?.markQuitting()
        var replied = false
        let finish = {
            if !replied {
                replied = true
                ShellLog.write("app: before-quit done")
                NSApp.reply(toApplicationShouldTerminate: true)
            }
        }
        core.callAsync("host.event", ["kind": "app.beforeQuit"]) { _ in finish() }
        // MainLoop, not DispatchQueue.main: AppKit does not drain the main
        // queue while it waits on .terminateLater, so the quit hung.
        MainLoop.after(3) { finish() }
        return .terminateLater
    }

    func applicationWillTerminate(_ notification: Notification) {
        ShellLog.write("app: terminating")
        if let o = secondInstanceObserver {
            DistributedNotificationCenter.default().removeObserver(o)
        }
        shell?.detach()
        session?.stop()
        host?.dispose()
        core?.shutdown()
    }
}
