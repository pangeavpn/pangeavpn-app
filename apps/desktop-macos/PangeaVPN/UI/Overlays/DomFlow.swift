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
            PillButton(node: n)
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

/// .device-rename-btn / -save-btn / -remove-btn. Their own rules (an
/// outline, a red one for Remove) lose to the base rule for a <button> with
/// none of the excepted classes, which is longer: all three are accent
/// pills, 5px 14px inside a 1px transparent border, 0.78rem semibold.
struct SmallButton: View {
    let node: UiNode
    @Environment(\.look) private var look

    var body: some View {
        NodeButton(node) { hover in
            CSSText(node.textContent, Fonts.bodyNS(12.48, .semibold), look.accentText.color)
                .fixedSize()
                .padding(.vertical, 6)
                .padding(.horizontal, 15)
                .background(Capsule().fill((hover ? look.accentHover : look.accent).color))
                .opacity(node.disabled ? 0.4 : 1)
                .cssTransition(hover)
        }
    }
}

/// .device-item: the name (with the "this device" badge) and the date on
/// the left, taking what the actions on the right leave.
struct DeviceItem: View {
    let item: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let p = look.p
        let info = item.findClass("device-info")
        let actions = item.findClass("device-actions")
        HStack(spacing: 12) {
            VStack(alignment: .leading, spacing: 2) {
                if let input = info?.findTag("input"), input.shown {
                    PlainField(node: input, compact: true)
                }
                if let name = info?.findClass("device-name"), name.shown {
                    DeviceName(name: name)
                }
                if let date = info?.findClass("device-date") {
                    // It wraps where the actions leave it little room.
                    // EXPERIMENT (one CI run): Text pulls a word down to
                    // keep the last one company ("Sep / 10, 2026" for the
                    // renderer's "Sep 10, / 2026"); three endings that
                    // might stop it, one a row.
                    let row = item.parent?.elements.firstIndex(where: { $0.nid == item.nid }) ?? 0
                    let ending = [" \u{200B}", " \u{00A0}", "\u{200B}"][row % 3]
                    CSSText(date.textContent + ending, Fonts.bodyNS(12), p.textMuted.color, lines: nil)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            if let actions {
                HStack(spacing: 6) {
                    ForEach(actions.elements.filter { $0.shown && $0.tag == "button" }, id: \.nid) { b in
                        SmallButton(node: b)
                    }
                }
                .fixedSize()
            }
        }
        // 10px 14px inside the 1px border.
        .padding(.vertical, 11)
        .padding(.horizontal, 15)
        .background(RoundedRectangle(cornerRadius: 10).fill(p.bgSurface.color))
        .cssBorder(p.border.color, radius: 10)
    }
}

/// .device-name: one line that never wraps, the name then (a space and a
/// 6px margin on) the badge. Where the two do not fit, the renderer drops
/// the badge whole and ends the line with an ellipsis.
private struct DeviceName: View {
    let name: UiNode
    @Environment(\.look) private var look

    var body: some View {
        let font = Fonts.bodyNS(14.08, .semibold)
        let badge = name.findClass("device-current-badge")
        let text = name.elements.first(where: { !$0.has("device-current-badge") })?.textContent
            ?? name.children.first(where: { $0.isText })?.text ?? name.textContent
        if let badge {
            let space = (" " as NSString).size(withAttributes: [.font: font]).width
            ViewThatFits(in: .horizontal) {
                HStack(spacing: space + 6) {
                    CSSText(text, font, look.p.textPrimary.color)
                        .fixedSize()
                    CSSText(badge.textContent, Fonts.bodyNS(10.4, .semibold), look.accent.color, tracking: 10.4 * 0.04, uppercase: true)
                        .fixedSize()
                        .padding(.vertical, 1)
                        .padding(.horizontal, 8)
                        .background(Capsule().fill(look.accentGlow.color))
                }
                CSSText(text + " \u{2026}", font, look.p.textPrimary.color)
                    .truncationMode(.tail)
            }
            // The badge, an inline-block set on the middle, makes the line
            // box 15/64px taller, shown or not.
            .frame(height: cssNormalLineHeight(font) + 15.0 / 64, alignment: .top)
        } else {
            CSSText(text, font, look.p.textPrimary.color)
                .truncationMode(.tail)
        }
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

/// .update-versions: Current v1 -> Latest v2, centred, 8px apart. A flex
/// row: where the five do not fit the card, a version that can break (at
/// a hyphen: 0.0.0-preview) takes what the rest leave and wraps, centred.
struct UpdateVersions: View {
    let node: UiNode
    @Environment(\.look) private var look

    var body: some View {
        ViewThatFits(in: .horizontal) {
            row(wrapping: false)
            row(wrapping: true)
        }
        .frame(maxWidth: .infinity)
    }

    private func row(wrapping: Bool) -> some View {
        let p = look.p
        return HStack(spacing: 8) {
            ForEach(node.elements, id: \.nid) { span in
                if span.has("update-version-label") {
                    CSSText(span.textContent, Fonts.bodyNS(11.2), p.textMuted.color, tracking: 11.2 * 0.08, uppercase: true)
                        .fixedSize()
                } else if span.has("update-version-value") {
                    if wrapping && span.textContent.contains("-") {
                        CSSText(span.textContent, Fonts.monoNS(13.6, .semibold), p.textPrimary.color, lines: nil, align: .center)
                            .frame(maxWidth: .infinity)
                    } else {
                        CSSText(span.textContent, Fonts.monoNS(13.6, .semibold), p.textPrimary.color)
                            .fixedSize()
                    }
                } else if span.has("update-arrow") {
                    CSSText(span.textContent, Fonts.bodyNS(13.6, .bold), look.accent.color)
                        .fixedSize()
                } else {
                    CSSText(span.textContent, Fonts.bodyNS(13.6), p.textSecondary.color)
                        .fixedSize()
                }
            }
        }
    }
}
