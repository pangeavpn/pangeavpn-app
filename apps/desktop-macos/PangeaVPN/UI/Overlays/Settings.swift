import AppKit
import SwiftUI

/// #settingsOverlay: the 228px rail (title, close, the section nav, the
/// account actions) and the pane: either #settingsPane's stacked sections
/// or whichever subpane (transport, provisioning, split tunnel) is open.
/// It slides in from the end edge when .visible.
struct SettingsOverlay: View {
    let doc: UiDocument
    let overlay: UiNode
    @Environment(\.look) private var look
    @State private var appeared = false

    static func isOpen(_ overlay: UiNode) -> Bool { overlay.has("visible") }

    var body: some View {
        let p = look.p
        let panes = overlay.elements.filter { $0.has("settings-pane") && $0.shown }
        // A shown subpane replaces the section list.
        let pane = panes.first { $0.has("settings-subpane") } ?? panes.first
        HStack(spacing: 0) {
            SettingsRail(doc: doc, rail: overlay.findClass("settings-rail"))
                .frame(width: 228)
                .frame(maxHeight: .infinity)
                .background(p.bgSurface.color)
                .overlay(alignment: .trailing) {
                    Rectangle().fill(p.borderSubtle.color).frame(width: 1)
                }
            if let pane {
                SettingsPane(pane: pane)
                    .id(pane.nid)
            } else {
                Spacer(minLength: 0)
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

struct SettingsRail: View {
    let doc: UiDocument
    let rail: UiNode?
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                CSSText(rail?.findClass("settings-rail-title")?.textContent ?? "", Fonts.bodyNS(16.8, .semibold),
                        p.textPrimary.color, tracking: -0.168)
                    .domText(rail?.findClass("settings-rail-title"))
                Spacer(minLength: 0)
                if let close = doc["settingsOverlayCloseBtn"] {
                    CloseButton(node: close).scaleEffect(28.0 / 32.0).frame(width: 28, height: 28)
                }
            }
            .padding(.horizontal, 4)

            if let nav = doc["settingsNav"] {
                ScrollView(.vertical) {
                    VStack(spacing: 2) {
                        ForEach(nav.elements.filter { $0.has("settings-nav-item") && $0.shown }, id: \.nid) { item in
                            SettingsNavItem(item: item)
                        }
                    }
                }
                .scrollIndicators(.never)
                .frame(maxHeight: .infinity)
            }

            if let actions = doc["settingsAccountActions"], actions.shown {
                VStack(spacing: 0) {
                    ForEach(actions.elements.filter { $0.has("settings-action") && $0.shown }, id: \.nid) { action in
                        SettingsAction(node: action)
                    }
                }
                .padding(.top, 8)
                .overlay(alignment: .top) {
                    Rectangle().fill(p.borderSubtle.color).frame(height: 1)
                }
            }
        }
        .padding(.vertical, 12)
        // 10px each side, and the border on the trailing edge, which is
        // inside the rail's 228px.
        .padding(.leading, 10)
        .padding(.trailing, 11)
    }
}

/// .settings-nav-item: an 18px icon, the title over its current value;
/// .is-active tints the row and the icon and value in the accent.
struct SettingsNavItem: View {
    let item: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        let active = item.has("is-active")
        NodeButton(item) { hover in
            HStack(spacing: 9) {
                NodeIcon(node: item.findClass("set-icon"), size: 18, color: (active ? look.accent : p.textMuted).color)
                VStack(alignment: .leading, spacing: 0) {
                    CSSText(item.findClass("set-title")?.textContent ?? "", Fonts.bodyNS(12.8, .semibold), p.textPrimary.color,
                            lineHeight: cssLineHeight(12.8, 1.25), lines: 2)
                    if let value = item.findClass("set-value"), !value.textContent.isEmpty {
                        // line-height: normal, which Chrome makes 13px for
                        // the mono stack at 0.68rem (the oracle's 44.98px
                        // row pitch); AppKit's natural height is ~14.
                        CSSText(value.textContent, Fonts.monoNS(10.88), (active ? look.accent : p.textSecondary).color,
                                lineHeight: 13)
                            .truncationMode(.tail)
                    }
                }
                Spacer(minLength: 0)
            }
            .padding(.vertical, 7)
            .padding(.horizontal, 10)
            .background(RoundedRectangle(cornerRadius: 9).fill(active ? look.accentGlow.color : (hover ? p.bgElevated.color : .clear)))
            .cssTransition(hover, 0.14)
        }
    }
}

