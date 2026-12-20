import AppKit
import SwiftUI

/// #regionSlots: the hero's one or two region rows, laid out as the region
/// style (html[data-region-style]) lays out .region-slots. Classic, the
/// unscoped rules, stacks the rows 7px apart.
struct RegionSlots: View {
    let slots: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let multihop = slots.has("is-multihop")
        let rows = slots.elements.filter { row in
            guard row.has("region-row"), row.shown else { return false }
            // Drawer shows only the current region (and the entry's slot).
            return look.region != .drawer || row.attr("aria-current") == "true" || row.has("region-entry-slot")
        }
        switch look.region {
        case .tiles:
            tiles(rows, multihop: multihop)
        case .ledger:
            // gap 0 under a 1px rule (border-top: it takes its room).
            VStack(spacing: 0) {
                ForEach(rows, id: \.nid) { row in
                    RegionRow(row: row, place: .slot, multihop: multihop)
                }
            }
            .padding(.top, 1)
            .overlay(alignment: .top) {
                Rectangle().fill(look.p.border.color).frame(height: 1)
            }
        case .chips:
            // A row that wraps, 6px apart, each pill its own width.
            FlowLayout(spacing: 6) {
                ForEach(rows, id: \.nid) { row in
                    RegionRow(row: row, place: .slot, multihop: multihop)
                }
            }
        case .sheet:
            // One grouped card (radius 14, the surface), the rows run
            // together, each after the first under a rule from 50px.
            VStack(spacing: 0) {
                ForEach(Array(rows.enumerated()), id: \.element.nid) { i, row in
                    RegionRow(row: row, place: .slot, multihop: multihop)
                        .overlay(alignment: .top) {
                            if i > 0 {
                                SheetRule(inset: 50)
                            }
                        }
                }
            }
            .background(RoundedRectangle(cornerRadius: 14).fill(look.p.bgSurface.color))
            .clipShape(RoundedRectangle(cornerRadius: 14))
        default:
            VStack(spacing: 7) {
                ForEach(rows, id: \.nid) { row in
                    RegionRow(row: row, place: .slot, multihop: multihop)
                }
            }
        }
    }

    /// Tiles: grid-template-columns: 1fr 1fr; gap 8px (column-gap 22px with
    /// the multihop arrow between the two).
    private func tiles(_ rows: [UiNode], multihop: Bool) -> some View {
        let columnGap: CGFloat = multihop ? 22 : 8
        return Grid(horizontalSpacing: columnGap, verticalSpacing: 8) {
            ForEach(Array(stride(from: 0, to: rows.count, by: 2)), id: \.self) { i in
                GridRow {
                    RegionRow(row: rows[i], place: .slot, multihop: multihop)
                    if i + 1 < rows.count {
                        RegionRow(row: rows[i + 1], place: .slot, multihop: multihop)
                    } else {
                        Color.clear.gridCellUnsizedAxes([.horizontal, .vertical])
                    }
                }
            }
        }
        .overlay {
            if multihop {
                Text(look.rtl ? "\u{2190}" : "\u{2192}")
                    .font(Fonts.body(16))
                    .foregroundStyle(look.accent.color)
                    .allowsHitTesting(false)
                    // The stylesheet's ::after, no element of the
                    // page: the tiles' Entry and Exit tags say it.
                    .accessibilityHidden(true)
            }
        }
    }
}

/// One .region-row, drawn as its region style draws it where it is: in the
/// hero's slots, straight in a picker group, or as the head of a
/// .region-wrap, whose wrap draws the border and the fill.
struct RegionRow: View {
    enum Place { case slot, picker, head }
    let row: UiNode
    let place: Place
    /// .region-slots.is-multihop: the load gives way to the Entry/Exit tag.
    var multihop = false
    @Environment(\.look) private var look

    private var current: Bool { row.attr("aria-current") == "true" }
    private var entrySlot: Bool { row.has("region-entry-slot") }
    /// .region-entry-slot.is-missing: no entry to show, its name in amber.
    private var missing: Bool { entrySlot && row.has("is-missing") }
    private var flagNode: UiNode? { row.findClass("region-flag") }
    /// .region-group > .region-row: a picker row with no chevron, which
    /// some styles pad on the right to keep the load column.
    private var lone: Bool { place == .picker && (row.parent?.has("region-group") ?? false) }

    var body: some View {
        NodeButton(row) { hover in
            content(hover: hover)
        }
        // .region-row.is-entry (the pinned entry's region, which cannot be
        // the exit) is 0.55; any other disabled button 0.4.
        .opacity(row.has("is-entry") ? 0.55 : (row.disabled ? 0.4 : 1))
    }

    @ViewBuilder
    private func content(hover: Bool) -> some View {
        switch look.region {
        case .tiles where place == .slot:
            tile(hover: hover)
        case .ledger:
            ledger(hover: hover)
        case .chips:
            chips()
        case .sheet:
            sheet(hover: hover)
        case .poster:
            poster(hover: hover)
        case .drawer where place == .slot:
            drawerCard()
        case .drawer:
            drawerRow(hover: hover)
        default:
            classic(hover: hover)
        }
    }

    // MARK: Tiles

