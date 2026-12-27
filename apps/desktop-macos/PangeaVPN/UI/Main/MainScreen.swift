import AppKit
import SwiftUI

/// index.html's <main class="shell">, laid out with styles.css's numbers at
/// 640x440: .shell padding 14px (the max-width: 720px rule), the 46px
/// header, then the stage: the 268px map column and the hero card.
struct MainScreen: View {
    let doc: UiDocument
    @Environment(\.look) private var look
    @Environment(ScrollBridge.self) private var scroll

    /// What a parity preview scrolls into view to reach the page's end.
    static let end = "shell-end"

    var body: some View {
        if let logs = doc["logsSection"], logs.shown {
            // .shell scrolls, with no scrollbar: the header and the stage
            // keep the window's height (.stage's min-height) and the logs
            // panel is reached below them.
            GeometryReader { g in
                ScrollViewReader { proxy in
                    ScrollView(.vertical) {
                        VStack(spacing: 0) {
                            stage.frame(height: max(0, g.size.height - 28))
                            LogsPanel(doc: doc, section: logs)
                                .padding(.top, 12)
                                .padding(.bottom, 4)
                        }
                        .padding(14)
                        .id(Self.end)
                    }
                    .scrollIndicators(.never)
                    .onChange(of: scroll.serial) { _, _ in
                        if scroll.anchor == Self.end {
                            proxy.scrollTo(Self.end, anchor: .bottom)
                        }
                    }
                }
            }
        } else {
            stage.padding(14)
        }
    }

    private var stage: some View {
        VStack(spacing: 0) {
            HeaderBar(doc: doc)
                .frame(height: 46)
            HStack(alignment: .top, spacing: 0) {
                MapColumn(doc: doc)
                    .frame(width: 268)
                HeroCard(doc: doc)
                    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                    .clipped()
            }
            .frame(maxHeight: .infinity)
        }
    }
}

/// .header: padding 0 18px, gap 10px: the brand mark, the version, a
/// spacer, then the theme toggle and the menu button (gap 4px).
struct HeaderBar: View {
    let doc: UiDocument
    @Environment(\.look) private var look
    @Environment(UiSession.self) private var session

    var body: some View {
        HStack(spacing: 10) {
            // Brand mark: the accent in dark, the grey Linux mark (#84847c) in light.
            BrandLogo(size: 28, color: look.light ? RGBA(hex: 0x84847C).color : look.accent.color)
                // .brand-logo, role="img": the header's first element.
                .domNamed(doc["appVersion"]?.parent?.findClass("brand-logo"))
            if let v = doc["appVersion"], v.shown {
                // A <span> the page listens on (five clicks: verbose
                // errors), not a button: text to a screen reader, as it
                // was in the renderer and is in the other two shells, that
                // takes clicks all the same.
                CSSText(v.textContent, Fonts.bodyNS(10.4), look.p.textMuted.color)
                    .contentShape(Rectangle())
                    .onTapGesture { session.click(v) }
                    .padding(.leading, 6)
            }
            Spacer(minLength: 0)
            HStack(spacing: 4) {
                if let login = doc["loginBtn"], login.shown {
                    GhostButton(node: login)
                }
                ThemeToggle(node: doc["themeToggleBtn"])
                MenuButton(node: doc["menuBtn"], badge: doc["menuBadge"])
            }
        }
        .padding(.horizontal, 18)
    }
}

/// .btn-icon.theme-toggle: applyTheme() writes a text glyph into it, a sun
/// in dark and a moon in light; the tree carries it.
struct ThemeToggle: View {
    let node: UiNode?
    @Environment(\.look) private var look

    var body: some View {
        NodeButton(node) { hover in
            IconButtonChrome(hover: hover) { color in
                // line-height: 1 (.btn-icon): a box shorter than the font,
                // so the glyph sits a pixel above where Text's own line,
                // centred, puts it.
                CSSText(node?.textContent ?? "", Fonts.bodyNS(13.6, .medium), color, lineHeight: cssLineHeight(13.6, 1))
                    .fixedSize()
            }
        }
    }
}

