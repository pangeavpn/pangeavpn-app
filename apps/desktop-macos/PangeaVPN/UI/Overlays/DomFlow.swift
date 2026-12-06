import AppKit
import SwiftUI

/// A generic drawing of a subtree for the less-travelled screens (modals,
/// device lists, settings rows nobody styled yet): blocks stack, rows with
/// "actions" in their class lay out side by side, buttons take the look of
/// their CSS family, inputs become fields, text takes its class's size.
/// Screens with their own view use it for their bodies' odd corners.
struct DomFlow: View {
    let node: UiNode
    var spacing: CGFloat = 10
    var alignment: HorizontalAlignment = .center

    var body: some View {
        VStack(alignment: alignment, spacing: spacing) {
            ForEach(node.elements.filter { $0.shown }, id: \.nid) { child in
                DomElement(node: child, alignment: alignment)
            }
        }
    }
}

struct DomElement: View {
    let node: UiNode
    var alignment: HorizontalAlignment = .center
    @Environment(\.look) private var look

    private var textAlign: TextAlignment {
        switch alignment {
        case .leading: return .leading
        case .trailing: return .trailing
        default: return .center
        }
    }

    var body: some View {
        // AnyView breaks the recursion of DomElement inside DomFlow.
        content
    }

    private var content: AnyView {
        let p = look.p
        let n = node
        if !n.shown {
            return AnyView(EmptyView())
        }
        if n.has("spinner") {
            return AnyView(Spinner().padding(.vertical, n.parent?.has("device-list-loading") == true ? 16 : 0))
        }
        if n.has("device-list-loading") {
            return AnyView(Spinner().padding(.vertical, 16).frame(maxWidth: .infinity))
        }
        if n.tag == "svg" {
            return AnyView(NodeIcon(node: n, size: 20, color: look.accent.color))
        }
        if n.tag == "input" {
            return AnyView(PlainField(node: n))
        }
        if n.tag == "button" {
            return AnyView(button(n))
        }
        if n.has("device-item") {
            return AnyView(DeviceItem(item: n))
        }
        if ["h1", "h2", "h3"].contains(n.tag) {
            return AnyView(
                CSSText(n.textContent, Fonts.displayNS(17.6, weight: 700), p.textPrimary.color, lines: nil, align: textAlign)
                    .frame(maxWidth: .infinity, alignment: Alignment(horizontal: alignment, vertical: .center))
            )
        }
        if n.has("update-versions") {
            return AnyView(UpdateVersions(node: n))
        }
        let blockChildren = n.elements.filter { !["span", "strong", "a", "em", "b", "code"].contains($0.tag) }
        if blockChildren.isEmpty {
            // Text-only: the class picks the size and colour.
            let text = n.textContent
            if text.isEmpty {
                return AnyView(EmptyView())
            }
            let (font, color) = textStyle(n)
            return AnyView(
                CSSText(text, font, color.color, lineHeight: cssLineHeight(font.pointSize, 1.45), lines: nil, align: textAlign)
                    .frame(maxWidth: .infinity, alignment: Alignment(horizontal: alignment, vertical: .center))
            )
        }
        if n.classList.contains(where: { $0.hasSuffix("actions") }) {
            return AnyView(
                HStack(spacing: 8) {
                    if alignment != .leading { Spacer(minLength: 0) }
                    ForEach(n.elements.filter { $0.shown }, id: \.nid) { child in
                        DomElement(node: child, alignment: alignment)
                    }
                    if alignment == .center { Spacer(minLength: 0) }
                }
            )
        }
        return AnyView(DomFlow(node: n, spacing: n.has("device-list") ? 8 : 10, alignment: alignment))
    }

    private func textStyle(_ n: UiNode) -> (NSFont, RGBA) {
        let p = look.p
        if n.has("diagnostics-code") {
            return (Fonts.monoNS(20, .bold), p.textPrimary)
        }
        if n.has("diagnostics-result-title") {
            return (Fonts.bodyNS(15, .semibold), p.textPrimary)
        }
        if n.has("diagnostics-note-label") {
            return (Fonts.bodyNS(12, .semibold), p.textPrimary)
        }
        if n.has("diagnostics-text") {
            return (Fonts.bodyNS(13), p.textSecondary)
        }
        if n.classList.contains(where: { $0.hasSuffix("message") || $0.hasSuffix("subtitle") || $0.hasSuffix("note") }) {
            return (Fonts.bodyNS(13.12), p.textMuted)
        }
        return (Fonts.bodyNS(13.12), p.textSecondary)
    }

    @ViewBuilder
    private func button(_ n: UiNode) -> some View {
        if n.has("login-button") {
            LoginButton(node: n, ghost: n.has("btn-ghost"))
        } else if n.has("btn-primary") {
            LargeButton(node: n, kind: .primary)
        } else if n.has("btn-quiet") {
            LargeButton(node: n, kind: .quiet)
        } else if n.has("btn-danger") {
            LargeButton(node: n, kind: .danger)
        } else if n.has("update-close") || n.has("settings-overlay-close") || n.has("server-picker-overlay-close") {
            CloseButton(node: n)
        } else if n.classList.contains(where: { $0.hasPrefix("device-") && $0.hasSuffix("-btn") }) {
            SmallButton(node: n)
        } else {
            GhostButton(node: n)
        }
    }
}

