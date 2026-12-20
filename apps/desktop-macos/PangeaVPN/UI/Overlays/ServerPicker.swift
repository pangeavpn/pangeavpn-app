import AppKit
import SwiftUI

/// #serverPickerOverlay: the full region list, as the region style lays it
/// out and brings it in when .visible.
struct ServerPickerOverlay: View {
    let doc: UiDocument
    let overlay: UiNode
    @Environment(\.look) private var look
    @Environment(ScrollBridge.self) private var scroll
    @State private var appeared = false

    var body: some View {
        switch look.region {
        case .sheet: sheet
        case .drawer: drawer
        default: full
        }
    }

    /// Classic (and the styles that keep its frame) fills the window and
    /// slides in from the right (from the left under dir="rtl"),
    /// translateX(100%) to 0, fading in, 250ms.
    private var full: some View {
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

    /// Sheet: a bottom sheet 84% of the window high, its top corners
    /// rounded 22px, rising from below (translateY(100%) to 0, 340ms on
    /// cubic-bezier(0.32, 0.72, 0, 1)), the same under dir="rtl".
    private var sheet: some View {
        GeometryReader { g in
            let height = g.size.height * 0.84
            ZStack(alignment: .bottom) {
                ClickSink()
                panel
                    .frame(maxWidth: .infinity)
                    .frame(height: height)
                    .background(look.p.bgBase.color)
                    .clipShape(UnevenRoundedRectangle(topLeadingRadius: 22, topTrailingRadius: 22, style: .circular))
                    .background { sheetShadows }
                    .offset(y: appeared ? 0 : height)
                    .domGroup(overlay)
            }
        }
        .onAppear {
            withAnimation(.timingCurve(0.32, 0.72, 0, 1, duration: 0.34)) { appeared = true }
        }
    }

    /// The sheet's box-shadows as their transition (340ms ease) draws
    /// them. Shown, they are the scrim (0 0 0 100vmax, black at 0.55: the
    /// window here is 640px at most) and the sheet's own shadow (0 -10px
    /// 40px, black at 0.5); hidden, the own shadow alone. The lists pair
    /// up from the start, so the own shadow grows into the scrim (its
    /// spread to 100vmax, its corners' radius with it, its blur and
    /// offset to nothing) while a second own shadow comes in under it.
    private var sheetShadows: some View {
        let spread: CGFloat = appeared ? 640 : 0
        return ZStack {
            UnevenRoundedRectangle(topLeadingRadius: 22 + spread, topTrailingRadius: 22 + spread, style: .circular)
                .fill(Color.black.opacity(appeared ? 0.55 : 0.5))
                .padding(-spread)
                .blur(radius: appeared ? 0 : 20)
                .offset(y: appeared ? 0 : -10)
            UnevenRoundedRectangle(topLeadingRadius: 22, topTrailingRadius: 22, style: .circular)
                .fill(look.p.bgBase.color)
                .shadow(color: Color.black.opacity(0.5), radius: 20, x: 0, y: -10)
                .opacity(appeared ? 1 : 0)
        }
        .animation(.timingCurve(0.25, 0.1, 0.25, 1, duration: 0.34), value: appeared)
        .allowsHitTesting(false)
        .accessibilityHidden(true)
    }

    /// Drawer: a 380px panel on the right (on the right under dir="rtl"
    /// too: left: auto), 1px rule on its left, sliding in from beyond the
    /// right edge (translateX(100%) to 0; under dir="rtl" -100%, from the
    /// left), 300ms on cubic-bezier(0.32, 0.72, 0, 1), opaque throughout.
    private var drawer: some View {
        ZStack(alignment: look.rtl ? .leading : .trailing) {
            ClickSink()
            panel
                .frame(width: 379)
                .frame(maxHeight: .infinity)
                .padding(look.left, 1)
                .background(look.p.bgBase.color)
                .overlay(alignment: look.rtl ? .trailing : .leading) {
                    Rectangle().fill(look.p.border.color).frame(width: 1)
                }
                .background { drawerShadows }
                .offset(x: appeared ? 0 : (look.rtl ? -380 : 380))
                .domGroup(overlay)
        }
        .onAppear {
            withAnimation(.timingCurve(0.32, 0.72, 0, 1, duration: 0.3)) { appeared = true }
        }
    }

    /// The drawer's box-shadows as their transition (300ms ease) draws
    /// them: from none to the scrim (0 0 0 100vmax, black at 0.45) and its
    /// own shadow (-20px 0 50px, black at 0.4). The scrim's spread grows
    /// from the panel with its colour; the shadow is faded in.
    private var drawerShadows: some View {
        ZStack {
            Rectangle()
                .fill(Color.black.opacity(appeared ? 0.45 : 0))
                .padding(appeared ? -640 : 0)
            Rectangle()
                .fill(Color.black)
                .shadow(color: Color.black.opacity(0.4), radius: 25, x: -20, y: 0)
                .opacity(appeared ? 1 : 0)
        }
        .animation(.timingCurve(0.25, 0.1, 0.25, 1, duration: 0.3), value: appeared)
        .allowsHitTesting(false)
        .accessibilityHidden(true)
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
        case .ledger: return look.insets(8, 24, 24, 24)
        case .chips: return look.insets(10, 40, 30, 40)
        case .sheet: return look.insets(8, 22, 30, 22)
        case .poster: return look.insets(12, 22, 30, 28)
        case .drawer: return look.insets(10, 8, 24, 10)
        default: return look.insets(14, 6, 22, 18)
        }
    }
}