/// The header's menu button, with its "!" badge when an update waits.
struct MenuButton: View {
    let node: UiNode?
    let badge: UiNode?
    @Environment(\.look) private var look

    var body: some View {
        NodeButton(node) { hover in
            IconButtonChrome(hover: hover) { color in
                NodeIcon(node: node, size: 17, color: color)
            }
            .overlay(alignment: .topTrailing) {
                if let badge, badge.shown {
                    MenuBadge(text: badge.textContent)
                }
            }
        }
    }
}

/// .menu-badge: a 14px amber (#eab308) dot with a black "!" on the menu
/// button's corner (top/right -2px).
struct MenuBadge: View {
    let text: String

    var body: some View {
        Text(text)
            .font(.system(size: 9, weight: .bold))
            .foregroundStyle(Color.black)
            .frame(width: 14, height: 14)
            .background(Circle().fill(RGBA(hex: 0xEAB308).color))
            .offset(x: 2, y: -2)
            .allowsHitTesting(false)
    }
}

/// .btn-icon: a 30px circle, muted until hovered (then elevated, primary).
struct IconButtonChrome<Content: View>: View {
    let hover: Bool
    var disabled = false
    @ViewBuilder let content: (Color) -> Content
    @Environment(\.look) private var look

    var body: some View {
        let color = hover ? look.p.textPrimary.color : look.p.textMuted.color
        content(color)
            .frame(width: 30, height: 30)
            .background(Circle().fill(hover ? look.p.bgElevated.color : Color.clear))
            .opacity(disabled ? 0.4 : 1)
            .cssTransition(hover, 0.16)
    }
}

/// .map-stage: the 336px map bled 58px off the left edge (its margin box
/// overflows the 268px column, so it starts at the column's edge), centred
/// vertically in the stage.
struct MapColumn: View {
    let doc: UiDocument

    var body: some View {
        GeometryReader { geo in
            DriftMapView(
                state: doc.body?.attr("data-state") ?? "DISCONNECTED",
                offline: doc.body?.attr("data-offline") == "true"
            )
            .frame(width: 336, height: 336)
            .position(x: -58 + 168, y: geo.size.height / 2)
        }
    }
}

/// .hero-card: padding 4px 20px 16px 0, a column.
struct HeroCard: View {
    let doc: UiDocument
    @Environment(\.look) private var look
    @State private var cardHeight: CGFloat = 366

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HeroState(doc: doc)
            FactsStrip(doc: doc)
                .padding(.top, 9)
            if let panel = doc["serverPanel"], panel.shown {
                ServerPanel(doc: doc, panel: panel, cardHeight: cardHeight)
                    .padding(.top, 10)
                    // The entry popover opens from it, over the actions.
                    .zIndex(1)
            }
            HeroActions(doc: doc)
                .padding(.top, 10)
            Spacer(minLength: 0)
        }
        .padding(EdgeInsets(top: 4, leading: 0, bottom: 16, trailing: 20))
        .background(GeometryReader { g in
            Color.clear
                .onAppear { cardHeight = g.size.height }
                .onChange(of: g.size.height) { _, h in cardHeight = h }
        })
        // The popover's positioning box, and overflow: hidden.
        .coordinateSpace(name: HeroCard.space)
        .clipped()
    }

    static let space = "heroCard"
}

/// .hero-state: the kicker (dot, state, PQ and split chips), the headline
/// and the one-line detail, gap 5px.
struct HeroState: View {
    let doc: UiDocument
    @Environment(\.look) private var look

    private var state: String { doc["heroCard"]?.attr("data-state") ?? doc.body?.attr("data-state") ?? "DISCONNECTED" }
    private var offline: Bool { doc["heroCard"]?.attr("data-offline") == "true" }