/// .update-close and its relatives: a 32px accent circle with an X of two
/// 14x2 bars in the accent text colour.
struct CloseButton: View {
    let node: UiNode
    @Environment(\.look) private var look

    var body: some View {
        NodeButton(node) { hover in
            ZStack {
                Circle().fill((hover ? look.accentHover : look.accent).color)
                RoundedRectangle(cornerRadius: 1).fill(look.accentText.color).frame(width: 14, height: 2).rotationEffect(.degrees(45))
                RoundedRectangle(cornerRadius: 1).fill(look.accentText.color).frame(width: 14, height: 2).rotationEffect(.degrees(-45))
            }
            .frame(width: 32, height: 32)
            .cssTransition(hover)
        }
    }
}

/// .device-rename-btn / -save-btn / -remove-btn: 5px 14px, radius 6.
struct SmallButton: View {
    let node: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        NodeButton(node) { hover in
            let (bg, fg, border): (Color, Color, Color) = {
                if node.has("device-remove-btn") {
                    return hover ? (p.danger.color, .white, p.danger.color) : (.clear, p.danger.color, p.danger.color)
                }
                if node.has("device-rename-save-btn") {
                    return (look.accent.color, look.accentText.color, look.accent.color)
                }
                return (hover ? p.bgElevated.color : .clear, p.textPrimary.color, p.border.color)
            }()
            CSSText(node.textContent, Fonts.bodyNS(12.48, .semibold), fg)
                .padding(.vertical, 5)
                .padding(.horizontal, 14)
                .background(RoundedRectangle(cornerRadius: 6).fill(bg))
                .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(border, lineWidth: 1))
                .opacity(node.disabled ? 0.4 : (node.has("device-rename-save-btn") && hover ? 0.85 : 1))
                .cssTransition(hover)
        }
    }
}

/// .device-item: the name (with the "this device" badge) and the date on
/// the left, the actions on the right.
struct DeviceItem: View {
    let item: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        let info = item.findClass("device-info")
        let actions = item.findClass("device-actions")
        HStack(spacing: 12) {
            VStack(alignment: .leading, spacing: 2) {
                if let input = info?.findTag("input") {
                    PlainField(node: input, compact: true)
                } else if let name = info?.findClass("device-name") {
                    HStack(spacing: 6) {
                        CSSText(name.elements.isEmpty ? name.textContent : (name.children.first(where: { $0.isText })?.text ?? name.textContent),
                                Fonts.bodyNS(14.08, .semibold), p.textPrimary.color)
                            .truncationMode(.tail)
                        if let badge = item.findClass("device-current-badge") {
                            CSSText(badge.textContent, Fonts.bodyNS(10.4, .semibold), look.accent.color, tracking: 10.4 * 0.04, uppercase: true)
                                .padding(.vertical, 1)
                                .padding(.horizontal, 8)
                                .background(Capsule().fill(look.accentGlow.color))
                        }
                    }
                }
                if let date = info?.findClass("device-date") {
                    CSSText(date.textContent, Fonts.bodyNS(12), p.textMuted.color)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            if let actions {
                HStack(spacing: 6) {
                    ForEach(actions.elements.filter { $0.shown }, id: \.nid) { b in
                        if b.tag == "button" {
                            SmallButton(node: b)
                        }
                    }
                }
            }
        }
        .padding(.vertical, 10)
        .padding(.horizontal, 14)
        .background(RoundedRectangle(cornerRadius: 10).fill(p.bgSurface.color))
        .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(p.border.color, lineWidth: 1))
    }
}

/// An ordinary <input>: 9px 12px, radius 10, elevated, 13px.
struct PlainField: View {
    let node: UiNode
    var compact = false
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        DomTextField(node: node, font: Fonts.bodyNS(compact ? 14.08 : 13, compact ? .semibold : .regular), color: p.textPrimary.color,
                     placeholderColor: RGBA(hex: 0x757575).color, alignment: .leading)
            .padding(.vertical, compact ? 4 : 9)
            .padding(.horizontal, compact ? 8 : 12)
            .background(RoundedRectangle(cornerRadius: compact ? 6 : 10).fill((compact ? p.fieldBg : p.bgElevated).color))
            .overlay(RoundedRectangle(cornerRadius: compact ? 6 : 10).strokeBorder((compact ? p.fieldBorder : p.border).color, lineWidth: 1))
            .opacity(node.disabled ? 0.5 : 1)
    }
}

/// .update-versions: Current v1 -> Latest v2.
struct UpdateVersions: View {
    let node: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        HStack(spacing: 8) {
            ForEach(node.elements, id: \.nid) { span in
                if span.has("update-version-label") {
                    CSSText(span.textContent, Fonts.bodyNS(11.2), p.textMuted.color, tracking: 11.2 * 0.08, uppercase: true)
                } else if span.has("update-version-value") {
                    CSSText(span.textContent, Fonts.monoNS(13.6, .semibold), p.textPrimary.color)
                } else if span.has("update-arrow") {
                    CSSText(span.textContent, Fonts.bodyNS(13.6, .bold), look.accent.color)
                } else {
                    CSSText(span.textContent, Fonts.bodyNS(13.6), p.textSecondary.color)
                }
            }
        }
        .frame(maxWidth: .infinity)
    }
}