/// .settings-action: a quiet row (Devices, Sign out in the danger colour,
/// the subscription link) with an optional mono value under it.
struct SettingsAction: View {
    let node: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        let danger = node.has("settings-action-danger")
        NodeButton(node) { hover in
            HStack(spacing: 8) {
                VStack(alignment: .leading, spacing: 1) {
                    if let copy = node.findClass("settings-account-sub-copy") {
                        HStack(alignment: .firstTextBaseline, spacing: 10) {
                            CSSText(copy.elements.first?.textContent ?? "", Fonts.bodyNS(12.48, .semibold), p.textPrimary.color)
                            Spacer(minLength: 0)
                            if let value = copy.findClass("settings-action-value") {
                                CSSText(value.textContent, Fonts.monoNS(9.6),
                                        (value.has("account-subscription-warn") ? p.warning : p.textSecondary).color, lineHeight: 11)
                                    .truncationMode(.tail)
                            }
                        }
                    } else {
                        let label = node.children.filter { $0.isText }.map { $0.text ?? "" }.joined()
                        CSSText(label.isEmpty ? node.textContent : label, Fonts.bodyNS(12.48, .semibold),
                                (danger ? p.danger : p.textPrimary).color)
                        if let value = node.findClass("settings-action-value") {
                            CSSText(value.textContent, Fonts.monoNS(9.6), p.textSecondary.color, lineHeight: 11)
                                .truncationMode(.tail)
                        }
                    }
                }
                if let icon = node.findClass("settings-account-sub-icon") {
                    NodeIcon(node: icon, size: 13, color: p.textMuted.color)
                }
            }
            .padding(.vertical, 6)
            .padding(.horizontal, 10)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(RoundedRectangle(cornerRadius: 8).fill(hover ? p.bgElevated.color : .clear))
            .parityFrame("action \(node.id ?? "")")
            .cssTransition(hover, 0.14)
        }
    }
}

/// .settings-pane: padding 14px 18px 24px, scrolling; the presenter's
/// scrollTop / scrollIntoView requests move it. The excluded-apps picker
/// (.split-pane) keeps its head over the scroll and has no top padding.
/// The presenter learns from it what came into view: the split tunnelling
/// section (it starts the app scan before the picker opens) and the
/// picker's rows (SplitSeen).
struct SettingsPane: View {
    let pane: UiNode
    @Environment(\.look) private var look
    @Environment(ScrollBridge.self) private var scroll
    @Environment(UiSession.self) private var session
    // Not observed: it moves with every scrolled frame and draws nothing.
    @State private var seen = SplitSeen()

    var body: some View {
        let split = pane.has("split-pane")
        let top = split ? pane.elements.first(where: { $0.has("split-pane-top") && $0.shown }) : nil
        VStack(spacing: 0) {
            if let top {
                SplitPaneTop(top: top)
            }
            scroller(split: split)
        }
    }

    private func scroller(split: Bool) -> some View {
        ScrollViewReader { proxy in
            ScrollView(.vertical) {
                // The top anchor sits outside the spaced stack: as one of its
                // items it took a 10px gap above the first card.
                VStack(alignment: .leading, spacing: 0) {
                    Color.clear.frame(height: 0).id("pane-top")
                    // #settingsPane is a column 10px apart; a subpane is
                    // blocks, apart by their own margins alone.
                    VStack(alignment: .leading, spacing: pane.has("settings-subpane") ? 0 : 10) {
                        ForEach(pane.elements.filter { $0.shown && !$0.has("split-pane-top") }, id: \.nid) { child in
                            SettingsBlock(node: child)
                                .id(child.id ?? child.key)
                                .background { sectionProbe(child) }
                        }
                    }
                }
                // The split pane's head carries its top padding, and 6px under it.
                .padding(EdgeInsets(top: split ? 6 : 14, leading: 18, bottom: 24, trailing: 18))
            }
            .coordinateSpace(name: SplitSeen.space)
            .environment(\.splitSeen, split ? seen : nil)
            .background(GeometryReader { g in
                let height = g.size.height
                Color.clear
                    .onAppear { seen.viewport(height) }
                    .onChange(of: height) { _, next in seen.viewport(next) }
            })
            .onAppear { seen.attach(session) }
            // AppKit's legacy scroller takes width from the cards; the
            // renderer's pane showed no bar beside them. .never, not
            // .hidden: .hidden still shows it when the system setting is
            // "always show scroll bars", as on CI.
            .scrollIndicators(.never)
            .onChange(of: scroll.serial) { _, _ in
                if scroll.toTop {
                    if scroll.container == pane.id {
                        proxy.scrollTo("pane-top", anchor: .top)
                    }
                } else if let key = scroll.anchor {
                    // Sections are found by id (the nav's targets) or key.
                    let target = pane.find { $0.key == key }
                    withAnimation(.easeInOut(duration: 0.3)) {
                        proxy.scrollTo(target?.id ?? key, anchor: .top)
                    }
                }
            }
        }
    }

