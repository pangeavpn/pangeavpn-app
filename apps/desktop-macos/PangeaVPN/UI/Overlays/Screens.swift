import AppKit
import SwiftUI

/// .update-overlay.visible: a dim (55% black) over everything, the card
/// centred. Used by #updateOverlay, #devicesModal and #diagnosticsModal.
struct ModalOverlay: View {
    let doc: UiDocument
    let overlay: UiNode
    @Environment(\.look) private var look
    @Environment(UiSession.self) private var session
    @State private var appeared = false

    var body: some View {
        let p = look.p
        let card = overlay.elements.first { $0.has("update-modal") }
        let width: CGFloat = card?.has("diagnostics-modal-card") == true ? 380 : (card?.has("devices-modal-card") == true ? 360 : 340)
        let leading = card?.has("diagnostics-modal-card") == true
        ZStack {
            // backdrop-filter: blur(6px) is left out; the dim carries it.
            RGBA(0, 0, 0, 0.55).color
                .contentShape(Rectangle())
                // A click on the backdrop is a click on the overlay element,
                // which index.ts may take as "close".
                .onTapGesture { session.click(overlay) }
            if let card {
                ScrollView(.vertical) {
                    VStack(spacing: 14) {
                        ForEach(card.elements.filter { $0.shown && !$0.has("update-close") }, id: \.nid) { child in
                            DomElement(node: child, alignment: leading ? .leading : .center)
                        }
                    }
                    .padding(EdgeInsets(top: 32, leading: 24, bottom: 24, trailing: 24))
                }
                .scrollIndicators(.never)
                .frame(width: width)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxHeight: 440 - 16)
                .background(RoundedRectangle(cornerRadius: 20).fill(p.bgSurface.color))
                .overlay(RoundedRectangle(cornerRadius: 20).strokeBorder(p.border.color, lineWidth: 1))
                .overlay(alignment: .topTrailing) {
                    if let close = card.elements.first(where: { $0.has("update-close") }) {
                        CloseButton(node: close).padding(8)
                    }
                }
                .cardShadow()
                .opacity(appeared ? 1 : 0)
                .offset(y: appeared ? 0 : 8)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .onAppear {
            withAnimation(.easeInOut(duration: 0.2)) { appeared = true }
        }
    }
}

/// #expiredScreen: below the header (inset: header-h 0 0 0), the centred
/// 340px column: mark, kicker, headline, body, date, actions, message.
struct ExpiredScreen: View {
    let doc: UiDocument
    let screen: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        let content = screen.findClass("expired-content")
        let compact = content?.has("is-compact") ?? false
        let hasMessage = content?.has("has-message") ?? false
        ScrollView(.vertical) {
            VStack(spacing: 8) {
                if !compact, let mark = content?.findClass("expired-mark") {
                    NodeIcon(node: mark, size: 20, color: look.accent.color)
                        .frame(width: 40, height: 40)
                        .background(Circle().fill(look.accentGlow.color))
                }
                if let kicker = content?.findClass("expired-kicker") {
                    CSSText(kicker.textContent, Fonts.bodyNS(10.56, .bold),
                            look.light ? RGBA(hex: 0xB45309).color : p.warning.color,
                            tracking: 10.56 * 0.16, uppercase: true)
                }
                if let title = doc["expiredTitle"] {
                    CSSText(title.textContent, Fonts.displayNS(22.4, weight: 600), p.textPrimary.color,
                            tracking: -0.03 * 22.4, lineHeight: cssLineHeight(22.4, 1.15), lines: nil, align: .center)
                }
                if let bodyText = doc["expiredBody"] {
                    CSSText(bodyText.textContent, Fonts.bodyNS(13.12), p.textSecondary.color, lineHeight: cssLineHeight(13.12, 1.5), lines: nil, align: .center)
                }
                if !hasMessage, let date = doc["expiredDate"], !date.textContent.isEmpty {
                    CSSText(date.textContent, Fonts.bodyNS(11.84), p.textMuted.color, lines: 2, align: .center)
                }
                if let actions = content?.findClass("expired-actions") {
                    VStack(spacing: 7) {
                        ForEach(actions.elements.filter { $0.shown && $0.tag == "button" }, id: \.nid) { b in
                            ExpiredAction(node: b)
                        }
                    }
                    .padding(.top, 8)
                }
                if let message = doc["expiredMessage"], message.has("is-shown") {
                    CSSText(message.textContent, Fonts.bodyNS(12.16), p.textSecondary.color, lineHeight: cssLineHeight(12.16, 1.4), lines: 3, align: .center)
                        .opacity(message.has("is-refreshing") ? 0.35 : 1)
                        .padding(.top, 2)
                }
            }
            .frame(maxWidth: 340)
            .frame(maxWidth: .infinity)
            .padding(EdgeInsets(top: 4, leading: 24, bottom: 12, trailing: 24))
            .frame(minHeight: 440 - 46 - 14 - 16)
        }
        .scrollIndicators(.never)
        .background(p.bgBase.color)
        .padding(.top, 46 + 14)
        .animation(.easeInOut(duration: 0.32), value: compact)
        .animation(.easeInOut(duration: 0.32), value: hasMessage)
    }
}