/// .server-picker-overlay-header: the title and the close button,
/// space-between, gap 12px.
struct PickerHeader: View {
    let doc: UiDocument
    let header: UiNode?
    @Environment(\.look) private var look

    private var titleNode: UiNode? { header?.findClass("server-picker-overlay-title") }
    private var title: String { titleNode?.textContent ?? "" }

    var body: some View {
        switch look.region {
        case .ledger: ledger
        case .chips: chips
        case .sheet: sheet
        case .poster: poster
        case .drawer: drawer
        default: classic
        }
    }

    /// Classic: padding 20px 24px over a 1px rule, the title 1.1rem
    /// semibold, a 36px close.
    private var classic: some View {
        HStack(spacing: 12) {
            CSSText(title, Fonts.bodyNS(17.6, .semibold), look.p.textPrimary.color)
                .domText(titleNode)
            Spacer(minLength: 0)
            close(size: 36)
        }
        .padding(.vertical, 20)
        .padding(.horizontal, 24)
        .modifier(BottomRule())
    }

    /// Ledger: padding 14px 24px over the rule, the title in uppercase
    /// mono (0.8rem, tracked 0.14em) after an accent "$ " (::before), a
    /// 28px close.
    private var ledger: some View {
        let font = Fonts.monoNS(12.8, .semibold)
        return HStack(spacing: 12) {
            HStack(spacing: 0) {
                CSSText("$ ", font, look.accent.color, tracking: 12.8 * 0.14)
                CSSText(title, font, look.p.textPrimary.color, tracking: 12.8 * 0.14, uppercase: true)
            }
            // Generated content is part of the heading's text, as
            // Chromium reads it.
            .accessibilityElement(children: .combine)
            .domText(titleNode)
            Spacer(minLength: 0)
            close(size: 28)
        }
        .padding(.vertical, 14)
        .padding(.horizontal, 24)
        .modifier(BottomRule())
    }

    /// Chips: no rule, the title (1.4rem, bold) centred with 26px above it
    /// and 20px under; the close lifted out of the row (position:
    /// absolute) to 22px from the top and the right.
    private var chips: some View {
        CSSText(title, Fonts.bodyNS(22.4, .bold), look.p.textPrimary.color)
            .domText(titleNode)
            .frame(maxWidth: .infinity)
            .padding(EdgeInsets(top: 26, leading: 24, bottom: 20, trailing: 24))
            .overlay(alignment: look.rtl ? .topLeading : .topTrailing) {
                close(size: 36)
                    .padding(.top, 22)
                    .padding(look.right, 22)
            }
    }

    /// Sheet: no rule, padding 24px 22px 8px, a 38x5 grabber (::before,
    /// the border colour, radius 3) centred 8px from the top; the title
    /// 1.3rem bold; a 30px close on the elevated fill with grey bars.
    private var sheet: some View {
        let p = look.p
        return HStack(spacing: 12) {
            CSSText(title, Fonts.bodyNS(20.8, .bold), p.textPrimary.color)
                .domText(titleNode)
            Spacer(minLength: 0)
            close(size: 30, fill: p.bgElevated, bars: p.textSecondary)
        }
        .padding(look.insets(24, 22, 8, 22))
        .overlay(alignment: .top) {
            RoundedRectangle(cornerRadius: 3)
                .fill(p.border.color)
                .frame(width: 38, height: 5)
                .padding(.top, 8)
        }
    }