    // #secSplitTunnel's place in #settingsPane's view.
    @ViewBuilder
    private func sectionProbe(_ child: UiNode) -> some View {
        if child.id == "secSplitTunnel" {
            let nid = child.nid
            GeometryReader { g in
                let frame = g.frame(in: .named(SplitSeen.space))
                Color.clear
                    .onAppear { seen.section(nid, frame) }
                    .onChange(of: frame) { _, next in seen.section(nid, next) }
            }
        }
    }
}

/// One block of a settings pane, by its class.
struct SettingsBlock: View {
    let node: UiNode
    @Environment(\.look) private var look

    var body: some View {
        content
    }

    private var content: AnyView {
        let p = look.p
        let n = node
        if !n.shown || n.tag == "option" || (n.tag == "select" && n.parent?.has("select-wrap") != true) {
            return AnyView(EmptyView())
        }
        if n.has("settings-section") || n.has("settings-account-bar") {
            let bar = n.has("settings-account-bar")
            return AnyView(
                VStack(alignment: .leading, spacing: 0) {
                    ForEach(n.elements.filter { $0.shown }, id: \.nid) { child in
                        SettingsBlock(node: child)
                    }
                }
                // The padding plus the 1px border, which CSS lays out and
                // strokeBorder (drawn over the frame) does not.
                .padding(bar ? EdgeInsets(top: 5, leading: 5, bottom: 5, trailing: 5) : EdgeInsets(top: 13, leading: 15, bottom: 13, trailing: 15))
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(RoundedRectangle(cornerRadius: 14).fill(p.bgSurface.color))
                .overlay(RoundedRectangle(cornerRadius: 14).strokeBorder(p.borderSubtle.color, lineWidth: 1))
            )
        }
        // The account bar's subscription link: a row, label and renewal
        // spread apart with the external-link icon after them.
        if n.has("settings-action") {
            return AnyView(SettingsAction(node: n))
        }
        if n.has("settings-section-title") {
            return AnyView(CSSText(n.textContent, Fonts.bodyNS(14.72, .semibold), p.textPrimary.color, tracking: -0.147)
                .parityFrame("section-title \(n.textContent)")
                .padding(.bottom, 6)
                .domText(n))
        }
        if n.has("split-live") {
            // A live region clipped to nothing (LiveRegions reads it out).
            return AnyView(EmptyView())
        }
        if n.has("split-pane-note") {
            return AnyView(SplitPaneNote(note: n))
        }
        if n.has("split-list") {
            return AnyView(SplitList(list: n))
        }
        if n.has("split-pane-top") {
            return AnyView(SplitPaneTop(top: n))
        }
        if n.has("settings-description") {
            return AnyView(CSSText(n.textContent, Fonts.bodyNS(12.8), p.textMuted.color, lineHeight: cssLineHeight(12.8, 1.4), lines: nil)
                .parityFrame("description \(n.textContent.prefix(24))")
                .padding(.bottom, 10))
        }
        if n.has("subpane-head") {
            return AnyView(SubpaneHead(head: n))
        }
        if n.has("settings-picker") {
            return AnyView(SettingsPicker(node: n))
        }
        if n.has("settings-toggles") || n.has("option-list") || n.has("split-controls") {
            return AnyView(
                VStack(alignment: .leading, spacing: n.has("option-list") ? 6 : 0) {
                    ForEach(n.elements.filter { $0.shown }, id: \.nid) { child in
                        SettingsBlock(node: child)
                    }
                }
                .padding(.top, Self.togglesGap(n))
                // role="radiogroup" on an .option-list.
                .domGroup(n)
            )
        }
        if n.has("toggle-label") {
            return AnyView(ToggleRow(row: n))
        }
        if n.has("option-row") {
            return AnyView(OptionRow(row: n))
        }
        if n.has("accent-swatches") {
            return AnyView(
                HStack(spacing: 10) {
                    ForEach(n.elements.filter { $0.has("accent-swatch") }, id: \.nid) { s in
                        AccentSwatch(node: s)
                    }
                }
                .padding(4)
                .domGroup(n)
            )
        }
        if n.has("region-style-options") {
            return AnyView(
                LazyVGrid(columns: [GridItem(.adaptive(minimum: 78), spacing: 8)], spacing: 8) {
                    ForEach(n.elements.filter { $0.has("region-style-option") && $0.shown }, id: \.nid) { o in
                        RegionStyleOption(node: o)
                    }
                }
                .padding(.top, 8)
                .domGroup(n)
            )
        }
        if n.has("hub-active") {
            return AnyView(
                HStack(spacing: 7) {
                    Circle()
                        .fill((n.findClass("hub-active-dot")?.attr("data-state") == "live" ? look.accent : p.textMuted).color)
                        .frame(width: 7, height: 7)
                    CSSText(n.findClass("hub-active-text")?.textContent ?? "", Fonts.bodyNS(12.48), p.textSecondary.color, lines: nil)
                }
                .padding(.bottom, 8)
            )
        }
        if n.has("settings-field") {
            return AnyView(SettingsField(field: n))
        }
        if n.has("select-wrap") {
            if let select = n.findTag("select") {
                return AnyView(SelectMenu(select: select))
            }
            return AnyView(EmptyView())
        }
        if n.has("region-style-label") || n.has("settings-field-label") {
            return AnyView(CSSText(n.textContent, Fonts.bodyNS(13.6, .semibold), p.textPrimary.color)
                .padding(.top, n.has("region-style-label") ? 14 : 0))
        }
        if n.tag == "ul" {
            // .split-hints: 0.75rem, 12px under "Find another app…".
            let hints = n.has("split-hints")
            let size: CGFloat = hints ? 12 : 12.48
            return AnyView(
                VStack(alignment: .leading, spacing: 4) {
                    ForEach(n.elements.filter { $0.tag == "li" && $0.shown }, id: \.nid) { li in
                        HStack(alignment: .firstTextBaseline, spacing: 6) {
                            Text("\u{2022}").foregroundStyle(p.textMuted.color).domInLayer()
                            CSSText(li.textContent, Fonts.bodyNS(size), p.textMuted.color, lineHeight: cssLineHeight(size, 1.4), lines: nil)
                        }
                    }
                }
                .padding(.top, hints ? 12 : 8)
            )
        }
        if n.has("split-state") {
            return AnyView(CSSText(n.textContent, Fonts.bodyNS(12.8), p.textSecondary.color, lineHeight: cssLineHeight(12.8, 1.4), lines: nil)
                .padding(.bottom, 8))
        }
        if n.tag == "input" {
            return AnyView(SettingsInput(node: n))
        }
        if n.has("settings-inline-btn") {
            return AnyView(InlineButton(node: n))
        }
        if n.tag == "button" && n.has("btn-ghost") {
            if n.has("split-browse") {
                // "Find another app…": margin-top 10px, padding 7px 14px, 0.8rem, at its own width.
                return AnyView(GhostButton(node: n, fontSize: 12.8, inset: CGSize(width: 15, height: 8)).fixedSize().padding(.top, 10))
            }
            return AnyView(GhostButton(node: n, fontSize: 13.6).padding(.top, 8))
        }
        return AnyView(DomElement(node: n, alignment: .leading))
    }
}