    /// .hero-dot and .hero-kicker strong per .hero-card[data-state] / [data-offline].
    private var colors: (dot: RGBA, glow: RGBA?, text: RGBA, pulse: Bool) {
        let p = look.p
        if offline {
            return (p.warning, p.warningGlow, p.warning, false)
        }
        switch state {
        case "CONNECTED": return (p.success, p.successGlow, p.success, false)
        case "CONNECTING", "DISCONNECTING": return (p.warning, nil, p.warning, true)
        case "ERROR": return (p.danger, nil, p.danger, false)
        case "KILL_SWITCH": return (p.warning, p.warningGlow, p.warning, false)
        default: return (p.pillDotOff, nil, p.textSecondary, false)
        }
    }

    var body: some View {
        let c = colors
        VStack(alignment: .leading, spacing: 5) {
            HStack(spacing: 7) {
                HeroDot(color: c.dot, glow: c.glow, pulse: c.pulse)
                CSSText(doc["state"]?.textContent ?? "", Fonts.bodyNS(10.56, .bold), c.text.color,
                        tracking: 10.56 * 0.16, uppercase: true)
                    .cssTransition(state, 0.4)
                if let pq = doc["heroPq"], pq.shown {
                    HeroChip(node: pq, labelClass: "hero-pq-label", ink: look.p.success, iconSize: 13,
                             tracking: 0.1, background: .gradient, borderMix: 0.38)
                }
                if let split = doc["heroSplit"], split.shown {
                    HeroChip(node: split, labelClass: "hero-split-label", ink: look.accent, iconSize: 12,
                             tracking: 0.06, background: .glow, borderMix: 0.38)
                }
                // .hero-split.hero-inspect: the split chip in the warning colour.
                if let inspect = doc["heroInspect"], inspect.shown {
                    HeroChip(node: inspect, labelClass: "hero-split-label", ink: look.p.warning, iconSize: 12,
                             tracking: 0.06, background: .tint, borderMix: 0.38)
                        .help(inspect.attr("title") ?? "")
                }
                // .hero-split.hero-dns: the split chip in grey.
                if let dns = doc["heroTailscaleDns"], dns.shown {
                    HeroChip(node: dns, labelClass: "hero-split-label", ink: look.p.textSecondary, iconSize: 12,
                             tracking: 0.06, background: .tint, borderMix: 0.38)
                        .help(dns.attr("title") ?? "")
                }
            }
            HeroHeadline(node: doc["heroHeadline"])
            // One line, always: a long error scrolls inside the strip.
            CSSText(doc["detail"]?.textContent ?? "", Fonts.bodyNS(11.52), look.p.textMuted.color, lineHeight: cssLineHeight(11.52, 1.35))
                .frame(height: 11.52 * 1.35, alignment: .topLeading)
                .clipped()
        }
    }
}

/// .hero-dot: 6px, 4px in from the edge, with its 4px glow ring when lit;
/// connecting pulses (opacity 1 to 0.35, 1.6s). The ring is a box-shadow:
/// it takes no room, so the kicker is as tall as its text (12px) unless a
/// chip (18px) is in it.
struct HeroDot: View {
    let color: RGBA
    let glow: RGBA?
    let pulse: Bool

    var body: some View {
        TimelineView(.animation(paused: !pulse)) { t in
            let phase = t.date.timeIntervalSinceReferenceDate.truncatingRemainder(dividingBy: 1.6) / 1.6
            let alpha = pulse ? 0.35 + 0.65 * (0.5 + 0.5 * cos(phase * 2 * .pi)) : 1
            ZStack {
                Circle().fill(glow?.color ?? .clear).frame(width: 14, height: 14)
                Circle().fill(color.color).frame(width: 6, height: 6).opacity(alpha)
            }
            .frame(width: 14, height: 6)
        }
        // margin-left 4px puts the 6px dot at 4..10; the ring reaches 0..14.
        .padding(.trailing, -4)
        .animation(.easeInOut(duration: 0.4), value: color)
    }
}