    /// Poster: no rule, padding 22px 28px 6px, the title big (1.7rem,
    /// 800, tracked -0.03em), a 36px close.
    private var poster: some View {
        HStack(spacing: 12) {
            CSSText(title, Fonts.bodyNS(27.2, .heavy), look.p.textPrimary.color, tracking: 27.2 * -0.03)
                .domText(titleNode)
            Spacer(minLength: 0)
            close(size: 36)
        }
        .padding(look.insets(22, 28, 6, 28))
    }

    /// Drawer: row-reverse packed to the end, so the close (30px, on the
    /// elevated fill) comes first and the title (0.95rem) after it, 12px
    /// on; padding 16px 18px over the rule.
    private var drawer: some View {
        HStack(spacing: 12) {
            close(size: 30, fill: look.p.bgElevated)
            CSSText(title, Fonts.bodyNS(15.2, .semibold), look.p.textPrimary.color)
                .domText(titleNode)
            Spacer(minLength: 0)
        }
        .padding(.vertical, 16)
        .padding(.horizontal, 18)
        .modifier(BottomRule())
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

/// border-bottom: 1px solid var(--border), which takes its room.
private struct BottomRule: ViewModifier {
    @Environment(\.look) private var look

    func body(content: Content) -> some View {
        content
            .padding(.bottom, 1)
            .overlay(alignment: .bottom) {
                Rectangle().fill(look.p.border.color).frame(height: 1)
            }
    }
}

/// Where a sheet's or drawer's scrim is. The scrim is a box-shadow, which
/// no pointer lands on, and what is under it is inert while the picker is
/// open: a click there does nothing, and reaches nothing.
private struct ClickSink: View {
    var body: some View {
        Color.clear
            .contentShape(Rectangle())
            .onTapGesture {}
            // A place to click, not a thing to read.
            .accessibilityHidden(true)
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

/// .region-group-heading: 0.53rem, bold, tracked 0.15em, uppercase,
/// muted; 8px above its group and 16px under the group before it.
struct GroupHeading: View {
    let node: UiNode
    let afterGroup: Bool
    @Environment(\.look) private var look

    var body: some View {
        switch look.region {
        case .ledger:
            // In mono after an accent "# ", 18px under whatever is above.
            let font = Fonts.monoNS(8.48, .bold)
            HStack(spacing: 0) {
                CSSText("# ", font, look.accent.color, tracking: 8.48 * 0.15)
                text(font)
            }
            .accessibilityElement(children: .combine)
            .padding(.top, 18)
            .padding(.bottom, 8)
        case .chips:
            // Centred, 10px above it wherever it is.
            text(Fonts.bodyNS(8.48, .bold))
                .frame(maxWidth: .infinity)
                .padding(.top, 10)
                .padding(.bottom, 8)
        case .drawer:
            // 10px in from the left.
            text(Fonts.bodyNS(8.48, .bold))
                .padding(look.left, 10)
                .padding(.top, afterGroup ? 16 : 0)
                .padding(.bottom, 8)
        case .sheet:
            // 500, tracked 0.06em, 14px in from the left and 6px over its
            // group; 22px under the group before it.
            text(Fonts.bodyNS(8.48, .medium), tracking: 0.06)
                .padding(look.left, 14)
                .padding(.top, afterGroup ? 22 : 0)
                .padding(.bottom, 6)
        default:
            text(Fonts.bodyNS(8.48, .bold))
                .padding(.top, afterGroup ? 16 : 0)
                .padding(.bottom, 8)
        }
    }

    private func text(_ font: NSFont, tracking: CGFloat = 0.15) -> some View {
        CSSText(node.textContent, font, look.p.textMuted.color, tracking: font.pointSize * tracking, uppercase: true)
    }
}

/// .region-group: its rows and expandable regions, 8px apart.
struct RegionGroup: View {
    let group: UiNode
    @Environment(\.look) private var look

    private var items: [UiNode] { group.elements.filter { $0.shown } }

    var body: some View {
        switch look.region {
        case .ledger:
            // gap 0, under the columns' heads (::before and ::after).
            VStack(spacing: 0) {
                LedgerColumns()
                ForEach(items, id: \.nid) { item in
                    PickerItem(item: item)
                }
            }
        case .chips:
            // A row that wraps and centres its lines, gap 8px.
            FlowLayout(spacing: 8, center: true) {
                ForEach(items, id: \.nid) { item in
                    PickerItem(item: item)
                }
            }
        case .sheet:
            // One grouped card (radius 14, the surface), each item after
            // the first under a rule from 56px (::before).
            VStack(spacing: 0) {
                ForEach(Array(items.enumerated()), id: \.element.nid) { i, item in
                    PickerItem(item: item)
                        .overlay(alignment: .top) {
                            if i > 0 {
                                SheetRule(inset: 56)
                            }
                        }
                }
            }
            .background(RoundedRectangle(cornerRadius: 14).fill(look.p.bgSurface.color))
            .clipShape(RoundedRectangle(cornerRadius: 14))
        case .drawer:
            VStack(spacing: 1) {
                ForEach(items, id: \.nid) { item in
                    PickerItem(item: item)
                }
            }
        case .poster:
            // A grid of as many 240px-or-wider columns as fit, gap 10px.
            AutoFillGrid(minColumn: 240, spacing: 10) {
                ForEach(items, id: \.nid) { item in
                    PickerItem(item: item)
                }
            }
        default:
            VStack(spacing: 8) {
                ForEach(items, id: \.nid) { item in
                    PickerItem(item: item)
                }
            }
        }
    }
}

/// Ledger's column heads, a group's ::before and ::after: the location
/// over a 1px muted rule (padding 6px 4px 6px 16px) and, at the end, the
/// load (padding-right 44px), in 0.56rem bold mono at line-height 1,
/// tracked 0.12em, uppercase, muted. The words are the page's
/// (--region-column-location, --region-column-load).
private struct LedgerColumns: View {
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        let font = Fonts.monoNS(8.96, .bold)
        let line = cssLineHeight(8.96, 1)
        CSSText(look.regionLabels.columnLocation, font, p.textMuted.color, tracking: 8.96 * 0.12, lineHeight: line,
                uppercase: true)
            .padding(look.insets(6, 4, 6, 16))
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.bottom, 1)
            .overlay(alignment: .bottom) {
                Rectangle().fill(p.textMuted.color).frame(height: 1)
            }
            // inset-inline-end: 0, so at the start of the row under rtl.
            .overlay(alignment: .topTrailing) {
                CSSText(look.regionLabels.columnLoad, font, p.textMuted.color, tracking: 8.96 * 0.12, lineHeight: line,
                        uppercase: true)
                    .padding(look.insets(6, 44, 6, 16))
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
                RegionExpand(node: expand, current: current)
            }
        }
        .fixedSize(horizontal: false, vertical: true)
        .background {
            // Sheet: the current region's head takes its row's glow and
            // 1.5px ring (radius 14), under the row's hover fill.
            if look.region == .sheet && current {
                ZStack {
                    RoundedRectangle(cornerRadius: 14).fill(look.accentGlow.color)
                    RoundedRectangle(cornerRadius: 14).strokeBorder(look.accent.color, lineWidth: 1.5)
                }
            }
        }
    }

    /// The head over the region's servers, when open.
    private var stack: some View {
        VStack(spacing: 0) {
            headLine
            if let nodes {
                RegionNodes(nodes: nodes)
            }
        }
    }

    @ViewBuilder
    private var wrap: some View {
        switch look.region {
        case .ledger: ledgerWrap
        case .chips: chipsWrap
        // No border, radius or fill: a cell of the group's card.
        case .sheet: stack
        case .poster: posterWrap
        case .drawer: drawerWrap
        default: classicWrap
        }
    }

    /// Classic: radius 12, a 1px border (grey on hover, the accent on the
    /// current region's), the surface or the accent's glow; the servers
    /// under a hairline.
    private var classicWrap: some View {
        let p = look.p
        return stack
            // The 1px CSS border's room (strokeBorder takes none).
            .padding(1)
            .background(RoundedRectangle(cornerRadius: 12).fill((current ? look.accentGlow : p.bgSurface).color))
            .overlay(RoundedRectangle(cornerRadius: 12)
                .strokeBorder((current ? look.accent : (hover ? p.textMuted : p.borderSubtle)).color, lineWidth: 1))
            .clipShape(RoundedRectangle(cornerRadius: 12))
    }

    /// Ledger: no card, only the rule under it, whether current or
    /// hovered (the base hover rule is the less specific).
    private var ledgerWrap: some View {
        stack
            .padding(.bottom, 1)
            .overlay(alignment: .bottom) {
                Rectangle().fill(look.p.border.color).frame(height: 1)
            }
            .clipped()
    }

    /// Chips: a pill in a 1px border (var(--border)), the surface, or the
    /// accent on the current region (hover changes nothing). Open, it
    /// rounds to 22px and takes a line of its own up to 420px
    /// (flex-basis: 100%); shut, it is as wide as its head.
    @ViewBuilder
    private var chipsWrap: some View {
        let p = look.p
        let fill: RGBA = current ? look.accent : p.bgSurface
        let border: RGBA = current ? look.accent : p.border
        if nodes != nil {
            stack
                .padding(1)
                .background(RoundedRectangle(cornerRadius: 22).fill(fill.color))
                .overlay(RoundedRectangle(cornerRadius: 22).strokeBorder(border.color, lineWidth: 1))
                .clipShape(RoundedRectangle(cornerRadius: 22))
                .flowLine(maxWidth: 420)
        } else {
            stack
                .padding(1)
                .background(Capsule().fill(fill.color))
                .overlay(Capsule().strokeBorder(border.color, lineWidth: 1))
                .clipShape(Capsule())
                .fixedSize()
        }
    }

    /// Poster: no chrome of its own. The head is the row itself (display:
    /// block), the chevron floating over its right end (absolute, 12px
    /// in): centred on the region, or 38px from its top when open, when
    /// the region spans every column of the grid.
    @ViewBuilder
    private var posterWrap: some View {
        let column = VStack(spacing: 0) {
            if let row = head?.findClass("region-row") {
                RegionRow(row: row, place: .head)
                    .id(row.key)
            }
            if let nodes {
                RegionNodes(nodes: nodes)
            }
        }
        if nodes != nil {
            column
                .overlay(alignment: look.rtl ? .topLeading : .topTrailing) {
                    posterExpand
                        .padding(.top, 38 - 15)
                        .padding(look.right, 12)
                }
                .spansGrid()
        } else {
            column
                .overlay(alignment: look.rtl ? .leading : .trailing) {
                    posterExpand
                        .padding(look.right, 12)
                }
        }
    }

    /// Drawer: no border, radius 10; the surface on hover; the current
    /// region's the accent's glow inside a 1.5px ring (an inset shadow,
    /// under the head's own hover fill), hover or not.
    private var drawerWrap: some View {
        let shape = RoundedRectangle(cornerRadius: 10)
        let fill: Color = current ? look.accentGlow.color : (hover ? look.p.bgSurface.color : Color.clear)
        return stack
            .background {
                ZStack {
                    shape.fill(fill)
                    if current {
                        shape.strokeBorder(look.accent.color, lineWidth: 1.5)
                    }
                }
            }
            .clipShape(shape)
    }

    @ViewBuilder
    private var posterExpand: some View {
        if let expand = head?.findClass("region-expand") {
            RegionExpand(node: expand, current: current)
        }
    }
}

/// .region-nodes: a region's servers, padding 4px 12px 10px under a
/// hairline.
struct RegionNodes: View {
    let nodes: UiNode
    @Environment(\.look) private var look