    /// padding 12px inside a 1px border, radius 14px; the flag (38x27) on
    /// the first row, the text on the second, the load meter pinned top-end.
    private func tile(hover: Bool) -> some View {
        let p = look.p
        let borderColor: RGBA = current ? look.accent : (hover ? p.textMuted : p.borderSubtle)
        return VStack(alignment: .leading, spacing: 10) {
            RegionFlag(svg: flagNode, width: 38, height: 27, radius: 5)
            texts(name: Fonts.bodyNS(14.72, .bold), sub: Fonts.monoNS(9.92), subOpacity: 0.8)
        }
        // 12px padding inside a 1px border, which strokeBorder leaves out.
        .padding(13)
        .frame(maxWidth: .infinity, alignment: .leading)
        .overlay(alignment: .topTrailing) {
            tileCorner
                .padding(.top, 13)
                .padding(.trailing, 13)
        }
        .background(
            RoundedRectangle(cornerRadius: 14).fill(current
                ? AnyShapeStyle(LinearGradient(
                    stops: [
                        .init(color: look.accent.alpha(0.22).over(p.bgSurface).color, location: 0),
                        .init(color: p.bgSurface.color, location: 0.7),
                    ],
                    // 160deg: from just left of top to just right of bottom.
                    startPoint: UnitPoint(x: 0.5 - 0.5 * sin(20 * .pi / 180), y: 0),
                    endPoint: UnitPoint(x: 0.5 + 0.5 * sin(20 * .pi / 180), y: 1)))
                : AnyShapeStyle(p.bgSurface.color))
        )
        .overlay(
            RoundedRectangle(cornerRadius: 14)
                .strokeBorder(borderColor.color, style: StrokeStyle(lineWidth: 1, dash: entrySlot ? [4, 3] : []))
        )
        .clipShape(RoundedRectangle(cornerRadius: 14))
        .offset(y: hover ? -1 : 0)
        .cssTransition(hover, 0.14)
    }

    /// The tile's top-end corner: the Entry/Exit tag or the stacked load.
    @ViewBuilder
    private var tileCorner: some View {
        if let role = roleNode {
            RoleTag(node: role, font: Fonts.bodyNS(8, .bold))
        } else if let load = loadNode {
            LoadMeter(load: load, kind: .tile)
        }
    }

    // MARK: Classic