/// .hero-pq / .hero-split / .hero-inspect / .hero-dns: an 18px pill with an
/// icon and a tracked label. Its fill is the ink's gradient (16% to 4%), the
/// accent's glow, or the ink at 14% (the last two's color-mix).
struct HeroChip: View {
    enum Fill { case gradient, glow, tint }
    let node: UiNode
    let labelClass: String
    let ink: RGBA
    let iconSize: CGFloat
    let tracking: CGFloat
    let background: Fill
    let borderMix: Double
    @Environment(\.look) private var look

    var body: some View {
        let size: CGFloat = 9.92
        let flat: Color = background == .tint ? ink.alpha(0.14).color : look.accentGlow.color
        HStack(spacing: 4) {
            NodeIcon(node: node, size: iconSize, color: ink.color)
            CSSText(node.findClass(labelClass)?.textContent ?? "", Fonts.bodyNS(size, .bold), ink.color, tracking: size * tracking)
        }
        .padding(.leading, 5)
        .padding(.trailing, 7)
        .frame(height: 18)
        .background(
            Capsule().fill(background == .gradient
                ? AnyShapeStyle(LinearGradient(colors: [ink.alpha(0.16).color, ink.alpha(0.04).color],
                                               startPoint: .topLeading, endPoint: .bottomTrailing))
                : AnyShapeStyle(flat))
        )
        .overlay(Capsule().strokeBorder(ink.alpha(borderMix).color, lineWidth: 1))
        // role="img": one image under the chip's aria-label, not its
        // icon and its two letters.
        .domNamed(node)
    }
}

/// .hero-headline: Sora's fallback (Helvetica) at 1.4rem, weight 300, with
/// the emphasised word in a <strong> at 700.
struct HeroHeadline: View {
    let node: UiNode?
    @Environment(\.look) private var look

    var body: some View {
        let size: CGFloat = 22.4
        let light = Fonts.displayNS(size, weight: 300)
        let bold = Fonts.displayNS(size, weight: 700)
        var text = Text("")
        for child in node?.children ?? [] {
            if child.isText {
                text = text + Text(child.text ?? "").font(Font(light as CTFont))
            } else {
                text = text + Text(child.textContent).font(Font(child.tag == "strong" ? bold as CTFont : light as CTFont))
            }
        }
        // The line Text sets for the two faces together.
        let own = max(textLineHeight(light), textLineHeight(bold))
        let lineHeight = cssLineHeight(size, 1.1)
        // Where Blink puts the baseline: its ascent for Helvetica is
        // raised (blinkAscentAdjust), and the line hangs from the floored
        // half-leading, negative here. At 22.4px: 19px down a 24.64px
        // line, where Text's own ascent puts it 17.
        let raised = blinkAscentAdjust(light)
        let above = max(0, ((lineHeight - cssNormalLineHeight(light)) / 2).rounded(.down) + raised)
        return text
            .tracking(-0.03 * size)
            .foregroundStyle(look.p.textPrimary.color)
            .lineSpacing(max(0, lineHeight - own))
            .padding(.top, above)
            // Negative when Text's line is taller than what is left.
            .padding(.bottom, lineHeight - own - above)
            .fixedSize(horizontal: false, vertical: true)
            .domText(node)
    }
}

/// .hero-facts: four columns sized to content (repeat(4, minmax(0, auto))),
/// a hairline above, hairlines between.
struct FactsStrip: View {
    let doc: UiDocument
    @Environment(\.look) private var look

    var body: some View {
        let facts = doc["heroCard"]?.findClass("hero-facts")?.elements.filter { $0.has("fact") } ?? []
        VStack(alignment: .leading, spacing: 0) {
            Rectangle().fill(look.p.borderSubtle.color).frame(height: 1)
            FactsLayout {
                ForEach(Array(facts.enumerated()), id: \.offset) { i, fact in
                    FactCell(fact: fact, first: i == 0, last: i == facts.count - 1)
                }
            }
            .padding(.top, 8)
        }
    }
}