extension SettingsBlock {
    /// .settings-picker + .settings-toggles { margin-top: 10px }
    static func togglesGap(_ n: UiNode) -> CGFloat {
        guard n.has("settings-toggles"), let parent = n.parent else { return 0 }
        let hasPicker = parent.elements.contains(where: { $0.has("settings-picker") })
        return hasPicker ? 10 : 0
    }
}

/// .subpane-head: the round back button and the subpane's title.
struct SubpaneHead: View {
    let head: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        HStack(spacing: 6) {
            if let back = head.findClass("subpane-back") {
                NodeButton(back) { hover in
                    NodeIcon(node: back, size: 17, color: (hover ? p.textPrimary : p.textMuted).color)
                        .frame(width: 26, height: 26)
                        .background(Circle().fill(hover ? p.bgElevated.color : .clear))
                }
            }
            CSSText(head.findClass("subpane-title")?.textContent ?? "", Fonts.bodyNS(15.68, .semibold), p.textPrimary.color, tracking: -0.157)
                .domText(head.findClass("subpane-title"))
            Spacer(minLength: 0)
        }
        .padding(.bottom, 4)
    }
}

/// .settings-picker: a field-like button with the value and a chevron.
struct SettingsPicker: View {
    let node: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        NodeButton(node) { hover in
            HStack(spacing: 10) {
                CSSText(node.findClass("settings-picker-value")?.textContent ?? "", Fonts.bodyNS(13.6), p.textPrimary.color)
                Spacer(minLength: 0)
                NodeIcon(node: node.findClass("settings-picker-chevron"), size: 15, color: p.textMuted.color)
            }
            // 9px 12px inside the 1px border (strokeBorder takes no room).
            .padding(.vertical, 10)
            .padding(.horizontal, 13)
            .background(RoundedRectangle(cornerRadius: 10).fill(p.bgBase.color))
            .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder((hover ? look.accent : p.border).color, lineWidth: 1))
            .parityFrame("picker")
            .cssTransition(hover, 0.14)
        }
    }
}

