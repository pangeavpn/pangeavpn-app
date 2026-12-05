import AppKit

/// The app's one window. Borderless and titled-but-hidden windows refuse
/// key status by default; the sign-in field needs it.
final class ShellWindow: NSWindow {
    override var canBecomeKey: Bool { true }
    override var canBecomeMain: Bool { true }

    private var keyedOnce = false

    /// A page loads with nothing focused. The first time the window is key,
    /// the hosting view hands focus to the first SwiftUI field (the sign-in
    /// field: a caret and focus ring the renderer never had); take it back.
    /// Focus then moves only when the presenter or the user moves it.
    override func becomeKey() {
        super.becomeKey()
        guard !keyedOnce else { return }
        keyedOnce = true
        DispatchQueue.main.async { [weak self] in
            if let self, self.firstResponder is NSText {
                self.makeFirstResponder(nil)
            }
        }
    }
}

/// The anchored popover as Electron's type: "panel" made it: an NSPanel,
/// which can join another app's fullscreen Space.
final class ShellPanel: NSPanel {
    override var canBecomeKey: Bool { true }
    override var canBecomeMain: Bool { true }
}

/// BrowserWindow's options as host.WindowOptions sends them.
struct WindowSpec {
    var width: Double = 640
    var height: Double = 440
    var x: Double?
    var y: Double?
    var center = false
    var frame = true
    var useContentSize = false
    var resizable = false
    var skipTaskbar = false
    var alwaysOnTop = false
    var panel = false
    var iconPath: String?

    init() {}

    init(json o: [String: Any]) {
        width = JSON.double(o["width"]) ?? 640
        height = JSON.double(o["height"]) ?? 440
        x = JSON.double(o["x"])
        y = JSON.double(o["y"])
        center = JSON.bool(o["center"]) ?? false
        frame = JSON.bool(o["frame"]) ?? true
        useContentSize = JSON.bool(o["useContentSize"]) ?? false
        resizable = JSON.bool(o["resizable"]) ?? false
        skipTaskbar = JSON.bool(o["skipTaskbar"]) ?? false
        alwaysOnTop = JSON.bool(o["alwaysOnTop"]) ?? false
        panel = JSON.bool(o["panel"]) ?? false
        iconPath = JSON.string(o["iconPath"])
    }
}

enum WindowFactory {
    /// Builds the window the way Electron built a BrowserWindow on macOS.
    /// A frameless window keeps the rounded corners and shadow Electron gave
    /// it (a titled window with the title bar hidden and content under it);
    /// it is not movable, as no part of the renderer was a drag region.
    static func make(_ s: WindowSpec, content: NSView) -> NSWindow {
        var style: NSWindow.StyleMask = [.titled]
        if s.frame {
            style.insert(.closable)
            style.insert(.miniaturizable)
        } else {
            style.insert(.fullSizeContentView)
        }
        if s.resizable {
            style.insert(.resizable)
        }
        if s.panel {
            style.insert(.nonactivatingPanel)
        }
        let rect = NSRect(x: 0, y: 0, width: s.width, height: s.height)
        let window: NSWindow
        if s.panel {
            let panel = ShellPanel(contentRect: rect, styleMask: style, backing: .buffered, defer: false)
            panel.hidesOnDeactivate = false
            panel.becomesKeyOnlyIfNeeded = false
            panel.isFloatingPanel = s.alwaysOnTop
            window = panel
        } else {
            window = ShellWindow(contentRect: rect, styleMask: style, backing: .buffered, defer: false)
        }
        window.title = "PangeaVPN"
        window.isReleasedWhenClosed = false
        window.contentView = content
        if !s.frame {
            window.titleVisibility = .hidden
            window.titlebarAppearsTransparent = true
            window.standardWindowButton(.closeButton)?.isHidden = true
            window.standardWindowButton(.miniaturizeButton)?.isHidden = true
            window.standardWindowButton(.zoomButton)?.isHidden = true
            window.isMovable = false
        } else {
            window.standardWindowButton(.zoomButton)?.isEnabled = s.resizable
        }
        if s.alwaysOnTop {
            window.level = .floating
        }
        // useContentSize: the size is the content area. A frameless window's
        // frame is its content, so both read the same there.
        if !s.frame {
            // setContentSize would add the (hidden) title bar's height: with
            // .fullSizeContentView the frame is the content.
            var f = window.frame
            f.size = NSSize(width: s.width, height: s.height)
            window.setFrame(f, display: false)
        } else if s.useContentSize {
            window.setContentSize(NSSize(width: s.width, height: s.height))
        } else {
            var f = window.frame
            f.size = NSSize(width: s.width, height: s.height)
            window.setFrame(f, display: false)
        }
        if let x = s.x, let y = s.y {
            window.setFrameTopLeftPoint(NSPoint(x: x, y: ScreenGeometry.primaryHeight - y))
        } else if s.center {
            window.center()
        }
        return window
    }
}