struct FactCell: View {
    let fact: UiNode
    let first: Bool
    let last: Bool
    @Environment(\.look) private var look

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            CSSText(fact.findClass("fact-key")?.textContent ?? "", Fonts.bodyNS(9.28, .bold), look.p.textSecondary.color,
                    tracking: 0.928, uppercase: true)
            CSSText(fact.findClass("fact-value")?.textContent ?? "", Fonts.monoNS(12.8), look.p.textPrimary.color, tracking: -0.256)
                .truncationMode(.tail)
                .padding(.top, 3)
        }
        .padding(.leading, first ? 0 : 7)
        // 7px and the border, which is laid out (the hairline overlay is not).
        .padding(.trailing, last ? 0 : 8)
        .frame(maxWidth: .infinity, alignment: .leading)
        .overlay(alignment: .trailing) {
            if !last {
                Rectangle().fill(look.p.borderSubtle.color).frame(width: 1)
            }
        }
    }
}

/// grid-template-columns: repeat(n, minmax(0, auto)): each column is its
/// content's width plus an equal share of what is left.
struct FactsLayout: Layout {
    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        var sum: CGFloat = 0
        var height: CGFloat = 0
        for s in subviews {
            let size = s.sizeThatFits(.unspecified)
            sum += size.width
            height = max(height, size.height)
        }
        return CGSize(width: proposal.width ?? sum, height: height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let widths = subviews.map { $0.sizeThatFits(.unspecified).width }
        let sum = widths.reduce(0, +)
        let share = subviews.isEmpty ? 0 : (bounds.width - sum) / CGFloat(subviews.count)
        var x = bounds.minX
        for (i, s) in subviews.enumerated() {
            let w = max(0, widths[i] + share)
            s.place(at: CGPoint(x: x, y: bounds.minY), anchor: .topLeading, proposal: ProposedViewSize(width: w, height: bounds.height))
            x += w
        }
    }
}

/// .hero-server: the label, the region tiles, then the row of "All
/// regions", Multihop and the rotate button.
struct ServerPanel: View {
    let doc: UiDocument
    let panel: UiNode
    /// The hero card's height, for the entry popover's max-height.
    var cardHeight: CGFloat = 366
    @Environment(\.look) private var look

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            // Drawer hides the label: its card says it.
            if let label = doc["heroServerLabel"], label.shown, look.region != .drawer {
                CSSText(label.textContent, Fonts.bodyNS(8.48, .bold), look.p.textMuted.color, tracking: 8.48 * 0.15, uppercase: true)
                    .padding(.bottom, 7)
            }
            if let slots = doc["regionSlots"] {
                RegionSlots(slots: slots)
                    .overlay(alignment: .topLeading) {
                        if let pop = doc["multihopEntryPop"], pop.shown {
                            // openEntryPop in index.ts: 6px under the tiles,
                            // across the card's content, and no taller than
                            // the card has left below less 12px (120 at
                            // least): past that it scrolls.
                            GeometryReader { g in
                                let top = g.frame(in: .named(HeroCard.space)).maxY + 6
                                MultihopPopover(doc: doc, maxHeight: max(120, cardHeight - top - 12))
                                    .fixedSize(horizontal: false, vertical: true)
                                    .offset(y: g.size.height + 6)
                            }
                        }
                    }
                    .zIndex(1)
            }
            ServerActions(doc: doc)
                .padding(.top, actionsGap)
        }
    }

    /// .hero-server-actions' margin-top, which some region styles change.
    private var actionsGap: CGFloat {
        switch look.region {
        case .ledger: return 0
        case .chips: return 6
        case .drawer: return 8
        default: return 7
        }
    }
}

/// .hero-server-actions: gap 7px, packed from the start: with the "All
/// regions" button hidden, Multihop and the rotate button lead.
struct ServerActions: View {
    let doc: UiDocument
    @Environment(\.look) private var look

