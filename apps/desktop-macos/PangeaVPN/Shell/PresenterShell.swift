import AppKit
import Observation

/// Asks a field to take keyboard focus (the presenter's "focus" and
/// "select" requests). Fields named after an element id watch `serial`.
@Observable
final class FocusBridge {
    private(set) var target: String?
    private(set) var serial = 0
    private(set) var selectAll = false

    func request(_ id: String, selectAll: Bool) {
        target = id
        self.selectAll = selectAll
        serial += 1
    }
}

/// Asks a scroller to move (the presenter's "scrollTop" and
/// "scrollIntoView" requests). Scrollers watch `serial` and scroll to
/// `anchor`, a node key inside them, or to their top.
@Observable
final class ScrollBridge {
    private(set) var container: String?
    private(set) var anchor: String?
    private(set) var toTop = false
    private(set) var serial = 0

    func scrollTop(_ container: String) {
        self.container = container
        anchor = nil
        toTop = true
        serial += 1
    }

    func scrollIntoView(_ key: String) {
        container = nil
        anchor = key
        toTop = false
        serial += 1
    }
}

/// Runs the window on the presenter (desktopcore/ui): carries out the
/// requests that ride on each patch, and reports what index.ts read from
/// the window (focus, document.hidden). Views draw from the tree and send
/// input through the session themselves.
final class PresenterShell {
    let session: UiSession
    let focus = FocusBridge()
    let scroll = ScrollBridge()
    /// Reads the page's live regions out as they change (aria-live).
    private let live = LiveRegions()
    private weak var window: NSWindow?
    private var observers: [NSObjectProtocol] = []
    private var keyMonitor: Any?

    init(session: UiSession) {
        self.session = session
        session.onChange = { [weak self] change in
            for r in change.requests {
                self?.carry(r)
            }
            self?.live.observe(change, window: self?.window)
        }
    }

    /// Follows the window main.ts created (or the preview's).
    func attach(_ w: NSWindow) {
        for o in observers {
            NotificationCenter.default.removeObserver(o)
        }
        observers.removeAll()
        window = w
        let nc = NotificationCenter.default
        observers.append(nc.addObserver(forName: NSWindow.didBecomeKeyNotification, object: w, queue: .main) { [weak self] _ in
            self?.session.windowFocus()
        })
        observers.append(nc.addObserver(forName: NSWindow.didChangeOcclusionStateNotification, object: w, queue: .main) { [weak self, weak w] _ in
            guard let w else { return }
            self?.session.visibility(hidden: !w.occlusionState.contains(.visible))
        })
        // index.ts closes overlays and menus on a document keydown Escape.
        // Fields keep their own keys; Escape is the one the page listens for.
        if keyMonitor == nil {
            keyMonitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [weak self] event in
                if event.keyCode == 53, let self, event.window === self.window {
                    self.session.keyDown(nil, key: "Escape")
                }
                return event
            }
        }
    }

    /// Carries out what index.ts did through a browser API.
    private func carry(_ r: UiRequest) {
        let node = session.document.byNid(r.nid)
        switch r.kind {
        case "focus":
            if let id = node?.id {
                focus.request(id, selectAll: false)
            }
        case "select":
            if let id = node?.id {
                focus.request(id, selectAll: true)
            }
        case "setSelectionRange":
            let start = JSON.int(r.data["start"]) ?? 0
            let end = JSON.int(r.data["end"]) ?? start
            // The focused field's editor is the window's first responder.
            DispatchQueue.main.async { [weak self] in
                guard let editor = self?.window?.firstResponder as? NSTextView else { return }
                let length = (editor.string as NSString).length
                let s = max(0, min(start, length))
                let e = max(s, min(end, length))
                editor.setSelectedRange(NSRange(location: s, length: e - s))
            }
        case "scrollTop":
            if let id = node?.id {
                scroll.scrollTop(id)
            }
        case "scrollIntoView":
            if let key = node?.key ?? r.key {
                scroll.scrollIntoView(key)
            }
        case "clipboard":
            if let text = JSON.string(r.data["text"]) {
                let pb = NSPasteboard.general
                if (r.data["secret"] as? Bool) == true {
                    copySecret(text, to: pb)
                } else {
                    pb.clearContents()
                    pb.setString(text, forType: .string)
                }
            }
        default:
            ShellLog.write("ui: unhandled request \(r.kind)")
        }
    }

    // A credential stays on this Mac, is marked for clipboard managers to skip,
    // and is cleared after two minutes unless something else has been copied.
    private func copySecret(_ text: String, to pb: NSPasteboard) {
        pb.prepareForNewContents(with: .currentHostOnly)
        pb.setString(text, forType: .string)
        pb.setData(Data(), forType: NSPasteboard.PasteboardType("org.nspasteboard.ConcealedType"))
        let written = pb.changeCount
        DispatchQueue.main.asyncAfter(deadline: .now() + 120) {
            if pb.changeCount == written {
                pb.clearContents()
            }
        }
    }

    func detach() {
        for o in observers {
            NotificationCenter.default.removeObserver(o)
        }
        observers.removeAll()
        if let keyMonitor {
            NSEvent.removeMonitor(keyMonitor)
            self.keyMonitor = nil
        }
    }
}