    private var items: [UiNode] { nodes.elements.filter { $0.has("region-node") && $0.shown } }

    var body: some View {
        switch look.region {
        case .ledger:
            // No rule; indented 46px under the flag column.
            column
                .padding(look.insets(0, 0, 6, 46))
        case .chips:
            // Pills that wrap, centred, gap 6px, padding 8px 10px 12px,
            // under the base hairline.
            FlowLayout(spacing: 6, center: true) {
                ForEach(items, id: \.nid) { node in
                    RegionNodeRow(node: node)
                }
            }
            .padding(EdgeInsets(top: 8, leading: 10, bottom: 12, trailing: 10))
            .modifier(TopRule(color: look.p.borderSubtle))
        case .sheet:
            // On the elevated fill under a 1px rule, padding 4px 14px 8px
            // 56px.
            column
                .padding(look.insets(4, 14, 8, 56))
                .modifier(TopRule(color: look.p.border))
                .background(look.p.bgElevated.color)
        case .drawer:
            // No rule; padding 0 8px 6px 50px.
            column
                .padding(look.insets(0, 8, 6, 50))
        case .poster:
            // No rule; cards that wrap, 6px apart, sharing out each line
            // (flex: 1 1 200px), 8px under the region.
            GrowFlow(basis: 200, spacing: 6) {
                ForEach(items, id: \.nid) { node in
                    RegionNodeRow(node: node)
                }
            }
            .padding(.top, 8)
        default:
            column
                .padding(EdgeInsets(top: 4, leading: 12, bottom: 10, trailing: 12))
                .modifier(TopRule(color: look.p.borderSubtle))
        }
    }

