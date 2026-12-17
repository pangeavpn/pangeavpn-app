import AppKit
import SwiftUI

// The excluded-apps picker (#splitTunnelPane), as split.go builds it: the
// head pinned over the pane's scroll (the back button and the search), the
// picker's standing note, #splitTunnelList's groups and rows, then "Find
// another app…" and the hints (SettingsBlock). The presenter learns from
// layout what its IntersectionObservers saw in the renderer (SplitSeen).

/// .split-pane-top: position: sticky at the pane's top, on the page's
/// background (padding 14px 18px 8px, 6px over what scrolls under it): the
/// subpane head, then the search 6px below it. SettingsPane draws it above
/// the scroll, where a sticky head that comes first always sits.
struct SplitPaneTop: View {
    let top: UiNode
    @Environment(\.look) private var look

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if let head = top.findClass("subpane-head") {
                SubpaneHead(head: head)
            }
            if let search = top.findTag("input"), search.shown {
                SettingsInput(node: search)
                    .padding(.top, 6)
            }
        }
        .padding(EdgeInsets(top: 14, leading: 18, bottom: 8, trailing: 18))
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(look.p.bgBase.color)
    }
}

/// .split-pane-note: the picker's standing note (split tunnelling is off;
/// apps cannot be excluded here) in its tone's colour, with Turn on while it
/// is off. 0.78rem at 1.4, 10px between, 8px under it.
struct SplitPaneNote: View {
    let note: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let text = note.findClass("split-note")
        HStack(alignment: .center, spacing: 10) {
            if let text, !text.textContent.isEmpty {
                CSSText(text.textContent, Fonts.bodyNS(12.48), splitTone(text, look, base: look.p.textPrimary).color,
                        lineHeight: cssLineHeight(12.48, 1.4), lines: nil)
                    .domText(text)
            }
            if let button = note.findTag("button"), button.shown {
                InlineButton(node: button)
                    .fixedSize()
            }
            Spacer(minLength: 0)
        }
        .padding(.bottom, 8)
    }
}

/// .split-note / .split-app-note's [data-tone]: warning or danger, else `base`.
func splitTone(_ n: UiNode?, _ look: Look, base: RGBA) -> RGBA {
    switch n?.attr("data-tone") {
    case "warn": return look.p.warning
    case "error": return look.p.danger
    default: return base
    }
}

/// #splitTunnelList (.split-list): a column 6px apart of drawSplitList's
/// children in its order: group titles, the loading and empty lines, and a
/// row per app.
struct SplitList: View {
    let list: UiNode
    @Environment(\.look) private var look
    @Environment(\.splitSeen) private var seen