    /// padding 7px 11px, radius 11px, gap 8px; the picker's list uses
    /// bigger rows (13px 12px, gap 12px, a 30x21 flag). The border goes
    /// grey on hover, over the current row's accent too (the hover rule
    /// is the more specific).
    private func classic(hover: Bool) -> some View {
        let p = look.p
        let list = place != .slot
        let bare = place == .head
        let border: RGBA = hover ? p.textMuted : (current ? look.accent : p.borderSubtle)
        // --accent-glow over whatever is under the row, as the CSS has it.
        let fill: RGBA = current ? look.accentGlow : p.bgSurface
        // The CSS border takes a pixel each side that strokeBorder does not;
        // the head's border is its wrap's, which pads itself.
        let edge: CGFloat = bare ? 0 : 1
        return line(gap: list ? 12 : 8, load: .classic, flag: {
            RegionFlag(svg: flagNode, width: list ? 30 : 25, height: list ? 21 : 18, radius: 2.5)
        }, texts: {
            texts(name: Fonts.bodyNS(list ? 14.4 : 13.12, .semibold), sub: Fonts.monoNS(list ? 9.92 : 10.56),
                  subTop: list ? 3 : 1)
        })
        .padding(.vertical, (list ? 13 : 7) + edge)
        .padding(.horizontal, (list ? 12 : 11) + edge)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: 11).fill(bare ? Color.clear : fill.color))
        .overlay(
            RoundedRectangle(cornerRadius: 11)
                .strokeBorder(bare ? Color.clear : border.color, style: StrokeStyle(lineWidth: 1, dash: entrySlot ? [4, 3] : []))
        )
        .cssTransition(hover, 0.14)
    }

    // MARK: Ledger

    /// Ledger: a mono table row with a rule under it and no card. Padding
    /// 8px 4px 8px 16px (10px in the list, and 36px on the right of a row
    /// with no chevron, which keeps the load column), gap 8px (12px in the
    /// list), the surface on hover. The current row is marked by a 6px
    /// accent square at left 2px and its name in the accent. The flag is
    /// grey (grayscale, contrast 1.1, at 0.75) but on hover and on the
    /// current row. A head's rule is its wrap's.
    private func ledger(hover: Bool) -> some View {
        let p = look.p
        let list = place != .slot
        let ruled = place != .head
        let lit = hover || current
        let gap: CGFloat = list ? 12 : 8
        let pad: CGFloat = list ? 10 : 8
        return HStack(spacing: 0) {
            RegionFlag(svg: flagNode, width: 18, height: 13, radius: 1)
                .grayscale(lit ? 0 : 1)
                .contrast(lit ? 1 : 1.1)
                .opacity(lit ? 1 : 0.75)
            // .region-text: flex: 1, a row, name and sub on one baseline.
            ledgerTexts(name: Fonts.monoNS(list ? 12.48 : 11.84, .semibold), sub: Fonts.monoNS(list ? 10.24 : 9.92))
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.leading, gap)
            trailing(gap: gap, load: .ledger(mono: true), mono: true, pushed: false)
        }
        .padding(look.insets(pad, lone ? 36 : 4, pad, 16))
        // ::before: 6x6, radius 1px, at left 2px, centred on the padding box.
        .overlay(alignment: look.rtl ? .trailing : .leading) {
            RoundedRectangle(cornerRadius: 1)
                .fill(current ? look.accent.color : Color.clear)
                .frame(width: 6, height: 6)
                .padding(look.left, 2)
        }
        .padding(.bottom, ruled ? 1 : 0)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(hover ? p.bgSurface.color : Color.clear)
        .overlay(alignment: .bottom) {
            if ruled {
                Rectangle().fill(p.border.color).frame(height: 1)
            }
        }
        .cssTransition(hover, 0.14)
    }

    /// Ledger's .region-text: the name (uppercase, tracked 0.06em) and the
    /// muted sub, 10px apart on one baseline.
    private func ledgerTexts(name: NSFont, sub: NSFont) -> some View {
        let p = look.p
        let ink: RGBA = current ? look.accent : (missing ? p.warning : p.textPrimary)
        // Both lines are line-height: normal, so their baselines are their
        // rounded ascents below their tops.
        let drop = max(0, name.ascender.rounded() - sub.ascender.rounded())
        return HStack(alignment: .top, spacing: 10) {
            CSSText(row.findClass("region-name")?.textContent ?? "", name, ink.color, tracking: name.pointSize * 0.06,
                    uppercase: true)
                .truncationMode(.tail)
            if let subNode = row.findClass("region-sub"), subNode.shown, !subNode.textContent.isEmpty {
                CSSText(subNode.textContent, sub, p.textMuted.color, lineHeight: cssNormalLineHeight(sub))
                    .truncationMode(.tail)
                    .padding(.top, drop)
            }
        }
    }

    // MARK: Chips

    /// Chips: a pill as wide as what is in it (width: auto), padding 5px
    /// 13px 5px 5px inside a 1px border, gap 8px (7px 16px 7px 7px and
    /// 10px in the list); the surface, or the accent with a white name on
    /// the current region. The flag is cropped to a circle (23px, 28px in
    /// the list) and spills 2px and 5px past its box (negative margins).
    /// The sub line, the figure and the bar's fill are hidden, so the load
    /// is the bar as a dot, last (order: 9). Hover changes nothing: the
    /// style's border is as specific as the base hover rule, and later. A
    /// wrap's head has no border or fill (the wrap's), 6px on its right,
    /// and fills the head (flex: 1) with its content at the start.
    @ViewBuilder
    private func chips() -> some View {
        let p = look.p
        let list = place != .slot
        let bare = place == .head
        let ink: RGBA = current ? RGBA(1, 1, 1) : (missing ? p.warning : p.textPrimary)
        let fill: RGBA = current ? look.accent : p.bgSurface
        let border: RGBA = current ? look.accent : p.border
        let edge: CGFloat = bare ? 0 : 1
        let pill = HStack(spacing: list ? 10 : 8) {
            RegionFlag(svg: flagNode, width: list ? 42 : 36, height: list ? 29 : 25, circle: list ? 28 : 23)
                .padding(.vertical, -2)
                .padding(.horizontal, -5)
            CSSText(row.findClass("region-name")?.textContent ?? "", Fonts.bodyNS(list ? 14.72 : 12.8, .semibold), ink.color)
            if let badge = badgeNode {
                EntryBadge(node: badge, font: Fonts.bodyNS(8, .bold))
                    .padding(look.left, 8)
            }
            if let role = roleNode {
                RoleTag(node: role, font: Fonts.bodyNS(8, .bold))
            }
            if let load = loadNode {
                LoadMeter(load: load, kind: .dot(current: current))
            }
        }
        .padding(list
            ? look.insets(7 + edge, (bare ? 6 : 16) + edge, 7 + edge, 7 + edge)
            : look.insets(6, 14, 6, 6))
        if bare {
            pill.frame(maxWidth: .infinity, alignment: .leading)
        } else {
            pill
                .background(Capsule().fill(fill.color))
                .overlay(Capsule().strokeBorder(border.color, lineWidth: 1))
                .fixedSize()
        }
    }

    // MARK: Sheet

    /// Sheet: a cell of a grouped list, no border and no fill of its own:
    /// padding 9px 14px 9px 12px, gap 12px (11px 16px 11px 14px in the
    /// list, 56px on the right of a row with no chevron). The flag is cut
    /// to a circle (26px, 29px in the list) spilling 2px and 6px past its
    /// box; the name at 0.86rem, 500; the sub in the body font, muted. The
    /// load is a dot by the figure. The current row takes the accent's
    /// glow inside a 1.5px accent ring, radius 14 (a wrap's head draws
    /// them for its row); hover the elevated fill, over the glow too.
    private func sheet(hover: Bool) -> some View {
        let p = look.p
        let list = place != .slot
        let ringed = current && place != .head
        let shape = RoundedRectangle(cornerRadius: current ? 14 : 0)
        let fill: Color = hover ? p.bgElevated.color : (ringed ? look.accentGlow.color : Color.clear)
        return line(gap: 12, load: .dotPct(size: 11.84, gap: 5), flag: {
            RegionFlag(svg: flagNode, width: list ? 44 : 40, height: list ? 31 : 28, circle: list ? 29 : 26)
                .padding(.vertical, -2)
                .padding(.horizontal, -6)
        }, texts: {
            texts(name: Fonts.bodyNS(13.76, .medium), sub: Fonts.bodyNS(list ? 11.2 : 10.56), subColor: p.textMuted,
                  subTop: list ? 3 : 1)
        })
        .padding(list ? look.insets(11, lone ? 56 : 16, 11, 14) : look.insets(9, 14, 9, 12))
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(shape.fill(fill))
        .overlay {
            if ringed {
                shape.strokeBorder(look.accent.color, lineWidth: 1.5)
            }
        }
        .cssTransition(hover, 0.14)
    }

    // MARK: Poster

    /// Poster: a dark card (#0c0b0b, radius 16, a 1px white border at
    /// 0.08), padding 12px 16px (20px 18px in the list, 54px on the right
    /// of a row with no chevron and of a wrap's head, where the chevron
    /// floats), min-height 54px (76px). The flag is not in the line: it
    /// backs the card, blurred, under a shade. The name in heavy white,
    /// the figure big and white over a thin bar. The current card's border
    /// is the accent at 0.9 with a 3px accent ring and an accent glow
    /// (box-shadows, outside its clip). The colours are the same in the
    /// light theme.
    private func poster(hover: Bool) -> some View {
        let list = place != .slot
        let shape = RoundedRectangle(cornerRadius: 16)
        let border: RGBA = current ? look.accent.alpha(0.9) : RGBA(1, 1, 1, 0.08)
        let side: CGFloat = list ? 18 : 16
        let right: CGFloat = place == .head || lone ? 54 : side
        let pad: CGFloat = list ? 20 : 12
        return HStack(spacing: 0) {
            posterTexts(list: list)
            trailing(gap: list ? 12 : 8, load: .poster(stacked: true), mono: false)
        }
        // The padding and the 1px border.
        .padding(look.insets(pad + 1, right + 1, pad + 1, side + 1))
        .frame(maxWidth: .infinity, minHeight: list ? 76 : 54, alignment: .leading)
        .background { posterArt(hover: hover) }
        .clipShape(shape)
        .overlay(shape.strokeBorder(border.color, lineWidth: 1))
        .background {
            if current {
                // Drawn outside the card, which is opaque over them: the
                // glow (0 8px 30px) under the ring (0 0 0 3px, so a radius
                // of 19), both the accent at 0.25.
                ZStack {
                    shape.fill(Color.black)
                        .shadow(color: look.accent.alpha(0.25).color, radius: 15, x: 0, y: 8)
                    RoundedRectangle(cornerRadius: 19)
                        .fill(look.accent.alpha(0.25).color)
                        .padding(-3)
                }
            }
        }
    }

    /// The card's art, under its content (z-index: -1): the flag 130% of
    /// the padding box wide (30:21), centred on it, blurred 18px and
    /// saturated 1.5 at 0.45 (the current card's 0.75; on hover 0.7,
    /// blurred 12px, saturated 1.7, over 0.2s), then the ::after shade,
    /// left to right: rgba(10,9,9) at 0.75, 0.2 at 60%, 0.6.
    private func posterArt(hover: Bool) -> some View {
        let shade = RGBA.bytes(10, 9, 9)
        return GeometryReader { g in
            let width = max(0, g.size.width - 2) * 1.3
            ZStack {
                RGBA(hex: 0x0C0B0B).color
                Group {
                    if let art = SvgView(node: flagNode) {
                        art.frame(width: width, height: width * 21 / 30)
                    }
                }
                .blur(radius: hover ? 12 : 18)
                .saturation(hover ? 1.7 : 1.5)
                .opacity(hover ? 0.7 : (current ? 0.75 : 0.45))
                .animation(.easeInOut(duration: 0.2), value: hover)
                .frame(width: g.size.width, height: g.size.height)
                LinearGradient(stops: [
                    .init(color: shade.alpha(0.75).color, location: 0),
                    .init(color: shade.alpha(0.2).color, location: 0.6),
                    .init(color: shade.alpha(0.6).color, location: 1),
                ], startPoint: .leading, endPoint: .trailing)
                    // 90deg runs left to right under dir="rtl" too.
                    .environment(\.layoutDirection, .leftToRight)
            }
        }
        .allowsHitTesting(false)
    }

    /// Poster's .region-text: the name (1.02rem, 1.15rem in the list, 800,
    /// tracked -0.01em, white, a soft black text-shadow) over the sub
    /// (0.6rem mono, white at 0.7, tracked 0.04em).
    private func posterTexts(list: Bool) -> some View {
        let name = Fonts.bodyNS(list ? 18.4 : 16.32, .heavy)
        let sub = Fonts.monoNS(9.6)
        return VStack(alignment: .leading, spacing: 0) {
            CSSText(row.findClass("region-name")?.textContent ?? "", name,
                    (missing ? look.p.warning : RGBA(1, 1, 1)).color, tracking: name.pointSize * -0.01)
                .truncationMode(.tail)
                .shadow(color: Color.black.opacity(0.6), radius: 4, x: 0, y: 1)
            if let subNode = row.findClass("region-sub"), subNode.shown, !subNode.textContent.isEmpty {
                CSSText(subNode.textContent, sub, RGBA(1, 1, 1, 0.7).color, tracking: 9.6 * 0.04,
                        lineHeight: cssNormalLineHeight(sub))
                    .truncationMode(.tail)
                    .padding(.top, list ? 3 : 1)
            }
        }
    }

    // MARK: Drawer

    /// Drawer's hero card: a grid (columns auto 1fr auto, column-gap 14px,
    /// row-gap 8px) inside a 1px border (the accent on the current
    /// region; hover changes nothing), radius 18, padding 14px 16px (10px
    /// 14px in multihop), on the surface under a radial accent glow from
    /// the top-left corner. The flag (74x52, cut to a 52px circle, -11px
    /// each side) spans both rows; the first row of the middle column is
    /// the page's "current location" label (::before), or the Entry/Exit
    /// tag at its end in multihop, where the label is left out; the second
    /// the name (1.15rem, bold) over the mono sub; the load, bar over
    /// figure, spans both rows in the last column.
    private func drawerCard() -> some View {
        let p = look.p
        let border: RGBA = current ? look.accent : p.border
        let shape = RoundedRectangle(cornerRadius: 18)
        let label = multihop ? "" : look.regionLabels.current
        return HStack(spacing: 14) {
            RegionFlag(svg: flagNode, width: 74, height: 52, circle: 52)
                .padding(.horizontal, -11)
            VStack(alignment: .leading, spacing: 8) {
                if let role = roleNode {
                    HStack(spacing: 0) {
                        Spacer(minLength: 0)
                        RoleTag(node: role, font: Fonts.bodyNS(8, .bold))
                    }
                } else if !label.isEmpty {
                    CSSText(label, Fonts.bodyNS(8.8, .bold), look.accent.color, tracking: 8.8 * 0.14, uppercase: true)
                } else {
                    // An empty first row: the row gap stays.
                    Color.clear.frame(height: 0)
                }
                texts(name: Fonts.bodyNS(18.4, .bold), sub: Fonts.monoNS(10.24), subTop: 1)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            if let load = loadNode {
                LoadMeter(load: load, kind: .stacked)
            } else {
                // The load is hidden in multihop; its column, and the gap
                // before it, are still there.
                Color.clear.frame(width: 0, height: 0)
            }
        }
        // The padding and the 1px border.
        .padding(.vertical, (multihop ? 10 : 14) + 1)
        .padding(.horizontal, (multihop ? 14 : 16) + 1)
        .background {
            ZStack {
                p.bgSurface.color
                // radial-gradient(120% 140% at 0% 0%, accent at 0.16,
                // transparent 60%), over the surface: an ellipse 1.2x the
                // card wide and 1.4x high about the top-left corner, faded
                // out 60% of the way.
                GeometryReader { g in
                    EllipticalGradient(stops: [
                        .init(color: look.accent.alpha(0.16).color, location: 0),
                        .init(color: look.accent.alpha(0).color, location: 1),
                    ], center: .center, startRadiusFraction: 0, endRadiusFraction: 0.6)
                        .frame(width: g.size.width * 2.4, height: g.size.height * 2.8)
                        .position(x: 0, y: 0)
                }
                .environment(\.layoutDirection, .leftToRight)
            }
        }
        .clipShape(shape)
        .overlay(shape.strokeBorder(border.color, lineWidth: 1))
    }

    /// Drawer's list rows: no border, radius 10, padding 9px 10px (44px on
    /// the right of a row with no chevron), gap 12px; the flag 30x21 cut
    /// to a 20px circle; the name 0.86rem, 500; the sub in the body font,
    /// muted; a dot by the load's figure. The surface on hover; the
    /// current row the accent's glow inside a 1.5px ring (a wrap draws
    /// them for its head), the hover fill over the glow.
    private func drawerRow(hover: Bool) -> some View {
        let p = look.p
        let ringed = current && place != .head
        let shape = RoundedRectangle(cornerRadius: 10)
        let fill: Color = hover ? p.bgSurface.color : (ringed ? look.accentGlow.color : Color.clear)
        return line(gap: 12, load: .dotPct(size: 11.52, gap: 6), flag: {
            RegionFlag(svg: flagNode, width: 30, height: 21, circle: 20)
        }, texts: {
            texts(name: Fonts.bodyNS(13.76, .medium), sub: Fonts.bodyNS(9.92), subColor: p.textMuted, subTop: 3)
        })
        .padding(look.insets(9, lone ? 44 : 10, 9, 10))
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(shape.fill(fill))
        .overlay {
            if ringed {
                shape.strokeBorder(look.accent.color, lineWidth: 1.5)
            }
        }
        .cssTransition(hover, 0.14)
    }

    // MARK: Parts

    /// The row's load, unless the multihop hero hides it.
    private var loadNode: UiNode? {
        guard !multihop, let load = row.findClass("server-picker-overlay-item-load"), load.shown else { return nil }
        return load
    }

    /// .region-role: the multihop hero's Entry/Exit tag.
    private var roleNode: UiNode? {
        guard let role = row.findClass("region-role"), role.shown else { return nil }
        return role
    }

    /// .region-entry-badge: the entry's region in the multihop picker.
    private var badgeNode: UiNode? {
        guard let badge = row.findClass("region-entry-badge"), badge.shown else { return nil }
        return badge
    }

    /// A .region-row's flex line: the flag, the texts, then what trails
    /// them, `gap` apart (the trailing parts: see `trailing`).
    private func line<Flag: View, Texts: View>(gap: CGFloat, load: LoadMeter.Kind, mono: Bool = false,
                                                 @ViewBuilder flag: () -> Flag,
                                                 @ViewBuilder texts: () -> Texts) -> some View {
        HStack(spacing: 0) {
            flag()
            texts().padding(.leading, gap)
            trailing(gap: gap, load: load, mono: mono)
        }
    }

    /// What follows the texts: the load, the entry badge (margin-left 8px)
    /// and the role tag. The load's margin-left: auto, and the role's
    /// margin-inline-start: auto, give them the room that is left before
    /// them. Under dir="rtl" the load's margin is still on its left, past
    /// it: the load keeps by the text and the room is left beyond. Where
    /// the text takes the room itself (flex: 1), `pushed` is false.
    @ViewBuilder
    private func trailing(gap: CGFloat, load kind: LoadMeter.Kind, mono: Bool, pushed: Bool = true) -> some View {
        let load = loadNode
        let badge = badgeNode
        let role = roleNode
        let hug = look.rtl && load != nil
        let tagFont = mono ? Fonts.monoNS(8, .bold) : Fonts.bodyNS(8, .bold)
        if !pushed {
            HStack(spacing: 0) {
                if let load {
                    LoadMeter(load: load, kind: kind)
                        .padding(.leading, gap)
                }
                if let badge {
                    EntryBadge(node: badge, font: tagFont)
                        .padding(look.left, 8)
                        .padding(.leading, gap)
                }
                if let role {
                    RoleTag(node: role, font: tagFont)
                        .padding(.leading, gap)
                }
            }
        } else {
            pushedTrailing(gap: gap, kind: kind, load: load, badge: badge, role: role, hug: hug, tagFont: tagFont)
        }
    }

    private func pushedTrailing(gap: CGFloat, kind: LoadMeter.Kind, load: UiNode?, badge: UiNode?, role: UiNode?,
                                hug: Bool, tagFont: NSFont) -> some View {
        HStack(spacing: 0) {
            if load != nil || role != nil {
                if hug {
                    Color.clear.frame(width: gap, height: 0)
                } else {
                    Spacer(minLength: gap)
                }
            } else if badge != nil {
                Color.clear.frame(width: gap, height: 0)
            }
            if let load {
                LoadMeter(load: load, kind: kind)
            }
            if let badge {
                EntryBadge(node: badge, font: tagFont)
                    .padding(look.left, 8)
                    .padding(.leading, load != nil ? gap : 0)
            }
            if let role {
                RoleTag(node: role, font: tagFont)
                    .padding(.leading, load != nil || badge != nil ? gap : 0)
            }
            if hug || (load == nil && role == nil) {
                Spacer(minLength: 0)
            }
        }
    }

    /// .region-text: the name over the sub line, which is left out when
    /// empty.
    private func texts(name: NSFont, nameColor: RGBA? = nil, sub: NSFont, subColor: RGBA? = nil,
                       subOpacity: Double = 1, subTop: CGFloat = 1) -> some View {
        let p = look.p
        let ink = missing ? p.warning : (nameColor ?? p.textPrimary)
        return VStack(alignment: .leading, spacing: 0) {
            CSSText(row.findClass("region-name")?.textContent ?? "", name, ink.color)
                .truncationMode(.tail)
            if let subNode = row.findClass("region-sub"), subNode.shown, !subNode.textContent.isEmpty {
                // line-height: normal, as Chromium rounds the font's
                // metrics: Text's own line ran a pixel over for Menlo.
                CSSText(subNode.textContent, sub, (subColor ?? p.textSecondary).color,
                        lineHeight: cssNormalLineHeight(sub))
                    .truncationMode(.tail)
                    .opacity(subOpacity)
                    .padding(.top, subTop)
            }
        }
    }
}

