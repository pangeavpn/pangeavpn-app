import AppKit
import SwiftUI

/// .update-overlay.visible: 55% black over everything beneath (which
/// Screens blurs, as backdrop-filter: blur(6px) did), the card centred.
/// #updateOverlay, #devicesModal and #diagnosticsModal are all one.
struct ModalOverlay: View {
    let doc: UiDocument
    let overlay: UiNode
    @Environment(UiSession.self) private var session
    @State private var appeared = false

    var body: some View {
        ZStack {
            RGBA(0, 0, 0, 0.55).color
                .contentShape(Rectangle())
                // A click on the backdrop is a click on the overlay element,
                // which index.ts may take as "close".
                .onTapGesture { session.click(overlay) }
                .opacity(appeared ? 1 : 0)
                // A place to click, not a thing to read: the card's
                // Close button says what it does.
                .accessibilityHidden(true)
            if let card = overlay.elements.first(where: { $0.has("update-modal") }) {
                ModalCard(card: card)
                    .opacity(appeared ? 1 : 0)
                    .offset(y: appeared ? 0 : 8)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .onAppear {
            withAnimation(.easeInOut(duration: 0.2)) { appeared = true }
        }
        // role="dialog", named by aria-label or aria-labelledby.
        .domGroup(overlay)
    }
}

/// .update-modal: 340px wide (the diagnostics card 380), as tall as what
/// it holds up to the window less 16px, then scrolling; padding 32px 24px
/// 24px inside a 1px border, its children 14px apart; the close button
/// 8px in from the top and the end.
private struct ModalCard: View {
    let card: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        let diagnostics = card.has("diagnostics-modal-card")
        let width: CGFloat = diagnostics ? 380 : 340
        let content = VStack(alignment: diagnostics ? .leading : .center, spacing: 14) {
            if let title = card.elements.first(where: { $0.has("update-title") }) {
                CSSText(title.textContent, Fonts.displayNS(17.6, weight: 700), p.textPrimary.color,
                        lines: nil, align: diagnostics ? .leading : .center)
                    .domText(title)
            }
            if diagnostics {
                ForEach(card.elements.filter { $0.shown && $0.tag == "div" }, id: \.nid) { pane in
                    DiagnosticsPane(pane: pane)
                }
            } else if card.has("devices-modal-card") {
                DevicesModalBody(card: card)
            } else {
                UpdateModalBody(card: card)
            }
        }
        // The border takes a pixel of the card's width and height.
        .frame(width: width - 50, alignment: diagnostics ? .leading : .center)
        .padding(EdgeInsets(top: 33, leading: 25, bottom: 25, trailing: 25))

        // A ScrollView is as tall as it is offered, whatever it holds, and
        // so is .frame(maxHeight:): the card is its content unless that is
        // too tall for the window.
        CappedHeight(max: 440 - 16) {
            ViewThatFits(in: .vertical) {
                content
                ScrollView(.vertical) { content }
                    .scrollIndicators(.never)
            }
        }
        .frame(width: width)
        .background(RoundedRectangle(cornerRadius: 20).fill(p.bgSurface.color))
        .cssBorder(p.border.color, radius: 20)
        .overlay(alignment: .topTrailing) {
            if let close = card.elements.first(where: { $0.has("update-close") }) {
                // top: 8px; right: 8px, from the padding box.
                CloseButton(node: close).padding(9)
            }
        }
        .cardShadow()
    }
}

/// #updateOverlay's card under its title: the versions, the download
/// button across the card (margin-top 2px), the message (min-height 16px).
private struct UpdateModalBody: View {
    let card: UiNode
    @Environment(\.look) private var look

    var body: some View {
        if let versions = card.findClass("update-versions") {
            UpdateVersions(node: versions)
        }
        if let download = card.elements.first(where: { $0.has("login-button") }), download.shown {
            PillButton(node: download, stretch: true)
                .padding(.top, 2)
        }
        ModalNote(text: card.findClass("update-message")?.textContent ?? "", size: 12.48, minHeight: 16)
    }
}

/// #devicesModal's card under its title: the subtitle, the list (margin-top
/// 4px, at most 240px, then scrolling), the message (min-height 18px).
private struct DevicesModalBody: View {
    let card: UiNode
    @Environment(\.look) private var look

    var body: some View {
        if let subtitle = card.findClass("devices-modal-subtitle") {
            CSSText(subtitle.textContent, Fonts.bodyNS(13.12), look.p.textMuted.color, lines: nil, align: .center)
        }
        if let list = card.findClass("device-list") {
            DeviceList(node: list, maxHeight: 240)
                .padding(.top, 4)
        }
        ModalNote(text: card.findClass("devices-modal-message")?.textContent ?? "", size: 13.12, minHeight: 18)
    }
}

/// A modal's message line: muted, centred, holding its min-height empty.
private struct ModalNote: View {
    let text: String
    let size: CGFloat
    let minHeight: CGFloat
    @Environment(\.look) private var look

