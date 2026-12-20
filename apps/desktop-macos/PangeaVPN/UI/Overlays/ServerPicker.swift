import AppKit
import SwiftUI

/// #serverPickerOverlay: the full region list, as the region style lays it
/// out. Classic (and tiles, which restyles only the hero) fills the window
/// and slides in from the end edge (translateX(100%) to 0, 250ms) when
/// .visible.
struct ServerPickerOverlay: View {
    let doc: UiDocument
    let overlay: UiNode
    @Environment(\.look) private var look
    @Environment(ScrollBridge.self) private var scroll
    @State private var appeared = false

    var body: some View {
        panel
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(look.p.bgBase.color)
            .opacity(appeared ? 1 : 0)
            .offset(x: appeared ? 0 : (look.rtl ? -640 : 640))
            .onAppear {
                withAnimation(.easeInOut(duration: 0.25)) { appeared = true }
            }
            // role="dialog", named by its aria-label.
            .domGroup(overlay)
    }

    /// The header over the scrolling list.
    private var panel: some View {
        VStack(spacing: 0) {
            PickerHeader(doc: doc, header: overlay.findClass("server-picker-overlay-header"))
            if let list = doc["serverPickerOverlayList"] {
                ScrollViewReader { proxy in
                    ScrollView(.vertical) {
                        PickerList(list: list)
                            .padding(listPadding)
                    }
                    // As the settings pane: AppKit's legacy scroller (shown
                    // when the system setting is "always") takes 15px from
                    // the rows; the renderer's list gave its bar none.
                    .scrollIndicators(.never)
                    .onChange(of: scroll.serial) { _, _ in
                        if scroll.toTop, scroll.container == "serverPickerOverlayList" {
                            withAnimation { proxy.scrollTo("picker-top", anchor: .top) }
                        } else if let key = scroll.anchor {
                            withAnimation { proxy.scrollTo(key, anchor: .center) }
                        }
                    }
                }
            }
        }
    }

    /// .server-picker-overlay-list's padding, physical as CSS's is.
    private var listPadding: EdgeInsets {
        switch look.region {
        default: return look.insets(14, 6, 22, 18)
        }
    }
}

/// .server-picker-overlay-header: the title and the close button,
/// space-between, gap 12px, padding 20px 24px over a 1px rule.
struct PickerHeader: View {
    let doc: UiDocument
    let header: UiNode?
    @Environment(\.look) private var look

    private var titleNode: UiNode? { header?.findClass("server-picker-overlay-title") }

    var body: some View {
        let p = look.p
        HStack(spacing: 12) {
            CSSText(titleNode?.textContent ?? "", Fonts.bodyNS(17.6, .semibold), p.textPrimary.color)
                .domText(titleNode)
            Spacer(minLength: 0)
            close(size: 36)
        }
        .padding(.vertical, 20)
        .padding(.horizontal, 24)
        // border-bottom: 1px takes its room (77px, not 76).
        .padding(.bottom, 1)
        .overlay(alignment: .bottom) {
            Rectangle().fill(p.border.color).frame(height: 1)
        }
    }

    /// .server-picker-overlay-close: an accent circle (the base rule for
    /// buttons makes it one, whatever the style says of its radius) with
    /// the two 14x2 bars of its ::before and ::after.
    @ViewBuilder
    private func close(size: CGFloat, fill: RGBA? = nil, bars: RGBA? = nil) -> some View {
        if let node = doc["serverPickerOverlayCloseBtn"] {
            CloseButton(node: node, size: size, fill: fill, bars: bars)
        }
    }
}

/// The list: group headings, then groups of rows and expandable regions.
struct PickerList: View {
    let list: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let children = list.elements.filter { $0.shown }
        VStack(alignment: .leading, spacing: 0) {
            Color.clear.frame(height: 0).id("picker-top")
            ForEach(Array(children.enumerated()), id: \.element.nid) { i, child in
                if child.has("region-group-heading") {
                    GroupHeading(node: child, afterGroup: i > 0 && children[i - 1].has("region-group"))
                } else if child.has("region-group") {
                    RegionGroup(group: child)
                } else if child.has("region-row") || child.has("region-wrap") {
                    PickerItem(item: child)
                        .padding(.bottom, 8)
                } else {
                    DomElement(node: child, alignment: .leading)
                }
            }
        }
    }
}

/// .region-group-heading: 0.53rem, bold, tracked, uppercase, muted; 8px
/// above its group and 16px under the group before it.
struct GroupHeading: View {
    let node: UiNode
    let afterGroup: Bool
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        CSSText(node.textContent, Fonts.bodyNS(8.48, .bold), p.textMuted.color, tracking: 8.48 * 0.15, uppercase: true)
            .padding(.top, afterGroup ? 16 : 0)
            .padding(.bottom, 8)
    }
}

/// .region-group: its rows and expandable regions, 8px apart.
struct RegionGroup: View {
    let group: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let items = group.elements.filter { $0.shown }
        VStack(spacing: 8) {
            ForEach(items, id: \.nid) { item in
                PickerItem(item: item)
            }
        }
    }
}

/// A plain region row, or a .region-wrap: the row with its expand button,
/// then the region's servers when open.
struct PickerItem: View {
    let item: UiNode
    @Environment(\.look) private var look
    @State private var hover = false