/// .region-role: Entry or Exit, 0.5rem, bold, tracked, muted.
struct RoleTag: View {
    let node: UiNode
    let font: NSFont
    @Environment(\.look) private var look

    var body: some View {
        CSSText(node.textContent, font, look.p.textMuted.color, tracking: font.pointSize * 0.14, uppercase: true)
            .fixedSize()
    }
}

/// .region-entry-badge: the entry's region in the exit list, an accent
/// outline (padding 1px 5px, radius 4px) around a tracked word.
struct EntryBadge: View {
    let node: UiNode
    let font: NSFont
    var radius: CGFloat = 4
    @Environment(\.look) private var look

    var body: some View {
        CSSText(node.textContent, font, look.accent.color, tracking: font.pointSize * 0.11, uppercase: true)
            .fixedSize()
            // 1px 5px inside the 1px border.
            .padding(.vertical, 2)
            .padding(.horizontal, 6)
            .overlay(RoundedRectangle(cornerRadius: radius).strokeBorder(look.accent.color, lineWidth: 1))
    }
}

/// .server-picker-overlay-item-load: how full a server is, as each region
/// style draws it. The fill's colour follows load-low/-mid/-high.
struct LoadMeter: View {
    enum Kind: Equatable {
        /// The 42x5 bar, then the percentage (0.72rem, min-width 30px,
        /// right-aligned) 6px on.
        case classic
        /// Tiles' hero: a 34x4 bar over the percentage (0.66rem), at the end.
        case tile
        /// Ledger: ten 4px cells, then the percentage (0.66rem) in the
        /// row's mono, or in the body font in a server's row.
        case ledger(mono: Bool)
        /// Chips: the bar alone as a 7px dot in a 3px halo of its colour
        /// (a 2px white ring on the current region's accent pill).
        case dot(current: Bool)
        /// Sheet and drawer: no bar; the figure (min-width 30px) with a
        /// 6px dot before it (::before), `gap` apart.
        case dotPct(size: CGFloat, gap: CGFloat)
        /// Drawer's hero card: the 42x5 bar over the figure (min-width
        /// 30px, right-aligned), 4px apart, centred.
        case stacked
        /// Poster: the figure big (1.15rem, 800, white, tracked -0.02em)
        /// and a 38x3 bar on white at 0.2: stacked, the figure over the
        /// bar 3px apart at the end (a row's column-reverse), else the bar
        /// then the figure, 6px apart (a server's row).
        case poster(stacked: Bool)
    }