    var body: some View {
        HStack(spacing: 7) {
            if let more = doc["serverPickerBtn"], more.shown {
                RegionMoreButton(node: more, doc: doc)
            }
            if let mh = doc["multihopBtn"], mh.shown {
                MultihopButton(node: mh)
            }
            if let rotate = doc["serverRotateBtn"], rotate.shown {
                NodeButton(rotate) { hover in
                    IconButtonChrome(hover: hover, disabled: rotate.disabled) { color in
                        NodeIcon(node: rotate, size: 17, color: color)
                    }
                }
            }
        }
        .frame(minHeight: 30)
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// .region-more (#serverPickerBtn), the door to the full list, as the
/// region style draws it: the icon in a 25px cell where the style keeps
/// it, the label, and the count of regions left out (which keeps its own
/// colour when the label takes the accent on hover). It takes the row's
/// free width (flex: 1), but in chips (flex: none).
struct RegionMoreButton: View {
    let node: UiNode
    let doc: UiDocument
    @Environment(\.look) private var look

    var body: some View {
        NodeButton(node) { hover in
            chrome(hover: hover)
                .opacity(node.disabled ? 0.5 : 1)
                .cssTransition(hover, 0.14)
        }
        .frame(maxWidth: look.region == .chips ? nil : CGFloat.infinity)
    }

    private var label: String { doc["serverPickerLabel"]?.textContent ?? "" }
    private var count: String { doc["regionMoreCount"]?.textContent ?? "" }

    @ViewBuilder
    private func chrome(hover: Bool) -> some View {
        switch look.region {
        case .tiles:
            // A bare link-like row (padding 6px 4px), the label underlined.
            spread(hover: hover, underline: true)
                .padding(EdgeInsets(top: 6, leading: 4, bottom: 6, trailing: 4))
        case .ledger:
            // A table row, 8px 4px over the rows' 1px rule: no icon, the
            // label in uppercase mono after an arrow (::before "→ "), the
            // surface on hover.
            spread(hover: hover, icon: false, font: Fonts.monoNS(10.88, .semibold), tracking: 10.88 * 0.08,
                   uppercase: true, prefix: "\u{2192} ")
                .padding(EdgeInsets(top: 8, leading: 4, bottom: 9, trailing: 4))
                .background(hover ? look.p.bgSurface.color : Color.clear)
                .overlay(alignment: .bottom) {
                    Rectangle().fill(look.p.border.color).frame(height: 1)
                }
        case .chips:
            // A pill as wide as its words, padding 7px 14px inside a solid
            // 1px border (the accent on hover); no icon, and the count
            // straight after the label, the gap still there when it is
            // empty, "· " before it when not.
            HStack(spacing: 10) {
                CSSText(label, Fonts.bodyNS(12.48, .semibold), ink(hover))
                CSSText(count.isEmpty ? "" : "\u{00B7} " + count, Fonts.monoNS(10.56), look.p.textSecondary.color)
            }
            .padding(.vertical, 8)
            .padding(.horizontal, 15)
            .overlay(Capsule().strokeBorder((hover ? look.accent : look.p.border).color, lineWidth: 1))
        case .sheet:
            // A grouped-list cell: no border, radius 14, the surface,
            // padding 9px 12px; no icon, the label (0.82rem, 500) in the
            // accent whatever the hover, and a "›" after the count
            // (::after, there when the count is empty too) in the system
            // font at 1rem.
            spread(hover: hover, icon: false, font: Fonts.bodyNS(13.12, .medium), color: look.accent.color,
                   suffix: " \u{203A}", suffixFont: Fonts.bodyNS(16))
                .padding(.vertical, 9)
                .padding(.horizontal, 12)
                .background(RoundedRectangle(cornerRadius: 14).fill(look.p.bgSurface.color))
        case .poster:
            // Radius 16, padding 10px 14px inside a solid 1px border, which
            // keeps its colour on hover (the style's rule is as specific
            // as the base hover rule, and later): only the icon and the
            // label take the accent.
            spread(hover: hover)
                .padding(.vertical, 11)
                .padding(.horizontal, 15)
                .overlay(RoundedRectangle(cornerRadius: 16).strokeBorder(look.p.border.color, lineWidth: 1))
        case .drawer:
            // Its content centred, padding 8px 12px inside a 1px border
            // that keeps its colour on hover (as poster's), radius 12; no
            // icon; the count 6px further on (margin-left, physical) with
            // an arrow after it (::after " →", there when it is empty
            // too).
            HStack(spacing: 10) {
                CSSText(label, Fonts.bodyNS(12.48, .semibold), ink(hover))
                countText(suffix: " \u{2192}")
                    .padding(look.left, 6)
            }
            .frame(maxWidth: .infinity)
            .padding(.vertical, 9)
            .padding(.horizontal, 13)
            .overlay(RoundedRectangle(cornerRadius: 12).strokeBorder(look.p.border.color, lineWidth: 1))
        default:
            // Classic: 7px 11px inside a dashed 1px border, radius 11px;
            // solid and in the accent on hover.
            spread(hover: hover)
                .padding(.vertical, 8)
                .padding(.horizontal, 12)
                .overlay {
                    RoundedRectangle(cornerRadius: 11)
                        .strokeBorder(hover ? look.accent.color : look.p.border.color,
                                      style: StrokeStyle(lineWidth: 1, dash: hover ? [] : [3, 3]))
                }
        }
    }

    /// The label's colour: secondary, the accent on hover.
    private func ink(_ hover: Bool) -> Color {
        hover ? look.accent.color : look.p.textSecondary.color
    }

    /// The icon, the label and the count, 10px apart, the count pushed to
    /// the end by its margin-left: auto. That margin is physical: under
    /// dir="rtl" it is past the count, which then keeps by the label.
    private func spread(hover: Bool, icon: Bool = true, font: NSFont = Fonts.bodyNS(12.48, .semibold),
                        tracking: CGFloat = 0, uppercase: Bool = false, prefix: String = "",
                        underline: Bool = false, color fixed: Color? = nil, suffix: String = "",
                        suffixFont: NSFont? = nil) -> some View {
        let color = fixed ?? ink(hover)
        return HStack(spacing: 0) {
            if icon {
                NodeIcon(node: node.findClass("region-more-icon"), size: 16, color: color)
                    .frame(width: 25)
                    .padding(.trailing, 10)
            }
            CSSText(prefix + label, font, color, tracking: tracking, uppercase: uppercase,
                    underlineOffset: underline ? 3 : nil)
            if look.rtl {
                Color.clear.frame(width: 10, height: 0)
            } else {
                Spacer(minLength: 10)
            }
            countText(suffix: suffix, suffixFont: suffixFont)
            if look.rtl {
                Spacer(minLength: 0)
            }
        }
    }

    /// .region-more-count (mono, 0.66rem, secondary) with what a style's
    /// ::after adds, in the count's font or in `suffixFont`, on one
    /// baseline: the line is the bigger font's, the count dropped to it.
    @ViewBuilder
    private func countText(suffix: String = "", suffixFont: NSFont? = nil) -> some View {
        let mono = Fonts.monoNS(10.56)
        let ink = look.p.textSecondary.color
        if let big = suffixFont {
            HStack(alignment: .top, spacing: 0) {
                CSSText(count, mono, ink)
                    .padding(.top, max(0, big.ascender.rounded() - mono.ascender.rounded()))
                CSSText(suffix, big, ink)
            }
        } else {
            CSSText(count + suffix, mono, ink)
        }
    }
}

/// .btn-icon.multihop-btn: an outlined toggle; aria-pressed paints it accent.
struct MultihopButton: View {
    let node: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let pressed = node.attr("aria-pressed") == "true"
        NodeButton(node) { hover in
            let color: Color = pressed ? look.accent.color : (hover ? look.p.textPrimary.color : look.p.textSecondary.color)
            HStack(spacing: 6) {
                NodeIcon(node: node, size: 16, color: color)
                CSSText(node.findTag("span")?.textContent ?? "", Fonts.bodyNS(11.52, .semibold), color)
            }
            // 0 10px and the 1px border, inside the 30px height.
            .padding(.horizontal, 11)
            .frame(height: 30)
            .background(RoundedRectangle(cornerRadius: 10).fill(
                hover ? look.p.bgElevated.color : (pressed ? look.accentGlow.color : Color.clear)))
            .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(pressed ? look.accent.color : look.p.border.color, lineWidth: 1))
            .opacity(node.disabled ? 0.4 : 1)
            .cssTransition(hover, 0.16)
        }
    }
}

