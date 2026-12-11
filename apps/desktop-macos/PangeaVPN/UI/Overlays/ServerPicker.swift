import AppKit
import SwiftUI

/// #serverPickerOverlay: the full-window region list. It slides in from
/// the end edge (translateX(100%) to 0, 250ms) when .visible.
struct ServerPickerOverlay: View {
    let doc: UiDocument
    let overlay: UiNode
    @Environment(\.look) private var look
    @Environment(ScrollBridge.self) private var scroll
    @State private var appeared = false

    var body: some View {
        let p = look.p
        let header = overlay.findClass("server-picker-overlay-header")
        VStack(spacing: 0) {
            HStack(spacing: 12) {
                CSSText(header?.findClass("server-picker-overlay-title")?.textContent ?? "", Fonts.bodyNS(17.6, .semibold), p.textPrimary.color)
                    .domText(header?.findClass("server-picker-overlay-title"))
                Spacer(minLength: 0)
                if let close = doc["serverPickerOverlayCloseBtn"] {
                    CloseButton(node: close).scaleEffect(36.0 / 32.0).frame(width: 36, height: 36)
                }
            }
            .padding(.vertical, 20)
            .padding(.horizontal, 24)
            // border-bottom: 1px takes its room (77px, not 76).
            .padding(.bottom, 1)
            .overlay(alignment: .bottom) {
                Rectangle().fill(p.border.color).frame(height: 1)
            }

            if let list = doc["serverPickerOverlayList"] {
                ScrollViewReader { proxy in
                    ScrollView(.vertical) {
                        PickerList(list: list)
                            .padding(EdgeInsets(top: 14, leading: 18, bottom: 22, trailing: 6))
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
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(p.bgBase.color)
        .opacity(appeared ? 1 : 0)
        .offset(x: appeared ? 0 : (look.rtl ? -640 : 640))
        .onAppear {
            withAnimation(.easeInOut(duration: 0.25)) { appeared = true }
        }
        // role="dialog", named by its aria-label.
        .domGroup(overlay)
    }
}

/// The list: group headings, then groups of rows and expandable regions.
struct PickerList: View {
    let list: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        let children = list.elements.filter { $0.shown }
        VStack(alignment: .leading, spacing: 0) {
            Color.clear.frame(height: 0).id("picker-top")
            ForEach(Array(children.enumerated()), id: \.element.nid) { i, child in
                if child.has("region-group-heading") {
                    CSSText(child.textContent, Fonts.bodyNS(8.48, .bold), p.textMuted.color, tracking: 8.48 * 0.15, uppercase: true)
                        .padding(.top, i > 0 && children[i - 1].has("region-group") ? 16 : 0)
                        .padding(.bottom, 8)
                } else if child.has("region-group") {
                    VStack(spacing: 8) {
                        ForEach(child.elements.filter { $0.shown }, id: \.nid) { item in
                            PickerItem(item: item)
                        }
                    }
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

/// A plain region row, or a .region-wrap: the row with its expand button,
/// then the region's servers when open.
struct PickerItem: View {
    let item: UiNode
    @Environment(\.look) private var look
    @State private var hover = false

    var body: some View {
        let p = look.p
        if item.has("region-row") {
            RegionRow(row: item, variant: .picker)
                .id(item.key)
        } else if item.has("region-wrap") {
            let current = item.attr("data-current") == "true"
            let head = item.findClass("region-head")
            VStack(spacing: 0) {
                HStack(spacing: 0) {
                    if let row = head?.findClass("region-row") {
                        RegionRow(row: row, variant: .head)
                            .id(row.key)
                    }
                    if let expand = head?.findClass("region-expand") {
                        RegionExpand(node: expand)
                    }
                }
                .fixedSize(horizontal: false, vertical: true)
                if let nodes = item.findClass("region-nodes"), nodes.shown {
                    VStack(spacing: 0) {
                        ForEach(nodes.elements.filter { $0.has("region-node") && $0.shown }, id: \.nid) { node in
                            RegionNodeRow(node: node)
                        }
                    }
                    .padding(EdgeInsets(top: 4, leading: 12, bottom: 10, trailing: 12))
                    .overlay(alignment: .top) {
                        Rectangle().fill(p.borderSubtle.color).frame(height: 1)
                    }
                }
            }
            // The 1px CSS border's room (strokeBorder takes none).
            .padding(1)
            .background(RoundedRectangle(cornerRadius: 12).fill((current ? look.accentGlow.over(p.bgSurface) : p.bgSurface).color))
            .overlay(RoundedRectangle(cornerRadius: 12)
                .strokeBorder((current ? look.accent : (hover ? p.textMuted : p.borderSubtle)).color, lineWidth: 1))
            .clipShape(RoundedRectangle(cornerRadius: 12))
            .onHover { hover = $0 }
            .cssTransition(hover, 0.14)
            .id(item.key)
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

/// .region-node: one server of a region: its id, the "Best" badge, load.
struct RegionNodeRow: View {
    let node: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        NodeButton(node) { hover in
            HStack(spacing: 9) {
                CSSText(node.findClass("region-node-id")?.textContent ?? "", Fonts.monoNS(11.2),
                        (hover ? p.textPrimary : p.textSecondary).color)
                if let badge = node.findClass("region-node-badge") {
                    CSSText(badge.textContent, Fonts.bodyNS(8, .bold), look.accent.color, tracking: 8 * 0.11, uppercase: true)
                        .padding(.vertical, 1)
                        .padding(.horizontal, 5)
                        .overlay(RoundedRectangle(cornerRadius: 4).strokeBorder(look.accent.color, lineWidth: 1))
                }
                Spacer(minLength: 0)
                if let load = node.findClass("server-picker-overlay-item-load") {
                    LoadMeter(load: load, tile: false)
                }
            }
            .padding(8)
            .background(RoundedRectangle(cornerRadius: 8).fill(hover ? p.bgElevated.color : .clear))
            .cssTransition(hover, 0.14)
        }
    }
}