/// .expired-actions .btn-lg: the large buttons with padding-block 8px and
/// an inline spinner while busy (aria-busy keeps them undimmed).
struct ExpiredAction: View {
    let node: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let kind: LargeButton.Kind = node.has("btn-primary") ? .primary : (node.has("btn-ghost") ? .ghost : .quiet)
        let busy = node.attr("aria-busy") == "true"
        NodeButton(node) { hover in
            let p = look.p
            let (bg, fg, border): (Color, Color, Color) = {
                switch kind {
                case .primary: return ((hover ? look.accentHover : look.accent).color, look.accentText.color, .clear)
                case .ghost: return ((hover ? p.btnGhostHover : p.btnGhostBg).color, p.btnGhostText.color, .clear)
                default:
                    return hover ? (p.danger.alpha(0.07).color, p.danger.color, p.danger.color) : (.clear, p.textSecondary.color, p.border.color)
                }
            }()
            HStack(spacing: 8) {
                if busy || node.findClass("spinner") != nil {
                    Spinner(size: 13)
                }
                CSSText(node.textContent, Fonts.bodyNS(14.4, .semibold), fg, align: .center)
            }
            .frame(maxWidth: .infinity)
            .padding(.vertical, 9)
            .padding(.horizontal, 25)
            .background(Capsule().fill(bg))
            .overlay(Capsule().strokeBorder(border, lineWidth: 1))
            .opacity(node.disabled && !busy ? 0.4 : 1)
            .cssTransition(hover)
        }
    }
}

/// #deviceLimitScreen: the logo, title, subtitle, the device list and the
/// actions, centred in a 420px column on the base colour.
struct DeviceLimitScreen: View {
    let doc: UiDocument
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        ScrollView(.vertical) {
            VStack(spacing: 10) {
                if let logo = doc["deviceLimitScreen"]?.findClass("login-logo") {
                    NodeIcon(node: logo, size: 40, color: look.accent.color)
                        .opacity(0.9)
                        .padding(.bottom, 8)
                }
                if let title = doc["deviceLimitTitle"] {
                    CSSText(title.textContent, Fonts.displayNS(19.2, weight: 700), p.textPrimary.color, lines: nil, align: .center)
                }
                if let subtitle = doc["deviceLimitSubtitle"] {
                    CSSText(subtitle.textContent, Fonts.bodyNS(13.12), p.textSecondary.color, lineHeight: cssLineHeight(13.12, 1.5), lines: nil, align: .center)
                }
                if let list = doc["deviceList"] {
                    ScrollView(.vertical) {
                        DomFlow(node: list, spacing: 8, alignment: .leading)
                    }
                    .scrollIndicators(.automatic)
                    .frame(maxHeight: 200)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.top, 4)
                }
                VStack(spacing: 8) {
                    if let cont = doc["deviceLimitContinueBtn"], cont.shown {
                        LoginButton(node: cont, ghost: false)
                    }
                    if let logout = doc["deviceLimitLogoutBtn"], logout.shown {
                        GhostButton(node: logout, fontSize: 13.12)
                    }
                }
                .padding(.top, 4)
                CSSText(doc["deviceLimitMessage"]?.textContent ?? "", Fonts.bodyNS(13.6), p.textMuted.color, lines: nil, align: .center)
                    .frame(minHeight: 20)
            }
            .padding(EdgeInsets(top: 20, leading: 28, bottom: 24, trailing: 28))
            .frame(maxWidth: 420)
            .frame(maxWidth: .infinity, minHeight: 440)
        }
        .scrollIndicators(.never)
        .background(p.bgBase.color)
    }
}

