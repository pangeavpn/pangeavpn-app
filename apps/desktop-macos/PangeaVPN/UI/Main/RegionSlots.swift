import AppKit
import SwiftUI

/// #regionSlots: the hero's one or two region rows. Tiles (the default
/// region style) lays them out as a two-column grid of flag-first cards;
/// every other style falls back to the classic stacked rows.
struct RegionSlots: View {
    let slots: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let rows = slots.elements.filter { $0.has("region-row") && $0.shown }
        let multihop = slots.has("is-multihop")
        if look.regionStyle == "tiles" {
            // grid-template-columns: 1fr 1fr; gap 8px (column-gap 22px with
            // the multihop arrow between the two).
            let columnGap: CGFloat = multihop ? 22 : 8
            Grid(horizontalSpacing: columnGap, verticalSpacing: 8) {
                ForEach(Array(stride(from: 0, to: rows.count, by: 2)), id: \.self) { i in
                    GridRow {
                        RegionRow(row: rows[i], variant: .tile, multihop: multihop)
                        if i + 1 < rows.count {
                            RegionRow(row: rows[i + 1], variant: .tile, multihop: multihop)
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
        } else {
            VStack(spacing: 7) {
                ForEach(rows, id: \.nid) { row in
                    RegionRow(row: row, variant: .classic, multihop: multihop)
                }
            }
        }
    }
}

/// One .region-row: the flag, the name over the sub line, and either the
/// load meter or, in multihop, the Entry/Exit tag.
struct RegionRow: View {
    /// picker: the full list's roomier row; head: a picker row inside a
    /// .region-wrap, which draws the border and fill itself.
    enum Variant { case tile, classic, picker, head }
    let row: UiNode
    let variant: Variant
    var multihop = false
    @Environment(\.look) private var look

    private var current: Bool { row.attr("aria-current") == "true" }
    private var entrySlot: Bool { row.has("region-entry-slot") }
    private var missing: Bool { row.has("is-missing") }

    var body: some View {
        NodeButton(row) { hover in
            switch variant {
            case .tile: tile(hover: hover)
            case .classic, .picker, .head: classic(hover: hover)
            }
        }
        .opacity(row.disabled ? 0.5 : 1)
    }

    // MARK: Tiles

    /// padding 12px inside a 1px border, radius 14px; the flag (38x27) on
    /// the first row, the text on the second, the load meter pinned top-end.
    private func tile(hover: Bool) -> some View {
        let p = look.p
        let borderColor: RGBA = current ? look.accent : (hover ? p.textMuted : p.borderSubtle)
        return VStack(alignment: .leading, spacing: 10) {
            RegionFlag(svg: row.findClass("region-flag"), width: 38, height: 27, radius: 5)
            texts(nameSize: 14.72, nameWeight: .bold, subSize: 9.92, subOpacity: 0.8)
        }
        // 12px padding inside a 1px border, which strokeBorder leaves out.
        .padding(13)
        .frame(maxWidth: .infinity, alignment: .leading)
        .overlay(alignment: .topTrailing) {
            trailing(tile: true)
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

    // MARK: Classic

    /// padding 7px 11px, radius 11px, gap 8px; the picker's list uses
    /// bigger rows (13px 12px, gap 12px, a 30x21 flag).
    private func classic(hover: Bool) -> some View {
        let p = look.p
        let picker = variant == .picker || variant == .head
        let bare = variant == .head
        let borderColor: RGBA = current ? look.accent : (hover ? p.textMuted : p.borderSubtle)
        return HStack(spacing: picker ? 12 : 8) {
            RegionFlag(svg: row.findClass("region-flag"), width: picker ? 30 : 25, height: picker ? 21 : 18, radius: 2.5)
            texts(nameSize: picker ? 14.4 : 13.12, nameWeight: .semibold, subSize: picker ? 9.92 : 10.56,
                  subOpacity: 1, subTop: picker ? 3 : 1)
            Spacer(minLength: 0)
            trailing(tile: false)
        }
        // The CSS border takes a pixel each side that strokeBorder does not;
        // the head's border is its wrap's, which pads itself.
        .padding(.vertical, (picker ? 13 : 7) + (bare ? 0 : 1))
        .padding(.horizontal, (picker ? 12 : 11) + (bare ? 0 : 1))
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: 11).fill(bare ? Color.clear : (current ? look.accentGlow.over(p.bgSurface) : p.bgSurface).color))
        .overlay(
            RoundedRectangle(cornerRadius: 11)
                .strokeBorder(bare ? Color.clear : borderColor.color, style: StrokeStyle(lineWidth: 1, dash: entrySlot ? [4, 3] : []))
        )
        .cssTransition(hover, 0.14)
    }

    // MARK: Parts

    private func texts(nameSize: CGFloat, nameWeight: NSFont.Weight, subSize: CGFloat, subOpacity: Double,
                       subTop: CGFloat = 1) -> some View {
        let p = look.p
        let nameColor = missing ? p.warning : p.textPrimary
        return VStack(alignment: .leading, spacing: 0) {
            CSSText(row.findClass("region-name")?.textContent ?? "", Fonts.bodyNS(nameSize, nameWeight), nameColor.color)
                .truncationMode(.tail)
            if let sub = row.findClass("region-sub"), sub.shown, !sub.textContent.isEmpty {
                // line-height: normal, as Chromium rounds Menlo's metrics:
                // Text's own line ran a pixel over.
                CSSText(sub.textContent, Fonts.monoNS(subSize), p.textSecondary.color,
                        lineHeight: cssNormalLineHeight(Fonts.monoNS(subSize)))
                    .truncationMode(.tail)
                    .opacity(subOpacity)
                    .padding(.top, subTop)
            }
        }
    }

    /// The load meter (bar and percentage) or the multihop role tag.
    @ViewBuilder
    private func trailing(tile: Bool) -> some View {
        if let role = row.findClass("region-role"), role.shown {
            CSSText(role.textContent, Fonts.bodyNS(8, .bold), look.p.textMuted.color, tracking: 8 * 0.14, uppercase: true)
        } else if !multihop, let load = row.findClass("server-picker-overlay-item-load"), load.shown {
            LoadMeter(load: load, tile: tile)
        }
    }
}

/// .server-picker-overlay-item-load: a bar filled by load (green, amber,
/// red) and the percentage. Tiles stack them (34x4, gap 4) at the end.
struct LoadMeter: View {
    let load: UiNode
    let tile: Bool
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        let fillColor: RGBA = load.has("load-high") ? p.danger : (load.has("load-mid") ? p.warning : p.success)
        let pct = load.findClass("load-fill")?.css("width").flatMap { Double($0.replacingOccurrences(of: "%", with: "")) } ?? 0
        let barWidth: CGFloat = tile ? 34 : 42
        let barHeight: CGFloat = tile ? 4 : 5
        let bar = ZStack(alignment: .leading) {
            RoundedRectangle(cornerRadius: 3).fill(p.border.color)
            RoundedRectangle(cornerRadius: 3).fill(fillColor.color)
                .frame(width: barWidth * CGFloat(max(0, min(100, pct))) / 100)
        }
        .frame(width: barWidth, height: barHeight)
        .clipShape(RoundedRectangle(cornerRadius: 3))
        let text = CSSText(load.findClass("load-pct")?.textContent ?? "", Fonts.bodyNS(tile ? 10.56 : 11.52), p.textMuted.color,
                           align: .trailing)
            .monospacedDigit()
        if tile {
            VStack(alignment: .trailing, spacing: 4) {
                bar
                text
            }
        } else {
            HStack(spacing: 8) {
                bar
                text.frame(minWidth: 30, alignment: .trailing)
            }
        }
    }
}

/// .region-flag: the inline flag SVG, rounded, with its 1px ring.
struct RegionFlag: View {
    let svg: UiNode?
    let width: CGFloat
    let height: CGFloat
    let radius: CGFloat
    @Environment(\.look) private var look

    var body: some View {
        Group {
            if let view = SvgView(node: svg) {
                view
            } else {
                look.p.bgElevated.color
            }
        }
        .frame(width: width, height: height)
        .clipShape(RoundedRectangle(cornerRadius: radius))
        .overlay(
            RoundedRectangle(cornerRadius: radius)
                .stroke(look.p.flagRing.color, lineWidth: 1)
                .padding(-0.5)
        )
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

/// flex-wrap: wrap with one gap both ways, items at their natural size.
struct FlowLayout: Layout {
    var spacing: CGFloat = 6

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let maxWidth = proposal.width ?? .infinity
        var x: CGFloat = 0
        var y: CGFloat = 0
        var lineHeight: CGFloat = 0
        var widest: CGFloat = 0
        for s in subviews {
            let size = s.sizeThatFits(.unspecified)
            if x > 0 && x + size.width > maxWidth {
                y += lineHeight + spacing
                x = 0
                lineHeight = 0
            }
            x += size.width + spacing
            lineHeight = max(lineHeight, size.height)
            widest = max(widest, x - spacing)
        }
        return CGSize(width: proposal.width ?? widest, height: y + lineHeight)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var x = bounds.minX
        var y = bounds.minY
        var lineHeight: CGFloat = 0
        for s in subviews {
            let size = s.sizeThatFits(.unspecified)
            if x > bounds.minX && x + size.width > bounds.maxX {
                y += lineHeight + spacing
                x = bounds.minX
                lineHeight = 0
            }
            s.place(at: CGPoint(x: x, y: y), anchor: .topLeading, proposal: ProposedViewSize(size))
            x += size.width + spacing
            lineHeight = max(lineHeight, size.height)
        }
    }
}