    let load: UiNode
    let kind: Kind
    @Environment(\.look) private var look

    private var fill: RGBA {
        let p = look.p
        return load.has("load-high") ? p.danger : (load.has("load-mid") ? p.warning : p.success)
    }

    /// The fill's inline width, as a fraction of the bar.
    private var fraction: CGFloat {
        let pct = load.findClass("load-fill")?.css("width").flatMap { Double($0.replacingOccurrences(of: "%", with: "")) } ?? 0
        return CGFloat(max(0, min(100, pct))) / 100
    }

    private var pct: String { load.findClass("load-pct")?.textContent ?? "" }

    var body: some View {
        let p = look.p
        switch kind {
        case .classic:
            HStack(spacing: 6) {
                bar(width: 42, height: 5, track: p.border)
                number(Fonts.bodyNS(11.52))
                    .frame(minWidth: 30, alignment: .trailing)
            }
        case .tile:
            VStack(alignment: .trailing, spacing: 4) {
                bar(width: 34, height: 4, track: p.border)
                number(Fonts.bodyNS(10.56))
            }
        case .ledger(let mono):
            HStack(spacing: 6) {
                cells(track: p.border)
                number(mono ? Fonts.monoNS(10.56) : Fonts.bodyNS(10.56))
                    .frame(minWidth: 30, alignment: .trailing)
            }
        case .dot(let current):
            // box-shadow: 0 0 0 3px, outside the dot and taking no room.
            let ring: CGFloat = current ? 2 : 3
            Circle()
                .fill(fill.color)
                .frame(width: 7, height: 7)
                .background {
                    Circle()
                        .fill((current ? RGBA(1, 1, 1) : halo).color)
                        .frame(width: 7 + 2 * ring, height: 7 + 2 * ring)
                }
        case .dotPct(let size, let gap):
            // An inline flex box: the dot and the figure packed at its
            // start, whatever text-align says.
            HStack(spacing: gap) {
                Circle()
                    .fill(fill.color)
                    .frame(width: 6, height: 6)
                number(Fonts.bodyNS(size))
            }
            .frame(minWidth: 30, alignment: .leading)
        case .stacked:
            VStack(spacing: 4) {
                bar(width: 42, height: 5, track: p.border)
                number(Fonts.bodyNS(11.52))
                    .frame(minWidth: 30, alignment: .trailing)
            }
        case .poster(let stacked):
            let figure = number(Fonts.bodyNS(18.4, .heavy), color: RGBA(1, 1, 1), tracking: 18.4 * -0.02)
                .frame(minWidth: 30, alignment: .trailing)
            if stacked {
                VStack(alignment: .trailing, spacing: 3) {
                    figure
                    bar(width: 38, height: 3, track: RGBA(1, 1, 1, 0.2))
                }
            } else {
                HStack(spacing: 6) {
                    bar(width: 38, height: 3, track: RGBA(1, 1, 1, 0.2))
                    figure
                }
            }
        }
    }