/// .hero-actions: Connect (.btn-primary.btn-lg) or Disconnect (.btn-quiet.btn-lg).
struct HeroActions: View {
    let doc: UiDocument

    var body: some View {
        VStack(spacing: 8) {
            if let c = doc["serverConnectBtn"], c.shown {
                LargeButton(node: c, kind: .primary)
            }
            if let d = doc["serverDisconnectBtn"], d.shown {
                LargeButton(node: d, kind: .quiet)
            }
        }
    }
}

/// .btn-lg in its families: padding 10px 24px, 0.9rem/600, a pill, a 1px
/// border (transparent on the filled ones).
struct LargeButton: View {
    enum Kind { case primary, quiet, ghost, danger }
    let node: UiNode
    let kind: Kind
    @Environment(\.look) private var look

    var body: some View {
        NodeButton(node) { hover in
            let p = look.p
            let (bg, fg, border): (Color, Color, Color) = {
                switch kind {
                case .primary:
                    return ((hover ? look.accentHover : look.accent).color, look.accentText.color, .clear)
                case .quiet:
                    return hover
                        ? (p.danger.alpha(0.07).color, p.danger.color, p.danger.color)
                        : (.clear, p.textSecondary.color, p.border.color)
                case .ghost:
                    return ((hover ? p.btnGhostHover : p.btnGhostBg).color, p.btnGhostText.color, .clear)
                case .danger:
                    return ((hover ? p.dangerHover : p.danger).color, .white, .clear)
                }
            }()
            CSSText(node.textContent, Fonts.bodyNS(14.4, .semibold), fg, align: .center)
                .frame(maxWidth: .infinity)
                .padding(.vertical, 11)
                .padding(.horizontal, 25)
                .background(Capsule().fill(bg))
                .overlay(Capsule().strokeBorder(border, lineWidth: 1))
                .opacity(node.disabled ? 0.4 : 1)
                .cssTransition(hover)
        }
    }
}