/// #daemonRecoveryScreen: the 230px visual (rings, the signal disc, the
/// code) and the content (kicker, title, description, permission note,
/// the restart button, the message).
struct RecoveryScreen: View {
    let doc: UiDocument
    let screen: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        let working = screen.attr("data-state") == "working"
        HStack(spacing: 0) {
            ZStack {
                p.bgSurface.color
                Circle().strokeBorder(p.border.color, lineWidth: 1).frame(width: 350, height: 350).opacity(0.3)
                Circle().strokeBorder(p.border.color, lineWidth: 1).frame(width: 270, height: 270).opacity(0.55)
                VStack(spacing: 24) {
                    RecoverySignal(node: screen.findClass("daemon-recovery-signal"), working: working)
                    CSSText(screen.findClass("daemon-recovery-code")?.textContent ?? "", Fonts.monoNS(9.28), p.textMuted.color,
                            tracking: 9.28 * 0.14)
                }
                BrandLogo(size: 28, color: look.accent.color)
                    .padding(22)
                    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            }
            .frame(width: 230)
            .clipped()
            .overlay(alignment: .trailing) {
                Rectangle().fill(p.border.color).frame(width: 1)
            }

            ScrollView(.vertical) {
                VStack(alignment: .leading, spacing: 0) {
                    CSSText(screen.findClass("daemon-recovery-kicker")?.textContent ?? "", Fonts.bodyNS(9.6, .bold), p.danger.color,
                            tracking: 9.6 * 0.15, uppercase: true)
                        .padding(.bottom, 10)
                    // clamp(1.75rem, 5vw, 2.35rem) at 640px wide: 32px.
                    CSSText(doc["daemonRecoveryTitle"]?.textContent ?? "", Fonts.displayNS(32, weight: 600), p.textPrimary.color,
                            tracking: -0.03 * 32, lineHeight: cssLineHeight(32, 1.05), lines: nil)
                        .frame(maxWidth: 12 * 32 * 0.55, alignment: .leading)
                    CSSText(doc["daemonRecoveryDescription"]?.textContent ?? "", Fonts.bodyNS(14.4), p.textSecondary.color,
                            lineHeight: cssLineHeight(14.4, 1.55), lines: nil)
                        .padding(.top, 16)
                    if let perm = screen.findClass("daemon-recovery-permission") {
                        HStack(alignment: .top, spacing: 9) {
                            NodeIcon(node: perm, size: 17, color: look.accent.color)
                            CSSText(perm.findTag("span")?.textContent ?? "", Fonts.bodyNS(11.84), p.textMuted.color,
                                    lineHeight: cssLineHeight(11.84, 1.45), lines: nil)
                        }
                        .padding(.top, 20)
                    }
                    if let button = doc["daemonRecoveryBtn"] {
                        NodeButton(button, enabled: !button.disabled) { hover in
                            HStack(spacing: 10) {
                                CSSText(button.findClass("daemon-recovery-button-label")?.textContent ?? button.textContent,
                                        Fonts.bodyNS(14.08, .bold), look.accentText.color)
                                if button.disabled {
                                    Spinner(size: 16)
                                }
                            }
                            .padding(.vertical, 11)
                            .padding(.horizontal, 20)
                            .frame(minWidth: 164, minHeight: 44)
                            .background(RoundedRectangle(cornerRadius: 12).fill((hover ? look.accentHover : look.accent).color))
                            .offset(y: hover ? -1 : 0)
                            .opacity(button.disabled ? 0.75 : 1)
                            .cssTransition(hover)
                        }
                        .padding(.top, 24)
                    }
                    CSSText(doc["daemonRecoveryMessage"]?.textContent ?? "", Fonts.bodyNS(11.84), p.danger.color,
                            lineHeight: cssLineHeight(11.84, 1.4), lines: nil)
                        .frame(minHeight: 11.84 * 2.8, alignment: .topLeading)
                        .padding(.top, 12)
                }
                .padding(EdgeInsets(top: 40, leading: 48, bottom: 40, trailing: 48))
                .frame(maxWidth: .infinity, minHeight: 440, alignment: .leading)
            }
            .scrollIndicators(.never)
        }
        .background(p.bgBase.color)
    }
}

/// .daemon-recovery-signal: a 104px disc on the base colour with a deep
/// shadow; working pulses a 9px accent ring every 1.5s.
struct RecoverySignal: View {
    let node: UiNode?
    let working: Bool
    @Environment(\.look) private var look

    var body: some View {
        TimelineView(.animation(paused: !working)) { t in
            let phase = t.date.timeIntervalSinceReferenceDate.truncatingRemainder(dividingBy: 1.5) / 1.5
            let ring = working ? 9 * (0.5 - 0.5 * cos(phase * 2 * .pi)) : 0
            ZStack {
                Circle().fill(look.accentGlow.color).frame(width: 104 + 2 * ring, height: 104 + 2 * ring)
                Circle().fill(look.p.bgBase.color).frame(width: 104, height: 104)
                    .shadow(color: RGBA(0, 0, 0, 0.24).color, radius: 22, x: 0, y: 18)
                NodeIcon(node: node, size: 72, color: look.accent.color)
            }
            .frame(width: 104, height: 104)
        }
    }
}