    /// Chips' halo: the dot's colour at 0.18 (--warning-glow for mid).
    private var halo: RGBA {
        if load.has("load-high") { return RGBA.bytes(244, 63, 94, 0.18) }
        if load.has("load-mid") { return look.p.warningGlow }
        return RGBA.bytes(16, 185, 129, 0.18)
    }

    /// Ledger's segmented meter: a 50x8 bar, square, its track the border
    /// colour (an inset shadow), masked to ten 4px cells 1px apart from
    /// the left, as the repeating gradient runs.
    private func cells(track: RGBA) -> some View {
        ZStack(alignment: .leading) {
            Rectangle().fill(track.color)
            Rectangle().fill(fill.color)
                .frame(width: 50 * fraction)
        }
        .frame(width: 50, height: 8)
        .mask {
            HStack(spacing: 1) {
                ForEach(0..<10, id: \.self) { _ in
                    Rectangle().frame(width: 4)
                }
            }
            .frame(width: 50, alignment: .leading)
            .environment(\.layoutDirection, .leftToRight)
        }
    }

    /// .load-bar with its .load-fill: radius 3px, the fill from the start
    /// edge (a block's, so from the right under dir="rtl").
    private func bar(width: CGFloat, height: CGFloat, track: RGBA) -> some View {
        ZStack(alignment: .leading) {
            RoundedRectangle(cornerRadius: 3).fill(track.color)
            RoundedRectangle(cornerRadius: 3).fill(fill.color)
                .frame(width: width * fraction)
        }
        .frame(width: width, height: height)
        .clipShape(RoundedRectangle(cornerRadius: 3))
    }

