import Foundation
import Observation

/// What index.ts read back from layout for one element, in CSS pixels
/// (ui.Geometry): its bounding rect and scroll metrics.
struct UiGeometry {
    var top: Double
    var bottom: Double
    var left: Double
    var right: Double
    var scrollTop: Double = 0
    var scrollHeight: Double = 0
    var clientHeight: Double = 0
    var clientWidth: Double = 0
    var scrollWidth: Double = 0
    var offsetTop: Double = 0
    var offsetHeight: Double = 0

    var json: [String: Any] {
        [
            "top": top, "bottom": bottom, "left": left, "right": right,
            "scrollTop": scrollTop, "scrollHeight": scrollHeight,
            "clientHeight": clientHeight, "clientWidth": clientWidth,
            "scrollWidth": scrollWidth, "offsetTop": offsetTop, "offsetHeight": offsetHeight,
        ]
    }
}

/// The shell's end of the presenter (desktopcore/ui): starts it, keeps
/// `document` in step with its patches on the main thread, and sends input
/// back as ui.event. Views read the tree by element id through `doc`, which
/// registers them for redraw on every patch; they hold no logic of their own.
@Observable
final class UiSession {
    /// Bumped after each snapshot or patch is applied; reading `doc` reads it.
    private(set) var rev: Int = 0

    @ObservationIgnored let document = UiDocument()
    @ObservationIgnored private let core: PangeaCore
    /// ui.event goes out on this queue alone, so the presenter gets input in order.
    @ObservationIgnored private let inputQueue = DispatchQueue(label: "pangeacore.input", qos: .userInitiated)
    /// Called on the main thread after each patch, with its shell requests.
    @ObservationIgnored var onChange: ((UiChange) -> Void)?
    /// For the log: patches applied, and whether the loading screen showed.
    @ObservationIgnored private var patches = 0
    @ObservationIgnored private var loadingShown: Bool?
    @ObservationIgnored private var screenShown: String?

    init(core: PangeaCore) {
        self.core = core
        core.onEvent { [weak self] event in
            guard event.type == "ui.patch", let patch = event.data as? [String: Any] else { return }
            MainLoop.async {
                self?.apply(patch, replace: false)
            }
        }
    }

    /// The tree, for views: reading it makes the view redraw on each patch.
    var doc: UiDocument {
        _ = rev
        return document
    }

    private func apply(_ patch: [String: Any], replace: Bool) {
        let change = document.apply(patch, replace: replace)
        rev += 1
        if !replace {
            patches += 1
            if patches <= 3 || patches % 500 == 0 {
                ShellLog.write("ui: patch \(patches) (\(change.nodes.count) nodes, rev \(document.rev))")
            }
        }
        let shown = document["loadingScreen"]?.shown
        if shown != loadingShown {
            loadingShown = shown
            ShellLog.write("ui: loading screen \(shown == true ? "shown" : "hidden")")
        }
        let screen = Self.screen(of: document)
        if screen != screenShown {
            screenShown = screen
            ShellLog.write("ui: screen \(screen)")
        }
        onChange?(change)
    }

    /// The full-window screen on top, by the page's z order, for the log: a
    /// support report then says what the user was looking at, and when the
    /// service recovery screen came up.
    private static func screen(of d: UiDocument) -> String {
        if d["daemonRecoveryScreen"]?.shown == true { return "recovery" }
        if d["loadingScreen"]?.shown == true { return "loading" }
        if d["deviceLimitScreen"]?.shown == true { return "device-limit" }
        if d["loginScreen"]?.shown == true { return "sign-in" }
        if d.body?.elements.first(where: { $0.tag == "main" && $0.has("shell") })?.shown == true { return "main" }
        return "none"
    }

    /// ui.start. preview is a preview-server query ("state=CONNECTED"): the
    /// presenter then runs against the Go mock bridge instead of the daemon.
    func start(preview: String?, osLocale: String) throws {
        var args: [String: Any] = ["platform": "darwin", "osLocale": osLocale]
        if let preview {
            args["preview"] = preview
        }
        let snap = try core.call("ui.start", args)
        guard let patch = snap as? [String: Any] else {
            throw CoreError(code: "internal", message: "ui.start returned no tree")
        }
        apply(patch, replace: true)
        ShellLog.write("ui: started (\(document.count) nodes, preview=\(preview ?? "none"))")
    }