    private var column: some View {
        VStack(spacing: 0) {
            ForEach(items, id: \.nid) { node in
                RegionNodeRow(node: node)
            }
        }
    }
}

/// border-top: 1px solid, which takes its room.
private struct TopRule: ViewModifier {
    let color: RGBA

    func body(content: Content) -> some View {
        content
            .padding(.top, 1)
            .overlay(alignment: .top) {
                Rectangle().fill(color.color).frame(height: 1)
            }
    }
}

/// .region-expand: a column the head's height with the chevron in it,
/// turning over when expanded; the elevated fill and the accent on hover.
/// Classic draws a hairline on its left (physical, so on its outer side
/// under dir="rtl").
struct RegionExpand: View {
    let node: UiNode
    /// The wrap is the current region's.
    var current = false
    @Environment(\.look) private var look

    private var width: CGFloat {
        switch look.region {
        case .ledger, .chips: return 32
        case .drawer: return 34
        case .sheet: return 40
        default: return 42
        }
    }

    private var hairline: Bool {
        switch look.region {
        case .ledger, .chips, .sheet, .drawer: return false
        default: return true
        }
    }

    var body: some View {
        let expanded = node.attr("aria-expanded") == "true"
        NodeButton(node) { hover in
            if look.region == .poster {
                // A 30px circle of white at 0.12 (its 6px backdrop blur
                // left out), the chevron white, hovered or not.
                NodeIcon(node: node, size: 15, color: .white)
                    .rotationEffect(.degrees(expanded ? 180 : 0))
                    .animation(.timingCurve(0.32, 0.72, 0, 1, duration: 0.2), value: expanded)
                    .frame(width: 30, height: 30)
                    .background(Circle().fill(RGBA(1, 1, 1, 0.12).color))
            } else {
                chevron(hover: hover, expanded: expanded)
            }
        }
    }