    /// .load-pct: tabular figures, muted, right-aligned in its box.
    private func number(_ font: NSFont, color: RGBA? = nil, tracking: CGFloat = 0) -> some View {
        CSSText(pct, font, (color ?? look.p.textMuted).color, tracking: tracking, align: .trailing)
            .monospacedDigit()
    }
}

/// .region-flag: the inline flag SVG, rounded, with its 1px ring
/// (box-shadow: 0 0 0 1px, a light one in the dark theme), or cropped to a
/// circle (clip-path: circle(r) at the centre) with no ring.
struct RegionFlag: View {
    let svg: UiNode?
    let width: CGFloat
    let height: CGFloat
    var radius: CGFloat = 0
    /// The circle's diameter, when clip-path crops the flag to one.
    var circle: CGFloat?
    @Environment(\.look) private var look

    var body: some View {
        let art = Group {
            if let view = SvgView(node: svg) {
                view
            } else {
                look.p.bgElevated.color
            }
        }
        .frame(width: width, height: height)
        if let diameter = circle {
            art.mask {
                Circle().frame(width: diameter, height: diameter)
            }
        } else {
            art
                .clipShape(RoundedRectangle(cornerRadius: radius))
                .overlay(
                    RoundedRectangle(cornerRadius: radius)
                        .stroke(look.p.flagRing.color, lineWidth: 1)
                        .padding(-0.5)
                )
        }
    }
}

/// #multihopEntryPop: the entry chooser, elevated, over the hero under the
/// tiles (ServerPanel places it): a label, a wrap of chips and a hint,
/// 10px 12px 12px inside a 1px border, scrolling past its max-height.
struct MultihopPopover: View {
    let doc: UiDocument
    var maxHeight: CGFloat = 120
    @Environment(\.look) private var look