/// .toggle-label: the copy (title, hint) and the 38x21 switch. Clicking
/// anywhere on the row clicks the checkbox, as the <label> did.
struct ToggleRow: View {
    let row: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        let input = row.find { $0.tag == "input" && $0.has("toggle-switch") }
        let disabled = row.has("is-disabled") || (input?.disabled ?? false)
        NodeButton(input, enabled: !disabled) { _ in
            HStack(spacing: 12) {
                VStack(alignment: .leading, spacing: 3) {
                    CSSText(row.findClass("toggle-title")?.textContent ?? "", Fonts.bodyNS(13.6, .semibold), p.textPrimary.color, lines: nil)
                        .parityFrame("toggle-title \(input?.id ?? "")")
                    if let hint = row.findClass("toggle-hint"), !hint.textContent.isEmpty {
                        CSSText(hint.textContent, Fonts.bodyNS(12.48), p.textMuted.color, lineHeight: cssLineHeight(12.48, 1.4), lines: nil)
                            .parityFrame("toggle-hint \(input?.id ?? "")")
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .parityFrame("toggle-copy \(input?.id ?? "")")
                ToggleSwitch(on: input?.checked ?? false)
                    .parityFrame("toggle \(input?.id ?? "")")
            }
            .padding(.vertical, 7)
            .parityFrame("toggle-row \(input?.id ?? "")")
            .opacity(disabled ? 0.5 : 1)
        }
    }
}

/// .toggle-switch: a 38x22 pill (the 21px box grows to fit the input's
/// padding, as the oracle measures); on, the accent with the knob moved 17px.
struct ToggleSwitch: View {
    let on: Bool
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        ZStack(alignment: .leading) {
            Capsule().fill((on ? look.accent : p.pillBg).color)
            Capsule().strokeBorder((on ? look.accent : p.border).color, lineWidth: 1)
            Circle()
                .fill((on ? look.accentText : p.textMuted).color)
                .frame(width: 15, height: 15)
                .offset(x: on ? 3 + 17 : 3)
        }
        .frame(width: 38, height: 22)
        .animation(.easeInOut(duration: 0.18), value: on)
    }
}

/// .option-row: a radio-like row (aria-checked) with its check, or an
/// .option-row-toggle with a test button and a switch.
struct OptionRow: View {
    let row: UiNode
    @Environment(\.look) private var look
    @Environment(UiSession.self) private var session