    /// The chevron in its column.
    private func chevron(hover: Bool, expanded: Bool) -> some View {
        let p = look.p
        return NodeIcon(node: node, size: 15, color: ink(hover).color)
            .rotationEffect(.degrees(expanded ? 180 : 0))
            .animation(.timingCurve(0.32, 0.72, 0, 1, duration: 0.2), value: expanded)
            .frame(width: width)
            .frame(maxHeight: .infinity)
            .background { hoverFill(hover ? p.bgElevated : RGBA(0, 0, 0, 0)) }
            .overlay(alignment: look.rtl ? .trailing : .leading) {
                if hairline {
                    Rectangle().fill(p.borderSubtle.color).frame(width: 1)
                }
            }
            .cssTransition(hover, 0.14)
    }

    /// The chevron's colour: muted, the accent on hover; white on chips'
    /// current (accent) pill, hovered or not.
    private func ink(_ hover: Bool) -> RGBA {
        if look.region == .chips && current { return RGBA(1, 1, 1) }
        return hover ? look.accent : look.p.textMuted
    }

    /// The hover fill, square but for chips' (radius 0 999px 999px 0: round
    /// on the physical right, a half pill).
    @ViewBuilder
    private func hoverFill(_ color: RGBA) -> some View {
        switch look.region {
        case .chips:
            // A pill run on past the left edge, and cut there.
            Capsule()
                .fill(color.color)
                .padding(look.left, -40)
                .clipped()
        case .drawer:
            RoundedRectangle(cornerRadius: 10).fill(color.color)
        default:
            color.color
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
        NodeButton(node) { hover in
            content(hover: hover)
                .cssTransition(hover, 0.14)
        }
    }

    @ViewBuilder
    private func content(hover: Bool) -> some View {
        let p = look.p
        let fill = hover ? p.bgElevated.color : Color.clear
        switch look.region {
        case .ledger:
            // Square, padding 5px 4px 5px 12px after a 1px dashed rule on
            // the left; the badge square too; the load's figure in the
            // body font (font-family: inherit, from the list).
            line(hover: hover, load: .ledger(mono: false), badgeRadius: 0)
                .padding(look.insets(5, 4, 5, 12))
                .padding(look.left, 1)
                .background(fill)
                .overlay(alignment: look.rtl ? .trailing : .leading) {
                    VerticalRule()
                        .stroke(p.border.color, style: StrokeStyle(lineWidth: 1, dash: [3, 3]))
                        .frame(width: 1)
                }
        case .chips:
            // A pill as wide as its words (width: auto, so the load's
            // auto margin is nothing), padding 5px 12px inside a 1px
            // border, on the page's base: the style's fill is the more
            // specific, so hover only brightens the id.
            line(hover: hover, load: .dot(current: false), spread: false)
                .padding(.vertical, 6)
                .padding(.horizontal, 13)
                .background(Capsule().fill(p.bgBase.color))
                .overlay(Capsule().strokeBorder(p.border.color, lineWidth: 1))
                .fixedSize()
        case .poster:
            // A card of the line's share, padding 10px 12px inside a 1px
            // border, radius 12, the elevated fill on hover; the load the
            // style's big white figure after its thin bar.
            line(hover: hover, load: .poster(stacked: false))
                .padding(.vertical, 11)
                .padding(.horizontal, 13)
                .background(RoundedRectangle(cornerRadius: 12).fill(fill))
                .overlay(RoundedRectangle(cornerRadius: 12).strokeBorder(p.border.color, lineWidth: 1))
        default:
            line(hover: hover, load: loadKind)
                .padding(8)
                .background(RoundedRectangle(cornerRadius: 8).fill(fill))
        }
    }

    /// The load as the style draws it in a server's row.
    private var loadKind: LoadMeter.Kind {
        switch look.region {
        case .sheet: return .dotPct(size: 11.84, gap: 5)
        case .drawer: return .dotPct(size: 11.52, gap: 6)
        default: return .classic
        }
    }

    /// The id, the badge and the load, 9px apart; `spread`, the load at
    /// the end of the row.
    private func line(hover: Bool, load kind: LoadMeter.Kind, badgeRadius: CGFloat = 4,
                      spread: Bool = true) -> some View {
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
                if !spread {
                    LoadMeter(load: meter, kind: kind)
                        .padding(.leading, 9)
                } else if look.rtl {
                    LoadMeter(load: meter, kind: kind)
                        .padding(.leading, 9)
                    Spacer(minLength: 0)
                } else {
                    Spacer(minLength: 9)
                    LoadMeter(load: meter, kind: kind)
                }
            } else if spread {
                Spacer(minLength: 0)
            }
        }
    }
}