    var body: some View {
        if text.isEmpty {
            Color.clear.frame(height: minHeight)
        } else {
            CSSText(text, Fonts.bodyNS(size), look.p.textMuted.color, lines: nil, align: .center)
                .frame(maxWidth: .infinity, minHeight: minHeight, alignment: .top)
        }
    }
}

/// #diagnosticsConfirm / #diagnosticsResult: a column 14px apart of 13px
/// paragraphs (line-height 1.5), the note field, the result's title and
/// code, and the actions.
private struct DiagnosticsPane: View {
    let pane: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        VStack(alignment: .leading, spacing: 14) {
            ForEach(pane.elements.filter { $0.shown }, id: \.nid) { child in
                if child.has("diagnostics-text") {
                    if child.textContent.isEmpty {
                        Color.clear.frame(height: 0)
                    } else {
                        CSSText(child.textContent, Fonts.bodyNS(13), p.textSecondary.color,
                                lineHeight: cssLineHeight(13, 1.5), lines: nil)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                } else if child.has("diagnostics-field") {
                    VStack(alignment: .leading, spacing: 6) {
                        if let label = child.findTag("label") {
                            CSSText(label.textContent, Fonts.bodyNS(12, .semibold), p.textPrimary.color)
                        }
                        if let input = child.findTag("input") {
                            // .diagnostics-note: 9px 12px inside a 1px
                            // border, a 16px line: 36px.
                            DomTextField(node: input, font: Fonts.bodyNS(13), color: p.textPrimary.color,
                                         placeholderColor: RGBA(hex: 0x757575).color, alignment: .leading)
                                .padding(.horizontal, 13)
                                .frame(height: 36)
                                .background(RoundedRectangle(cornerRadius: 10).fill(p.bgElevated.color))
                                .cssBorder(p.border.color, radius: 10)
                        }
                    }
                } else if child.has("diagnostics-result-title") {
                    CSSText(child.textContent, Fonts.bodyNS(15, .semibold), p.textPrimary.color, lines: nil)
                        .frame(maxWidth: .infinity, alignment: .leading)
                } else if child.has("diagnostics-code") {
                    // ui-monospace is the system's monospaced face.
                    CSSText(child.textContent, NSFont.monospacedSystemFont(ofSize: 20, weight: .bold), p.textPrimary.color,
                            tracking: 20 * 0.12, align: .center)
                        .frame(maxWidth: .infinity)
                        .padding(13)
                        .cssBorder(p.border.color, radius: 12)
                } else if child.has("diagnostics-actions") {
                    DiagnosticsActions(node: child)
                        .padding(.top, 4)
                }
            }
        }
    }
}

/// .diagnostics-actions: the buttons at the end, 8px apart. The primary
/// one keeps .login-button's 12px top margin, and the row stretches the
/// ghost button to the 54px that makes.
private struct DiagnosticsActions: View {
    let node: UiNode

    var body: some View {
        HStack(alignment: .bottom, spacing: 8) {
            Spacer(minLength: 0)
            ForEach(node.elements.filter { $0.shown && $0.tag == "button" }, id: \.nid) { b in
                if b.has("login-button") {
                    PillButton(node: b)
                        .padding(.top, 12)
                } else {
                    GhostButton(node: b, height: 54)
                }
            }
        }
    }
}

/// .login-button outside #loginScreen: an accent pill, 12px 56px around
/// 0.95rem semibold, with a 20px glow when hovered.
struct PillButton: View {
    let node: UiNode
    /// A flex column stretches it across; elsewhere it is its text's width.
    var stretch = false
    @Environment(\.look) private var look

    var body: some View {
        NodeButton(node) { hover in
            let font = Fonts.bodyNS(15.2, .semibold)
            CSSText(node.textContent, font, look.accentText.color, lineHeight: cssNormalLineHeight(font), align: .center)
                .fixedSize()
                .frame(maxWidth: stretch ? .infinity : nil)
                .padding(.vertical, 12)
                .padding(.horizontal, 56)
                .background(
                    Capsule()
                        .fill((hover ? look.accentHover : look.accent).color)
                        // box-shadow: 0 0 20px: a sigma of 10.
                        .shadow(color: hover ? look.accentGlow.color : .clear, radius: 10)
                )
                .opacity(node.disabled ? 0.5 : 1)
                .cssTransition(hover)
        }
    }
}

/// .device-list: the rows 8px apart, scrolling past its max-height. While
/// loading it holds the spinner, 16px above and below.
struct DeviceList: View {
    let node: UiNode
    let maxHeight: CGFloat

    var body: some View {
        let rows = VStack(spacing: 8) {
            ForEach(node.elements.filter { $0.shown }, id: \.nid) { child in
                if child.has("device-item") {
                    DeviceItem(item: child)
                } else if child.has("device-list-loading") {
                    Spinner()
                        .padding(.vertical, 16)
                        .frame(maxWidth: .infinity)
                } else {
                    DomElement(node: child, alignment: .center)
                }
            }
        }
        .frame(maxWidth: .infinity)
        CappedHeight(max: maxHeight) {
            ViewThatFits(in: .vertical) {
                rows
                ScrollView(.vertical) { rows }
            }
        }
    }
}

/// max-height for a child that scrolls past it: the child is never offered
/// more, even where the parent offers no height at all (inside a
/// ScrollView), which .frame(maxHeight:) passes on as none.
struct CappedHeight: Layout {
    let max: CGFloat

    private func offer(_ proposal: ProposedViewSize) -> ProposedViewSize {
        ProposedViewSize(width: proposal.width, height: min(proposal.height ?? max, max))
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        subviews.first?.sizeThatFits(offer(proposal)) ?? .zero
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        subviews.first?.place(at: bounds.origin, anchor: .topLeading,
                              proposal: ProposedViewSize(width: bounds.width, height: bounds.height))
    }
}
