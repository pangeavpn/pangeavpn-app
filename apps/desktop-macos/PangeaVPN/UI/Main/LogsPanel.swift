import SwiftUI

/// #logsSection (.panel.logs-panel.collapsible): the logs, shown below the
/// stage once verbose errors are on (five clicks on the version). The
/// toggle row folds the content away; index.ts sets .is-open.
struct LogsPanel: View {
    let doc: UiDocument
    let section: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        let open = section.has("is-open")
        VStack(alignment: .leading, spacing: 0) {
            if let toggle = section.findClass("collapse-toggle") {
                // .collapse-toggle: the whole row, padding 2px 0, no border;
                // the title at 0.85rem/600 and the arrow (1rem, muted) apart.
                NodeButton(toggle) { _ in
                    HStack(spacing: 10) {
                        CSSText(toggle.elements.first { !$0.has("collapse-arrow") }?.textContent ?? "",
                                Fonts.bodyNS(13.6, .semibold), p.textPrimary.color)
                        Spacer(minLength: 0)
                        CSSText(toggle.findClass("collapse-arrow")?.textContent ?? "", Fonts.bodyNS(16, .semibold), p.textMuted.color)
                            .rotationEffect(.degrees(open ? 180 : 0))
                            .animation(.easeInOut(duration: 0.25), value: open)
                    }
                    .padding(.vertical, 2)
                    .frame(maxWidth: .infinity)
                }
            }
            if open {
                // .collapse-content, open: padding-top 12px.
                VStack(alignment: .leading, spacing: 0) {
                    if let actions = section.findClass("logs-actions") {
                        // .logs-actions: a wrapping row, gap 6px, 8px under
                        // it; .btn-ghost at 0.78rem with padding 6px 10px.
                        FlowLayout(spacing: 6) {
                            ForEach(actions.elements.filter { $0.shown }, id: \.nid) { button in
                                GhostButton(node: button, fontSize: 12.48, inset: CGSize(width: 11, height: 7))
                            }
                        }
                        .padding(.bottom, 8)
                    }
                    if let logs = doc["logs"] {
                        LogsText(node: logs)
                    }
                }
                .padding(.top, 12)
                .transition(.opacity)
            }
        }
        // .collapsible's 12px 16px inside .panel's 1px border.
        .padding(.vertical, 13)
        .padding(.horizontal, 17)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: 20).fill(p.bgSurface.alpha(0.45).color))
        .cssBorder(p.border.alpha(0.3).color, radius: 20)
        .animation(.easeInOut(duration: 0.25), value: open)
    }
}

/// #logs (.logs): the lines as index.ts joins them, pre-wrap, in the
/// mono face at 0.78rem/1.45 on the logs colours; as tall as its text
/// between 200 and 320px, scrolling beyond that. index.ts reads its scroll
/// position to follow the tail only while the reader is at it, so the
/// position is reported, and its scrollTop request (always the scroll
/// height) goes to the end.
struct LogsText: View {
    let node: UiNode
    @Environment(\.look) private var look
    @Environment(UiSession.self) private var session
    @Environment(ScrollBridge.self) private var scroll
    @State private var metrics = LogsScroll()

    private static let minHeight: CGFloat = 200
    private static let maxHeight: CGFloat = 320

    var body: some View {
        let font = Fonts.monoNS(12.48)
        let height = min(max(metrics.content, Self.minHeight), Self.maxHeight)
        ScrollViewReader { proxy in
            ScrollView(.vertical) {
                VStack(spacing: 0) {
                    CSSText(node.textContent, font, look.p.logsText.color, lineHeight: cssLineHeight(12.48, 1.45), lines: nil,
                            selectable: true)
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(10)
                    Color.clear.frame(height: 0).id("logs-end")
                }
                .background(GeometryReader { g in
                    let now = LogsScroll(top: -g.frame(in: .named("logs")).minY, content: g.size.height)
                    Color.clear
                        .onAppear { report(now) }
                        .onChange(of: now) { _, next in report(next) }
                })
            }
            .coordinateSpace(name: "logs")
            .frame(height: height)
            .background(RoundedRectangle(cornerRadius: 14).fill(look.p.logsBg.color))
            .clipShape(RoundedRectangle(cornerRadius: 14))
            .onChange(of: scroll.serial) { _, _ in
                if scroll.toTop, scroll.container == node.id {
                    proxy.scrollTo("logs-end", anchor: .bottom)
                }
            }
        }
    }

    /// el.scrollTop, scrollHeight and clientHeight, as index.ts reads them.
    private func report(_ next: LogsScroll) {
        metrics = next
        let client = min(max(next.content, Self.minHeight), Self.maxHeight)
        var g = UiGeometry(top: 0, bottom: 0, left: 0, right: 0)
        g.scrollTop = max(0, next.top)
        g.scrollHeight = max(next.content, client)
        g.clientHeight = client
        session.scroll(node, geometry: g)
    }
}

struct LogsScroll: Equatable {
    var top: CGFloat = 0
    var content: CGFloat = 0
}