    var body: some View {
        let p = look.p
        let checked = row.attr("aria-checked") == "true"
        let toggle = row.find { $0.tag == "input" && $0.has("toggle-switch") }
        let selected = checked || (toggle?.checked ?? false)
        let target: UiNode? = row.tag == "button" ? row : toggle
        NodeButton(target) { hover in
            HStack(alignment: toggle == nil ? .top : .center, spacing: toggle == nil ? 10 : 12) {
                VStack(alignment: .leading, spacing: 0) {
                    HStack(spacing: 6) {
                        CSSText(row.findClass("option-title")?.textContent ?? "", Fonts.bodyNS(13.6, .semibold), p.textPrimary.color)
                        if let badge = row.findClass("hub-badge"), badge.shown {
                            CSSText(badge.textContent, Fonts.bodyNS(10.56, .semibold), look.accent.color, tracking: 0.21, uppercase: true)
                                .padding(.vertical, 1)
                                .padding(.horizontal, 6)
                                .background(Capsule().fill(look.accentGlow.color))
                        }
                    }
                    if let desc = row.findClass("option-desc"), !desc.textContent.isEmpty {
                        CSSText(desc.textContent, Fonts.bodyNS(12.48), p.textMuted.color, lineHeight: cssLineHeight(12.48, 1.4), lines: nil)
                            .padding(.top, 3)
                    }
                    if let result = row.findClass("hub-test-result") {
                        // display: block beats [hidden], so even empty and
                        // hidden it is there, its 4px margin under the text.
                        if result.textContent.isEmpty {
                            Color.clear.frame(height: 4)
                        } else {
                            let state = result.attr("data-state")
                            let color: RGBA = state == "ok" ? look.accent : (state == "fail" ? p.danger : (state == "unavailable" ? p.textSecondary : p.textMuted))
                            CSSText(result.textContent, Fonts.bodyNS(12), color.color, lines: nil)
                                .padding(.top, 4)
                        }
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                // After the copy, at the row's end; it keeps its width
                // unchecked, so the text never shifts.
                if toggle == nil, let check = row.findClass("option-check") {
                    NodeIcon(node: check, size: 17, color: look.accent.color)
                        .opacity(checked ? 1 : 0)
                        .padding(.top, 1)
                }
                if let test = row.findClass("hub-test-btn"), test.shown {
                    HubTestButton(node: test)
                }
                if let toggle {
                    ToggleSwitch(on: toggle.checked ?? false)
                        .opacity(toggle.disabled ? 0.5 : 1)
                }
            }
            // 10px 12px inside the 1px border.
            .padding(.vertical, 11)
            .padding(.horizontal, 13)
            .background(RoundedRectangle(cornerRadius: 12).fill(checked ? look.accentGlow.color : (hover ? p.bgElevated.color : p.bgSurface.color)))
            .overlay(RoundedRectangle(cornerRadius: 12).strokeBorder((selected ? look.accent : p.borderSubtle).color, lineWidth: 1))
            .cssTransition(hover, 0.14)
        }
        // The row is one control to a screen reader (its switch or its
        // radio), which leaves no way to the Test button drawn inside it:
        // that is offered as an action of the row's, under its own text.
        .accessibilityActions {
            if let test = row.findClass("hub-test-btn"), test.shown {
                Button(test.accessibleName) {
                    if !test.disabled {
                        session.click(test)
                    }
                }
            }
        }
    }
}

/// .hub-test-btn: a small outlined pill; the accent on hover.
struct HubTestButton: View {
    let node: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        NodeButton(node) { hover in
            CSSText(node.textContent, Fonts.bodyNS(12, .semibold), (hover ? look.accent : p.textSecondary).color)
                // 4px 11px inside the 1px border.
                .padding(.vertical, 5)
                .padding(.horizontal, 12)
                .overlay(Capsule().strokeBorder((hover ? look.accent : p.border).color, lineWidth: 1))
                .opacity(node.disabled ? 0.5 : 1)
                .cssTransition(hover, 0.14)
        }
    }
}

/// .accent-swatch: a 30px disc in its --swatch colour; pressed gets a
/// 2px surface gap and a 2px ring of the same colour.
struct AccentSwatch: View {
    let node: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        let color = node.css("--swatch").flatMap { RGBA.parse($0) } ?? look.accent
        let pressed = node.attr("aria-pressed") == "true"
        NodeButton(node) { hover in
            Circle()
                .fill(color.color)
                .overlay(Circle().strokeBorder(p.border.color, lineWidth: 1))
                .frame(width: 30, height: 30)
                .background(
                    Circle().fill(pressed ? color.color : .clear).frame(width: 38, height: 38)
                        .overlay(Circle().fill(pressed ? p.bgSurface.color : .clear).frame(width: 34, height: 34))
                )
                .scaleEffect(hover ? 1.08 : 1)
                .cssTransition(hover, 0.14)
        }
    }
}