    var body: some View {
        let p = look.p
        let children = list.elements.filter { $0.shown }
        let rows = children.filter { $0.has("split-app-row") }.map(\.nid)
        VStack(alignment: .leading, spacing: 6) {
            ForEach(children, id: \.nid) { el in
                if el.has("split-app-row") {
                    SplitAppRow(row: el)
                } else if el.has("split-group-title") {
                    // margin 6px 2px 0; 0.68rem/600, 0.06em, uppercase, muted.
                    CSSText(el.textContent, Fonts.bodyNS(10.88, .semibold), p.textMuted.color, tracking: 10.88 * 0.06, uppercase: true)
                        .truncationMode(.tail)
                        .padding(EdgeInsets(top: 6, leading: 2, bottom: 0, trailing: 2))
                        .domText(el)
                } else if el.has("split-empty") {
                    // A 14px spinner while it works, 8px, then the line;
                    // margin 0 2px 2px, 0.78rem at 1.4, muted.
                    HStack(spacing: 8) {
                        if el.findClass("spinner") != nil {
                            Spinner()
                        }
                        CSSText(el.textContent.trimmingCharacters(in: .whitespacesAndNewlines), Fonts.bodyNS(12.48), p.textMuted.color,
                                lineHeight: cssLineHeight(12.48, 1.4), lines: nil)
                    }
                    .padding(EdgeInsets(top: 0, leading: 2, bottom: 2, trailing: 2))
                    .domText(el)
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        // role="group", named by the pane's title.
        .domGroup(list)
        .onChange(of: rows, initial: true) { _, now in
            seen?.keep(now)
        }
    }
}

/// .option-row.option-row-toggle.split-app-row: one app, as split.go's
/// splitRowFor builds it and syncSplitRow keeps it: the icon (the app's own
/// once the presenter has fetched it, else the app or folder glyph), the
/// name with its folder badge, the path in mono (trimmed from the middle by
/// the presenter to the room the row reports), the note and the switch.
/// padding 8px 12px inside the 1px hairline (accent while switched on,
/// danger while the service turned it down), radius 12, bg-surface,
/// bg-elevated on hover. The row is the switch's <label> to a click and to
/// a screen reader, as the transport options are.
struct SplitAppRow: View {
    let row: UiNode
    @Environment(\.look) private var look
    @Environment(\.splitSeen) private var seen

    var body: some View {
        let p = look.p
        let toggle = row.find { $0.tag == "input" && $0.has("toggle-switch") }
        let on = toggle?.checked ?? false
        let invalid = toggle?.attr("aria-invalid") == "true"
        let badge = row.findClass("split-badge")
        let path = row.findClass("split-app-path")
        let note = row.findClass("split-app-note")
        let nid = row.nid
        NodeButton(toggle) { hover in
            HStack(spacing: 12) {
                SplitAppIcon(cell: row.findClass("split-app-icon"))
                VStack(alignment: .leading, spacing: 0) {
                    // .option-title-line: the name shrinks (ellipsis), the badge stays whole after it.
                    HStack(spacing: 6) {
                        CSSText(row.findClass("split-app-name")?.textContent ?? "", Fonts.bodyNS(13.6, .semibold), p.textPrimary.color)
                            .truncationMode(.tail)
                        if let badge {
                            // padding 1px 6px, a pill, bg-elevated, text-secondary, 0.62rem/600.
                            CSSText(badge.textContent, Fonts.bodyNS(9.92, .semibold), p.textSecondary.color)
                                .fixedSize()
                                .padding(.vertical, 1)
                                .padding(.horizontal, 6)
                                .background(Capsule().fill(p.bgElevated.color))
                                .help(badge.attr("title") ?? "")
                        }
                    }
                    if let path {
                        // margin-top 2px, mono 0.66rem at 1.4, one line, left to right in every language.
                        CSSText(path.textContent, Fonts.monoNS(10.56), p.textMuted.color, lineHeight: cssLineHeight(10.56, 1.4))
                            .truncationMode(.tail)
                            .environment(\.layoutDirection, .leftToRight)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .help(path.attr("title") ?? "")
                            .padding(.top, 2)
                            .background(GeometryReader { g in
                                let width = g.size.width
                                Color.clear
                                    .onAppear { seen?.room(nid, path: path, width: width) }
                                    .onChange(of: width) { _, next in seen?.room(nid, path: path, width: next) }
                            })
                    }
                    if let note, note.shown, !note.textContent.isEmpty {
                        // margin-top 3px, 0.74rem at 1.35, muted (warning, danger by tone).
                        CSSText(note.textContent, Fonts.bodyNS(11.84), splitTone(note, look, base: p.textMuted).color,
                                lineHeight: cssLineHeight(11.84, 1.35), lines: nil)
                            .padding(.top, 3)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                ToggleSwitch(on: on)
                    .opacity(toggle?.disabled == true ? 0.5 : 1)
            }
            .padding(.vertical, 9)
            .padding(.horizontal, 13)
            .background(RoundedRectangle(cornerRadius: 12).fill((hover ? p.bgElevated : p.bgSurface).color))
            .overlay(RoundedRectangle(cornerRadius: 12).strokeBorder((invalid ? p.danger : (on ? look.accent : p.borderSubtle)).color, lineWidth: 1))
            .cssTransition(hover, 0.14)
        }
        .background(GeometryReader { g in
            let frame = g.frame(in: .named(SplitSeen.space))
            Color.clear
                .onAppear { seen?.place(nid, frame) }
                .onChange(of: frame) { _, next in seen?.place(nid, next) }
        })
    }
}

/// .split-app-icon: a 24px cell, text-muted. It holds the app's own icon
/// (an <img> with a data URL, 24px, contained) or the app or folder glyph
/// (an <svg>, 20px). An icon that does not decode leaves the app glyph, as
/// the img's error handler does in the renderer.
struct SplitAppIcon: View {
    let cell: UiNode?
    @Environment(\.look) private var look

    var body: some View {
        let muted = look.p.textMuted.color
        Group {
            if let img = cell?.findTag("img") {
                if let image = SplitIcons.image(img.attr("src") ?? "") {
                    Image(nsImage: image)
                        .resizable()
                        .interpolation(.high)
                        .aspectRatio(contentMode: .fit)
                        .frame(width: 24, height: 24)
                } else {
                    SvgView(SvgParser.drawing(markup: SplitIcons.appGlyph), color: muted)
                        .frame(width: 20, height: 20)
                }
            } else {
                NodeIcon(node: cell, size: 20, color: muted)
            }
        }
        .frame(width: 24, height: 24)
    }
}

/// Decoded icons by data URL: each visit to the picker makes its rows
/// anew, and the same few dozen icons come back every time.
enum SplitIcons {
    private static var decoded: [String: NSImage] = [:]
    private static var failed: Set<String> = []

    /// split.go's splitAppGlyph.
    static let appGlyph = "<svg viewBox=\"0 0 24 24\" fill=\"none\" stroke=\"currentColor\" stroke-width=\"1.6\" "
        + "stroke-linecap=\"round\" stroke-linejoin=\"round\"><rect x=\"3.5\" y=\"4.5\" width=\"17\" height=\"15\" rx=\"3\"/>"
        + "<path d=\"M3.5 9h17\"/><path d=\"M7 6.8h.01M9.5 6.8h.01\"/></svg>"

    static func image(_ src: String) -> NSImage? {
        if let hit = decoded[src] {
            return hit
        }
        if failed.contains(src) {
            return nil
        }
        guard src.hasPrefix("data:image/"), let comma = src.firstIndex(of: ","),
              src[..<comma].hasSuffix(";base64"),
              let data = Data(base64Encoded: String(src[src.index(after: comma)...])),
              let image = NSImage(data: data), image.isValid
        else {
            ShellLog.write("split: an app icon did not decode (\(src.prefix(32))…)")
            failed.insert(src)
            return nil
        }
        if decoded.count >= 512 {
            decoded.removeAll()
        }
        decoded[src] = image
        return image
    }
}

/// What index.ts's IntersectionObservers saw in the renderer, which the
/// presenter's stand-ins (desktopcore/ui/split.go) learn from the shell,
/// for one settings pane:
///
/// - #settingsPane: the split tunnelling section coming into view, each
///   time it does (the observer has the pane for its root and no margin);
///   the presenter starts the app scan before the picker opens.
/// - #splitTunnelPane: each row of the excluded-apps list coming within
///   48px of the view (the list observer's rootMargin, "48px 0px"), once
///   while the presenter keeps its element. Before the rows, it sends the
///   room each one's path has (clientWidth, the copy column's width)
///   against the whole path's width in its font (scrollWidth), which
///   fitSplitPath trims the path to; the presenter then fetches the rows'
///   icons.
///
/// Not observed by views: frames move with every scrolled frame.
final class SplitSeen {
    /// The pane's scroll view's coordinate space.
    static let space = "settingsPaneScroll"
    static let rootMargin: CGFloat = 48

    private weak var session: UiSession?
    private var view: CGFloat = 0
    private var frames: [Int64: CGRect] = [:]
    private var rooms: [Int64: (path: Int64, client: CGFloat, scroll: CGFloat)] = [:]
    private var reported: Set<Int64> = []
    private var order: [Int64] = []
    private var queued = false
    private var sectionNid: Int64 = 0
    private var sectionFrame: CGRect?
    private var sectionIn = false

    func attach(_ session: UiSession) {
        self.session = session
        checkSection()
        queue()
    }

    /// The pane's visible height.
    func viewport(_ height: CGFloat) {
        if height != view {
            view = height
            checkSection()
            queue()
        }
    }

    /// The split tunnelling section's box in the pane's view.
    func section(_ nid: Int64, _ frame: CGRect) {
        sectionNid = nid
        sectionFrame = frame
        checkSection()
    }

    private func checkSection() {
        guard let frame = sectionFrame, let session else { return }
        let inView = view > 0 && frame.height > 0 && frame.minY < view && frame.maxY > 0
        if inView && !sectionIn {
            session.visible([sectionNid])
        }
        sectionIn = inView
    }

    /// A row's box in the pane's view.
    func place(_ row: Int64, _ frame: CGRect) {
        if reported.contains(row) {
            return
        }
        frames[row] = frame
        queue()
    }

    /// A row's path: the room it has, and the whole path's width.
    func room(_ row: Int64, path: UiNode, width: CGFloat) {
        let full = path.attr("data-full") ?? path.textContent
        let whole = (full as NSString).size(withAttributes: [.font: Fonts.monoNS(10.56)]).width
        // Whole pixels, as Chromium gives clientWidth and scrollWidth.
        rooms[row] = (path.nid, width.rounded(), whole.rounded())
        queue()
    }

    /// The rows the list holds now, in its order: one that left it (a
    /// search, the next visit) is seen anew when it comes back.
    func keep(_ rows: [Int64]) {
        order = rows
        let live = Set(rows)
        reported = reported.intersection(live)
        frames = frames.filter { live.contains($0.key) }
        rooms = rooms.filter { live.contains($0.key) }
        queue()
    }

    // After this layout pass, when every row has said where it is.
    private func queue() {
        if queued {
            return
        }
        queued = true
        DispatchQueue.main.async { [weak self] in
            self?.queued = false
            self?.check()
        }
    }

    private func check() {
        guard let session, view > 0 else { return }
        var seen: [Int64] = []
        var layout: [Int64: UiGeometry] = [:]
        for row in order where !reported.contains(row) {
            guard let f = frames[row], f.height > 0, let room = rooms[row], room.client > 0,
                  f.maxY >= -Self.rootMargin, f.minY <= view + Self.rootMargin
            else { continue }
            reported.insert(row)
            seen.append(row)
            var g = UiGeometry(top: 0, bottom: 0, left: 0, right: 0)
            g.clientWidth = room.client
            g.scrollWidth = room.scroll
            layout[room.path] = g
        }
        if seen.isEmpty {
            return
        }
        // In this order on one queue (UiSession.send): the room first.
        session.geometry(layout)
        session.visible(seen)
    }
}

private struct SplitSeenKey: EnvironmentKey {
    static let defaultValue: SplitSeen? = nil
}

extension EnvironmentValues {
    /// The excluded-apps picker's tracker, set by its pane.
    var splitSeen: SplitSeen? {
        get { self[SplitSeenKey.self] }
        set { self[SplitSeenKey.self] = newValue }
    }
}