    var body: some View {
        if item.has("region-row") {
            RegionRow(row: item, place: .picker)
                .id(item.key)
        } else if item.has("region-wrap") {
            wrap
                .onHover { hover = $0 }
                .cssTransition(hover, 0.14)
                .id(item.key)
        }
    }

    private var current: Bool { item.attr("data-current") == "true" }
    private var head: UiNode? { item.findClass("region-head") }
    private var nodes: UiNode? {
        guard let nodes = item.findClass("region-nodes"), nodes.shown else { return nil }
        return nodes
    }

    /// The head: the row, then the chevron stretched to its height.
    private var headLine: some View {
        HStack(spacing: 0) {
            if let row = head?.findClass("region-row") {
                RegionRow(row: row, place: .head)
                    .id(row.key)
            }
            if let expand = head?.findClass("region-expand") {
                RegionExpand(node: expand)
            }
        }
        .fixedSize(horizontal: false, vertical: true)
    }

    /// Classic: radius 12, a 1px border (grey on hover, the accent on the
    /// current region's), the surface or the accent's glow; the servers
    /// under a hairline.
    private var wrap: some View {
        let p = look.p
        return VStack(spacing: 0) {
            headLine
            if let nodes {
                RegionNodes(nodes: nodes)
            }
        }
        // The 1px CSS border's room (strokeBorder takes none).
        .padding(1)
        .background(RoundedRectangle(cornerRadius: 12).fill((current ? look.accentGlow : p.bgSurface).color))
        .overlay(RoundedRectangle(cornerRadius: 12)
            .strokeBorder((current ? look.accent : (hover ? p.textMuted : p.borderSubtle)).color, lineWidth: 1))
        .clipShape(RoundedRectangle(cornerRadius: 12))
    }
}

/// .region-nodes: a region's servers, padding 4px 12px 10px under a
/// hairline.
struct RegionNodes: View {
    let nodes: UiNode
    @Environment(\.look) private var look

    private var items: [UiNode] { nodes.elements.filter { $0.has("region-node") && $0.shown } }

    var body: some View {
        let p = look.p
        VStack(spacing: 0) {
            ForEach(items, id: \.nid) { node in
                RegionNodeRow(node: node)
            }
        }
        .padding(EdgeInsets(top: 4, leading: 12, bottom: 10, trailing: 12))
        .overlay(alignment: .top) {
            Rectangle().fill(p.borderSubtle.color).frame(height: 1)
        }
    }
}

/// .region-expand: a 42px column with a hairline before it, the chevron
/// turning over when expanded.
struct RegionExpand: View {
    let node: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        let expanded = node.attr("aria-expanded") == "true"
        NodeButton(node) { hover in
            NodeIcon(node: node, size: 15, color: (hover ? look.accent : p.textMuted).color)
                .rotationEffect(.degrees(expanded ? 180 : 0))
                .animation(.timingCurve(0.32, 0.72, 0, 1, duration: 0.2), value: expanded)
                .frame(width: 42)
                .frame(maxHeight: .infinity)
                .background(hover ? p.bgElevated.color : Color.clear)
                .overlay(alignment: .leading) {
                    Rectangle().fill(p.borderSubtle.color).frame(width: 1)
                }
                .cssTransition(hover, 0.14)
        }
    }
}

/// .region-node: one server of a region: its id, the "Best" (or "Pinned")
/// badge, and its load, pushed to the end by margin-left: auto (which,
/// physical, leaves the load by the badge under dir="rtl"). Padding 8px,
/// radius 8, the elevated fill and the primary ink on hover.
struct RegionNodeRow: View {
    let node: UiNode
    @Environment(\.look) private var look

    private var load: UiNode? { node.findClass("server-picker-overlay-item-load") }

    var body: some View {
        let p = look.p
        NodeButton(node) { hover in
            line(hover: hover, load: .classic)
                .padding(8)
                .background(RoundedRectangle(cornerRadius: 8).fill(hover ? p.bgElevated.color : .clear))
                .cssTransition(hover, 0.14)
        }
    }

    /// The id, the badge and the load, 9px apart.
    private func line(hover: Bool, load kind: LoadMeter.Kind, badgeRadius: CGFloat = 4) -> some View {
        let p = look.p
        return HStack(spacing: 0) {
            CSSText(node.findClass("region-node-id")?.textContent ?? "", Fonts.monoNS(11.2),
                    (hover ? p.textPrimary : p.textSecondary).color)
            if let badge = node.findClass("region-node-badge") {
                // padding 1px 5px inside a 1px accent border.
                CSSText(badge.textContent, Fonts.bodyNS(8, .bold), look.accent.color, tracking: 8 * 0.11, uppercase: true)
                    .fixedSize()
                    .padding(.vertical, 2)
                    .padding(.horizontal, 6)
                    .overlay(RoundedRectangle(cornerRadius: badgeRadius).strokeBorder(look.accent.color, lineWidth: 1))
                    .padding(.leading, 9)
            }
            if let meter = load {
                if look.rtl {
                    LoadMeter(load: meter, kind: kind)
                        .padding(.leading, 9)
                    Spacer(minLength: 0)
                } else {
                    Spacer(minLength: 9)
                    LoadMeter(load: meter, kind: kind)
                }
            } else {
                Spacer(minLength: 0)
            }
        }
    }
}