/// .region-style-option: a small card with the layout's sketch and name.
struct RegionStyleOption: View {
    let node: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        let checked = node.attr("aria-checked") == "true"
        NodeButton(node) { hover in
            let ink: RGBA = checked ? look.accent : (hover ? p.textPrimary : p.textSecondary)
            VStack(spacing: 6) {
                NodeIcon(node: node, size: 40, color: ink.color)
                    .frame(width: 40, height: 28)
                CSSText(node.findClass("region-style-name")?.textContent ?? "", Fonts.bodyNS(11.2, .semibold), p.textPrimary.color, align: .center)
            }
            // 10px 6px 8px inside the 1px border.
            .padding(EdgeInsets(top: 11, leading: 7, bottom: 9, trailing: 7))
            .frame(maxWidth: .infinity)
            .background(RoundedRectangle(cornerRadius: 10).fill(checked ? look.accentGlow.color : p.bgBase.color))
            .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder((checked ? look.accent : (hover ? p.textMuted : p.border)).color, lineWidth: 1))
            .cssTransition(hover, 0.14)
        }
    }
}

/// .settings-field: a label (or a head with inline buttons), a field or
/// select or value, and hints.
struct SettingsField: View {
    let field: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        let inAccountBar = field.parent?.has("settings-account-bar") ?? false
        // styles.css has two .settings-field rules; the later one (display:
        // grid; gap 4px; margin-top 12px) wins where they overlap, inside
        // the account bar too, which keeps only the first rule's padding.
        // The later .settings-field-label (0.85rem) likewise wins everywhere.
        VStack(alignment: .leading, spacing: 4) {
            ForEach(field.elements.filter { $0.shown }, id: \.nid) { child in
                if child.has("settings-field-head") {
                    HStack(spacing: 6) {
                        CSSText(child.findClass("settings-field-label")?.textContent ?? "", Fonts.bodyNS(13.6, .semibold), p.textPrimary.color)
                        Spacer(minLength: 0)
                        if let btns = child.findClass("settings-field-btns") {
                            HStack(spacing: 4) {
                                ForEach(btns.elements.filter { $0.shown && $0.tag == "button" }, id: \.nid) { b in
                                    InlineButton(node: b)
                                }
                            }
                        }
                    }
                } else if child.has("settings-field-label") {
                    CSSText(child.textContent, Fonts.bodyNS(13.6, .semibold), p.textPrimary.color)
                } else if child.has("settings-field-hint") {
                    let error = child.attr("data-tone") == "error"
                    CSSText(child.textContent, Fonts.bodyNS(12.48), (error ? p.danger : p.textMuted).color, lineHeight: cssLineHeight(12.48, 1.4), lines: nil)
                } else if child.has("settings-field-value") || child.has("settings-action-value") {
                    // line-height: normal, 11px in Chrome for the mono stack at 0.6rem.
                    CSSText(child.textContent, Fonts.monoNS(9.6),
                            (child.has("revealed") ? p.textPrimary : p.textSecondary).color, tracking: 9.6 * 0.04, lineHeight: 11,
                            lines: child.has("revealed") ? nil : 1)
                        .textSelection(.enabled)
                } else if child.has("select-wrap") {
                    if let select = child.findTag("select") {
                        SelectMenu(select: select)
                    }
                } else if child.tag == "input" {
                    SettingsInput(node: child)
                } else if child.has("settings-inline-btn") {
                    InlineButton(node: child)
                } else {
                    SettingsBlock(node: child)
                }
            }
        }
        .padding(inAccountBar ? EdgeInsets(top: 6, leading: 10, bottom: 6, trailing: 10) : EdgeInsets())
        .padding(.top, 12)
    }
}

