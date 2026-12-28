import AppKit
import SwiftUI

/// --card-shadow: two stacked shadows (blur radius r is a Gaussian sigma
/// of r/2, which is SwiftUI's radius).
struct CardShadow: ViewModifier {
    @Environment(\.look) private var look

    func body(content: Content) -> some View {
        let s = look.p.cardShadow
        content
            .shadow(color: s[0].color.color, radius: s[0].blur / 2, x: 0, y: s[0].y)
            .shadow(color: s[1].color.color, radius: s[1].blur / 2, x: 0, y: s[1].y)
    }
}

extension View {
    func cardShadow() -> some View { modifier(CardShadow()) }
}

/// #loadingScreen: the wordmark, a 24px spinner and the message, centred
/// on the base colour. index.ts hides it with an inline display:none.
struct LoadingScreen: View {
    let doc: UiDocument
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        VStack(spacing: 20) {
            Text(doc["loadingScreen"]?.findTag("h1")?.textContent ?? "PangeaVPN")
                .font(Fonts.display(24, weight: 600))
                .tracking(-0.02 * 24)
                .foregroundStyle(p.textPrimary.color)
                .domText(doc["loadingScreen"]?.findTag("h1"))
            Spinner(size: 24, line: 2.5)
            CSSText(doc["loadingMessage"]?.textContent ?? "", Fonts.bodyNS(13.6), p.textMuted.color, lines: nil, align: .center)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(p.bgBase.color)
        .contentShape(Rectangle())
    }
}

/// #menuDropdown: under the menu button (top: 100% + 6px, right 0),
/// translucent surface, 16px radius, the card shadow; .open shows it.
struct MenuDropdown: View {
    let doc: UiDocument
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        let open = doc["menuDropdown"]?.has("open") ?? false
        let items = doc["menuDropdown"]?.elements.filter { $0.has("menu-item") && $0.shown } ?? []
        VStack(alignment: .leading, spacing: 0) {
            ForEach(items, id: \.nid) { item in
                MenuItemRow(item: item)
            }
        }
        // Closed, it is still here, only clear: not to a screen reader.
        // Said of the items' own stack: a lone item takes the frame of
        // the view the flag is on.
        .domLayerAway(!open)
        .padding(4)
        .frame(minWidth: 180, alignment: .leading)
        .fixedSize()
        // backdrop-filter: blur(4px) is left out: a material would tint
        // the surface, and 4px barely shows through a 50% fill.
        .background(RoundedRectangle(cornerRadius: 16).fill(p.bgSurface.alpha(0.5).color))
        .overlay(RoundedRectangle(cornerRadius: 16).strokeBorder(p.border.alpha(0.3).color, lineWidth: 1))
        .cardShadow()
        .opacity(open ? 1 : 0)
        .offset(y: open ? 0 : -8)
        .allowsHitTesting(open)
        .animation(.easeInOut(duration: 0.15), value: open)
    }
}

/// .menu-item: padding 8px 12px, 0.85rem, the ghost fill on hover.
struct MenuItemRow: View {
    let item: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        let update = item.has("menu-update-item")
        NodeButton(item) { hover in
            // .menu-update-item: the accent fill, bold, 8px radius, a glow.
            let fill: Color = update ? (hover ? look.accentHover : look.accent).color : (hover ? p.btnGhostBg.color : .clear)
            CSSText(item.textContent, Fonts.bodyNS(13.6, update ? .bold : .regular),
                    (update ? look.accentText : p.textPrimary).color)
                .padding(.vertical, 8)
                .padding(.horizontal, 12)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(RoundedRectangle(cornerRadius: update ? 8 : 6).fill(fill))
                .shadow(color: update ? look.accentGlow.color : .clear, radius: 3, x: 0, y: 2)
                .padding(.vertical, update ? 2 : 0)
                .animation(.easeInOut(duration: 0.1), value: hover)
        }
    }
}

/// #toastContainer: pills stacked from the top, centred; red by default,
/// green with .toast-success, amber with .toast-notice, slate with .toast-info.
/// Never takes the pointer.
struct ToastStack: View {
    let doc: UiDocument

    var body: some View {
        let toasts = doc["toastContainer"]?.elements.filter { $0.has("toast") } ?? []
        VStack(spacing: 6) {
            ForEach(toasts, id: \.nid) { toast in
                ToastPill(toast: toast)
            }
        }
        .padding(16)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
        .allowsHitTesting(false)
    }
}

struct ToastPill: View {
    let toast: UiNode
    @State private var shown = false

    var body: some View {
        let success = toast.has("toast-success")
        let notice = toast.has("toast-notice")
        let info = toast.has("toast-info")
        let plain: RGBA = success ? RGBA.bytes(22, 163, 74, 0.82) : RGBA.bytes(220, 38, 38, 0.82)
        let marked: RGBA = notice ? RGBA.bytes(180, 83, 9, 0.9) : plain
        let tint: RGBA = info ? RGBA.bytes(51, 65, 85, 0.92) : marked
        let visible = shown && !toast.has("toast-out")
        let font = Fonts.bodyNS(13.6, .medium)
        // One line, and the pill is as wide as it. A message too long for
        // one (the inspection notice) takes the width the container
        // leaves, its lines from the start edge: .toast has no text-align.
        ViewThatFits(in: .horizontal) {
            CSSText(toast.textContent, font, .white, lines: nil, align: .center)
            CSSText(toast.textContent, font, .white, lines: nil, align: .leading)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.vertical, 10)
        .padding(.horizontal, 20)
        .background(Capsule().fill(tint.color))
        .shadow(color: tint.alpha(0.28).color, radius: 12, x: 0, y: 4)
        .opacity(visible ? 1 : 0)
        .offset(y: visible ? 0 : -20)
        .animation(.easeInOut(duration: 0.35), value: visible)
        .onAppear { shown = true }
    }
}