    var body: some View {
        if let pop = doc["multihopEntryPop"], pop.shown {
            let p = look.p
            let content = VStack(alignment: .leading, spacing: 0) {
                if let label = pop.findClass("multihop-entry-label") {
                    CSSText(label.textContent, Fonts.bodyNS(8.48, .bold), p.textMuted.color, tracking: 8.48 * 0.15, uppercase: true)
                        .padding(.bottom, 8)
                }
                if let chips = doc["multihopEntryChips"] {
                    FlowLayout(spacing: 6) {
                        ForEach(chips.elements.filter { $0.shown }, id: \.nid) { chip in
                            MultihopChip(chip: chip)
                        }
                    }
                }
                if let hint = doc["multihopEntryHint"], !hint.textContent.isEmpty {
                    CSSText(hint.textContent, Fonts.monoNS(10.56), p.textSecondary.color, lines: nil)
                        .padding(.top, 8)
                }
            }
            .padding(EdgeInsets(top: 11, leading: 13, bottom: 13, trailing: 13))
            .frame(maxWidth: .infinity, alignment: .leading)

            CappedHeight(max: maxHeight) {
                ViewThatFits(in: .vertical) {
                    content
                    ScrollView(.vertical) { content }
                        .scrollIndicators(.never)
                }
            }
            .background(p.bgElevated.color)
            .clipShape(RoundedRectangle(cornerRadius: 14))
            .cssBorder(p.border.color, radius: 14)
            // box-shadow: 0 14px 40px, a sigma of 20.
            .shadow(color: RGBA(0, 0, 0, 0.45).color, radius: 20, x: 0, y: 14)
            // role="dialog", named by its aria-label.
            .domGroup(pop)
        }
    }
}

/// .multihop-chip: a pill with a 20x14 flag (or the auto icon) and a name.
struct MultihopChip: View {
    let chip: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        let checked = chip.attr("aria-checked") == "true"
        NodeButton(chip) { hover in
            let fg: RGBA = (checked || hover) ? p.textPrimary : p.textSecondary
            let border: RGBA = checked ? look.accent : (hover ? p.textMuted : p.border)
            HStack(spacing: 7) {
                if let flag = chip.findClass("multihop-chip-flag") {
                    RegionFlag(svg: flag, width: 20, height: 14, radius: 2)
                } else if let auto = chip.findClass("multihop-chip-auto") {
                    NodeIcon(node: auto, size: 14, color: look.accent.color)
                        .frame(width: 20, height: 14)
                }
                CSSText(chip.findClass("multihop-chip-name")?.textContent ?? chip.textContent,
                        Fonts.bodyNS(11.84, .semibold), fg.color)
            }
            // 6px 11px 6px 8px inside the 1px border.
            .padding(EdgeInsets(top: 7, leading: 9, bottom: 7, trailing: 12))
            .background(Capsule().fill((checked ? look.accentGlow.over(p.bgElevated) : p.bgElevated).color))
            .overlay(Capsule().strokeBorder(border.color, lineWidth: 1))
            .opacity(chip.disabled ? 0.4 : 1)
            .cssTransition(hover, 0.14)
        }
    }
}

/// flex-wrap: wrap with one gap both ways, items at their natural size,
/// each line packed from the start or, with `center`, centred
/// (justify-content: center). An item marked `flowLine(maxWidth:)`
/// (flex-basis: 100%) takes a line of its own, as wide as the line up to
/// its max-width.
struct FlowLayout: Layout {
    var spacing: CGFloat = 6
    var center = false

    private struct Line {
        var items: [(index: Int, size: CGSize)] = []
        var width: CGFloat = 0
        var height: CGFloat = 0
    }

    private func lines(_ maxWidth: CGFloat, _ subviews: Subviews) -> [Line] {
        var lines: [Line] = []
        var line = Line()
        for (i, s) in subviews.enumerated() {
            let cap = s[FlowLineKey.self]
            var size: CGSize
            if let cap {
                let width = maxWidth.isFinite ? min(maxWidth, cap) : cap
                size = s.sizeThatFits(ProposedViewSize(width: width, height: nil))
                size.width = width
            } else {
                size = s.sizeThatFits(.unspecified)
            }
            if !line.items.isEmpty && (cap != nil || line.width + spacing + size.width > maxWidth) {
                lines.append(line)
                line = Line()
            }
            line.width += (line.items.isEmpty ? 0 : spacing) + size.width
            line.height = max(line.height, size.height)
            line.items.append((i, size))
            if cap != nil {
                lines.append(line)
                line = Line()
            }
        }
        if !line.items.isEmpty {
            lines.append(line)
        }
        return lines
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let all = lines(proposal.width ?? .infinity, subviews)
        let widest = all.map(\.width).max() ?? 0
        let height = all.map(\.height).reduce(0, +) + spacing * CGFloat(max(0, all.count - 1))
        return CGSize(width: proposal.width ?? widest, height: height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var y = bounds.minY
        for line in lines(bounds.width, subviews) {
            var x = bounds.minX + (center ? max(0, (bounds.width - line.width) / 2) : 0)
            for item in line.items {
                subviews[item.index].place(at: CGPoint(x: x, y: y), anchor: .topLeading,
                                           proposal: ProposedViewSize(item.size))
                x += item.size.width + spacing
            }
            y += line.height + spacing
        }
    }
}

/// flex-basis: 100% in a FlowLayout, with a max-width.
private struct FlowLineKey: LayoutValueKey {
    static let defaultValue: CGFloat? = nil
}

extension View {
    func flowLine(maxWidth: CGFloat) -> some View {
        layoutValue(key: FlowLineKey.self, value: maxWidth)
    }
}

/// A rule between a grouped list's cells (a ::before): 1px of the border
/// colour from `inset` on the physical left to the right edge.
struct SheetRule: View {
    let inset: CGFloat
    @Environment(\.look) private var look

    var body: some View {
        Rectangle()
            .fill(look.p.border.color)
            .frame(height: 1)
            .padding(look.left, inset)
    }
}