    /// ui.snapshot: the full tree again.
    func resync() {
        core.callAsync("ui.snapshot") { [weak self] result in
            if case .success(let snap) = result, let patch = snap as? [String: Any] {
                self?.apply(patch, replace: true)
            }
        }
    }

    func stop() {
        _ = try? core.call("ui.stop")
    }

    // MARK: input

    private func send(_ event: [String: Any]) {
        // Input is applied on the presenter's loop and answered by a patch,
        // so nothing waits for it here. One after another, in the order
        // they were made, as a page gets its events: on callAsync's
        // concurrent queue they raced, and a keystroke's input could land
        // after the next one's (the field kept the older value) or a row's
        // visibility before the room its path has.
        let core = core
        inputQueue.async {
            do {
                try core.call("ui.event", event)
            } catch let e as CoreError {
                ShellLog.write("core: ui.event failed: \(e.code) \(e.message)")
            } catch {
                ShellLog.write("core: ui.event failed: \(error.localizedDescription)")
            }
        }
    }

    func click(_ node: UiNode) { send(["type": "click", "nid": node.nid]) }

    func click(id: String) {
        if let n = document[id] {
            click(n)
        }
    }

    /// One click= entry of a preview query, as the other shells read them
    /// (scripts/parity/README.md): "id" clicks the element, ".class" the
    /// first element with the class, "id .class" the first such element
    /// under the id, "id=text" types text into the field; "_" waits and
    /// "scroll:<name>" is a shell's own, so neither sends anything, nor does
    /// "end=<selector>" (the page scrolled to its end: AppDelegate's).
    func previewStep(_ entry: String) {
        if entry.isEmpty || entry == "_" || entry.hasPrefix("scroll:") || entry.hasPrefix("end=") {
            return
        }
        if let eq = entry.firstIndex(of: "=") {
            let field = String(entry[..<eq])
            if !field.contains(" ") && !field.contains(".") {
                let value = String(entry[entry.index(after: eq)...])
                if let n = document[field] {
                    input(n, value: value, selectionStart: value.utf16.count)
                }
                return
            }
        }
        if let space = entry.firstIndex(of: " ") {
            let cls = entry[entry.index(after: space)...].drop { $0 == "." }
            if let n = document[String(entry[..<space])]?.findClass(String(cls)) {
                click(n)
            }
            return
        }
        if entry.hasPrefix(".") {
            if let n = document.root?.findClass(String(entry.dropFirst())) {
                click(n)
            }
            return
        }
        click(id: entry)
    }

    func input(_ node: UiNode, value: String, selectionStart: Int? = nil) {
        var e: [String: Any] = ["type": "input", "nid": node.nid, "value": value]
        if let selectionStart {
            e["selectionStart"] = selectionStart
        }
        send(e)
    }

    func change(_ node: UiNode, value: String) {
        send(["type": "change", "nid": node.nid, "value": value])
    }

    /// A key the user pressed, by its DOM name ("Enter", "Escape", "ArrowDown"…). Nil node = the focused element.
    func keyDown(_ node: UiNode?, key: String) {
        send(["type": "keydown", "nid": node?.nid ?? 0, "key": key])
    }

    func focus(_ node: UiNode?) { send(["type": "focus", "nid": node?.nid ?? 0]) }

    func pointerDown(_ node: UiNode, x: Double, y: Double) {
        send(["type": "pointerdown", "nid": node.nid, "clientX": x, "clientY": y])
    }

    func pointerEnter(_ node: UiNode) { send(["type": "pointerenter", "nid": node.nid]) }

    func pointerMove(x: Double, y: Double) { send(["type": "pointermove", "clientX": x, "clientY": y]) }

    func scroll(_ node: UiNode, geometry: UiGeometry) {
        send(["type": "scroll", "nid": node.nid, "geometry": geometry.json])
    }

    func geometry(_ layout: [Int64: UiGeometry]) {
        var m: [String: Any] = [:]
        for (nid, g) in layout {
            m[String(nid)] = g.json
        }
        send(["type": "geometry", "layout": m])
    }

    func visible(_ nids: [Int64]) { send(["type": "visible", "nids": nids]) }

    func visibility(hidden: Bool) { send(["type": "visibility", "hidden": hidden]) }

    func windowFocus() { send(["type": "windowFocus"]) }
}