/// A vertical line down the middle of its frame, for a dashed border on
/// one side.
private struct VerticalRule: Shape {
    func path(in rect: CGRect) -> Path {
        var path = Path()
        path.move(to: CGPoint(x: rect.midX, y: rect.minY))
        path.addLine(to: CGPoint(x: rect.midX, y: rect.maxY))
        return path
    }
}

/// display: grid with grid-template-columns: repeat(auto-fill,
/// minmax(`minColumn`, 1fr)) and one gap both ways: as many columns as fit
/// at the minimum, sharing the width; items placed in order, a row's
/// height its tallest. An item marked spansGrid() (grid-column: 1 / -1)
/// takes a row of its own, after the cells left in the row before it.
struct AutoFillGrid: Layout {
    var minColumn: CGFloat = 240
    var spacing: CGFloat = 10

    private struct Cell {
        let index: Int
        let column: Int
        let span: Int
    }

    private func columns(_ width: CGFloat) -> Int {
        guard width.isFinite else { return 1 }
        return max(1, Int(((width + spacing) / (minColumn + spacing)).rounded(.down)))
    }

    private func columnWidth(_ width: CGFloat, _ count: Int) -> CGFloat {
        guard width.isFinite else { return minColumn }
        return max(0, (width - spacing * CGFloat(count - 1)) / CGFloat(count))
    }