/// .settings-field-input: 10px 14px, radius 10, on the surface. Committed
/// with Return (change) as well as per keystroke (input).
struct SettingsInput: View {
    let node: UiNode
    @Environment(\.look) private var look
    @Environment(UiSession.self) private var session

    var body: some View {
        let p = look.p
        DomTextField(node: node, font: Fonts.bodyNS(node.has("split-search") ? 13.6 : 14.4), color: p.textPrimary.color,
                     placeholderColor: RGBA(hex: 0x757575).color, alignment: .leading)
            .onSubmit {
                session.change(node, value: node.value ?? "")
            }
            // 10px 14px inside the 1px border; .split-search 8px 12px.
            .padding(.vertical, node.has("split-search") ? 9 : 11)
            .padding(.horizontal, node.has("split-search") ? 13 : 15)
            .background(RoundedRectangle(cornerRadius: 10).fill(p.bgSurface.color))
            .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(p.border.color, lineWidth: 1))
            .opacity(node.disabled ? 0.5 : 1)
    }
}

/// A <select> as a menu of its options, drawn like .language-select.
struct SelectMenu: View {
    let select: UiNode
    @Environment(\.look) private var look
    @Environment(UiSession.self) private var session

    var body: some View {
        let p = look.p
        let options = select.elements.filter { $0.tag == "option" }
        let current = options.first { ($0.attr("value") ?? $0.textContent) == (select.value ?? "") } ?? options.first
        Menu {
            ForEach(options, id: \.nid) { option in
                Button(option.textContent) {
                    session.change(select, value: option.attr("value") ?? option.textContent)
                }
                .disabled(option.disabled)
            }
        } label: {
            HStack(spacing: 10) {
                CSSText(current?.textContent ?? "", Fonts.bodyNS(13.6), p.textPrimary.color)
                Spacer(minLength: 0)
                if let chevron = select.parent?.findClass("select-chevron") {
                    NodeIcon(node: chevron, size: 15, color: p.textMuted.color)
                }
            }
            // 10px 14px inside the 1px border.
            .padding(.vertical, 11)
            .padding(.horizontal, 15)
            .background(RoundedRectangle(cornerRadius: 10).fill(p.bgBase.color))
            .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(p.border.color, lineWidth: 1))
            .contentShape(Rectangle())
        }
        .menuStyle(.borderlessButton)
        .menuIndicator(.hidden)
        .disabled(select.disabled)
        // The label draws the chosen option: to a screen reader that is
        // the value, under the select's own name.
        .accessibilityLabel(Text(select.accessibleName))
        .accessibilityValue(Text(current?.textContent ?? ""))
        .domInLayer()
    }
}

/// .settings-inline-btn: a tiny pill (Show, Copy, Get number).
struct InlineButton: View {
    let node: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        NodeButton(node) { hover in
            HStack(spacing: 4) {
                if node.findTag("svg") != nil {
                    let copied = node.has("copied")
                    NodeIcon(node: copied ? (node.findClass("settings-icon-done") ?? node) : node, size: 12,
                             color: (copied ? look.accent : (hover ? p.textPrimary : p.textSecondary)).color)
                }
                let label = node.children.filter { $0.isText }.map { $0.text ?? "" }.joined()
                if !label.isEmpty {
                    CSSText(label, Fonts.bodyNS(9.92, .semibold), (hover ? p.textPrimary : p.textSecondary).color, lineHeight: cssLineHeight(9.92, 1.6))
                }
            }
            // 1px 9px of padding inside a 1px border: strokeBorder draws
            // inside the frame, so the border's pixel is padded in too.
            .padding(.horizontal, 10)
            .padding(.vertical, 2)
            .background(Capsule().fill(p.bgElevated.color))
            .overlay(Capsule().strokeBorder((hover ? p.textMuted : p.border).color, lineWidth: 1))
            .parityFrame("inline-btn \(node.id ?? "")")
            .cssTransition(hover, 0.14)
        }
    }
}