/// .btn-ghost in its default size: 0.85rem, padding 10px 14px, a pill.
struct GhostButton: View {
    let node: UiNode
    var fontSize: CGFloat = 13.6
    /// The rule's padding plus the button's 1px transparent border.
    var inset = CGSize(width: 15, height: 11)
    /// Set where a flex row stretches the button to its own height.
    var height: CGFloat?
    @Environment(\.look) private var look

    var body: some View {
        NodeButton(node) { hover in
            CSSText(node.textContent, Fonts.bodyNS(fontSize, .medium), look.p.btnGhostText.color, align: .center)
                .padding(.vertical, inset.height)
                .padding(.horizontal, inset.width)
                .frame(height: height)
                .background(Capsule().fill((hover ? look.p.btnGhostHover : look.p.btnGhostBg).color))
                .opacity(node.disabled ? 0.4 : 1)
                .cssTransition(hover)
        }
    }
}

/// .hero-message: fixed at left 14px, bottom 12px, max 260px, muted.
struct HeroMessage: View {
    let doc: UiDocument
    /// Under an overlay, and so out of a screen reader's reach. Said of
    /// the text and not of this view, which is the window's size: a lone
    /// element takes the frame of the view the flag is on.
    var away = false
    @Environment(\.look) private var look

    var body: some View {
        let text = doc["uiMessage"]?.textContent ?? ""
        if !text.isEmpty {
            CSSText(text, Fonts.bodyNS(10.88), look.p.textMuted.color, lines: nil)
                .domLayerAway(away)
                .frame(maxWidth: 260, alignment: .leading)
                .padding(.leading, 14)
                .padding(.bottom, 12)
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .bottomLeading)
                .allowsHitTesting(false)
        }
    }
}