    private func rows(_ count: Int, _ subviews: Subviews) -> [[Cell]] {
        var rows: [[Cell]] = []
        var row: [Cell] = []
        var column = 0
        for (i, s) in subviews.enumerated() {
            let span = s[GridSpanKey.self] ? count : 1
            if column + span > count {
                rows.append(row)
                row = []
                column = 0
            }
            row.append(Cell(index: i, column: column, span: span))
            column += span
            if column >= count {
                rows.append(row)
                row = []
                column = 0
            }
        }
        if !row.isEmpty {
            rows.append(row)
        }
        return rows
    }

    private func width(of cell: Cell, _ column: CGFloat) -> CGFloat {
        column * CGFloat(cell.span) + spacing * CGFloat(cell.span - 1)
    }

    private func heights(_ rows: [[Cell]], _ column: CGFloat, _ subviews: Subviews) -> [CGFloat] {
        rows.map { row in
            row.map { cell in
                subviews[cell.index].sizeThatFits(ProposedViewSize(width: width(of: cell, column), height: nil)).height
            }.max() ?? 0
        }
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let total = proposal.width ?? minColumn
        let count = columns(total)
        let column = columnWidth(total, count)
        let all = rows(count, subviews)
        let height = heights(all, column, subviews).reduce(0, +) + spacing * CGFloat(max(0, all.count - 1))
        return CGSize(width: total, height: height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let count = columns(bounds.width)
        let column = columnWidth(bounds.width, count)
        let all = rows(count, subviews)
        let tall = heights(all, column, subviews)
        var y = bounds.minY
        for (r, row) in all.enumerated() {
            for cell in row {
                let x = bounds.minX + CGFloat(cell.column) * (column + spacing)
                subviews[cell.index].place(at: CGPoint(x: x, y: y), anchor: .topLeading,
                                           proposal: ProposedViewSize(width: width(of: cell, column), height: nil))
            }
            y += tall[r] + spacing
        }
    }
}

/// grid-column: 1 / -1 in an AutoFillGrid.
private struct GridSpanKey: LayoutValueKey {
    static let defaultValue = false
}

extension View {
    func spansGrid() -> some View {
        layoutValue(key: GridSpanKey.self, value: true)
    }
}

/// flex-wrap: wrap of items with flex: 1 1 `basis`: a line takes items
/// while their bases (or their own widths, where wider) and the gaps fit,
/// then shares what is left of it equally among them.
struct GrowFlow: Layout {
    var basis: CGFloat = 200
    var spacing: CGFloat = 6

    private func lines(_ width: CGFloat, _ subviews: Subviews) -> [[Int]] {
        var lines: [[Int]] = []
        var line: [Int] = []
        var used: CGFloat = 0
        for (i, s) in subviews.enumerated() {
            let w = max(basis, s.sizeThatFits(.unspecified).width)
            if !line.isEmpty && used + spacing + w > width {
                lines.append(line)
                line = []
                used = 0
            }
            used += (line.isEmpty ? 0 : spacing) + w
            line.append(i)
        }
        if !line.isEmpty {
            lines.append(line)
        }
        return lines
    }

    /// Each item's width on a line of `count` in `width`.
    private func itemWidth(_ count: Int, _ width: CGFloat) -> CGFloat {
        guard width.isFinite else { return basis }
        let n = CGFloat(count)
        return max(0, (width - spacing * (n - 1)) / n)
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let width = proposal.width ?? .infinity
        let all = lines(width, subviews)
        var height: CGFloat = 0
        for line in all {
            let w = itemWidth(line.count, width)
            height += line.map { subviews[$0].sizeThatFits(ProposedViewSize(width: w, height: nil)).height }.max() ?? 0
        }
        height += spacing * CGFloat(max(0, all.count - 1))
        return CGSize(width: proposal.width ?? basis, height: height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var y = bounds.minY
        for line in lines(bounds.width, subviews) {
            let w = itemWidth(line.count, bounds.width)
            var x = bounds.minX
            var tallest: CGFloat = 0
            for i in line {
                let size = subviews[i].sizeThatFits(ProposedViewSize(width: w, height: nil))
                subviews[i].place(at: CGPoint(x: x, y: y), anchor: .topLeading,
                                  proposal: ProposedViewSize(width: w, height: size.height))
                x += w + spacing
                tallest = max(tallest, size.height)
            }
            y += tallest + spacing
        }
    }
}
