import AppKit
import SwiftUI

/// Text set the way a CSS rule sets it: one font, a colour, letter-spacing
/// (which also follows the last letter, as CSS's does), an optional
/// line-height (the extra split above and below each line, as Blink's
/// half-leading), and text-transform: uppercase.
struct CSSText: View {
    let text: String
    let font: NSFont
    var color: Color
    var tracking: CGFloat = 0
    var lineHeight: CGFloat?
    var uppercase = false
    var lines: Int? = 1
    var align: TextAlignment = .leading
    var underline = false

    init(_ text: String, _ font: NSFont, _ color: Color, tracking: CGFloat = 0, lineHeight: CGFloat? = nil,
         uppercase: Bool = false, lines: Int? = 1, align: TextAlignment = .leading, underline: Bool = false) {
        self.text = text
        self.font = font
        self.color = color
        self.tracking = tracking
        self.lineHeight = lineHeight
        self.uppercase = uppercase
        self.lines = lines
        self.align = align
        self.underline = underline
    }

    /// The line Text sets with no spacing: the font's ascent, descent and
    /// leading each rounded, as Chromium's line-height: normal is. From the
    /// unrounded sum, lineSpacing came out up to a pixel over per line, and
    /// the settings hints (line-height 1.4) ran 18px lines for 17.47.
    private var natural: CGFloat { cssNormalLineHeight(font) }

    var body: some View {
        let target = lineHeight ?? natural
        let extra = max(0, target - natural)
        // Blink floors the half-leading above a line's glyphs and gives the
        // rest below; split evenly, a 1.92px leading put the settings
        // description a pixel low.
        let above = (extra / 2).rounded(.down)
        Text(uppercase ? text.uppercased() : text)
            .font(Font(font as CTFont))
            .tracking(tracking)
            .underline(underline)
            .foregroundStyle(color)
            .lineLimit(lines)
            .multilineTextAlignment(align)
            .lineSpacing(extra)
            .padding(.top, above)
            .padding(.bottom, extra - above)
            .fixedSize(horizontal: false, vertical: true)
            // A line box tighter than the font's natural height: CSS
            // centres the glyphs in it (negative half-leading); SwiftUI
            // has no negative line spacing, so one line takes the box's
            // height and the glyphs stay centred in it. A set line-height
            // pins one line to it either way: Text's own line height runs
            // a little over ascender + descender + leading, which put ~1px
            // on every row of the settings rail.
            .frame(height: lines == 1 && (lineHeight != nil || target < natural) ? target : nil)
    }
}

/// A button the renderer drew: no AppKit chrome, the whole frame clickable.
struct BareButtonStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label.contentShape(Rectangle())
    }
}

/// A clickable element of the tree. Clicking sends the DOM click; disabled
/// follows the element. The label gets the hover state, as :hover did.
struct NodeButton<Label: View>: View {
    let node: UiNode?
    var enabled: Bool = true
    @ViewBuilder let label: (_ hover: Bool) -> Label

    @Environment(UiSession.self) private var session
    @State private var hover = false

    init(_ node: UiNode?, enabled: Bool = true, @ViewBuilder label: @escaping (_ hover: Bool) -> Label) {
        self.node = node
        self.enabled = enabled
        self.label = label
    }

    private var active: Bool { enabled && node != nil && !(node?.disabled ?? true) }

    var body: some View {
        Button {
            if let node, active {
                session.click(node)
            }
        } label: {
            label(hover && active)
        }
        .buttonStyle(BareButtonStyle())
        .focusEffectDisabled()
        .onHover { hover = $0 }
        .help(node?.attr("title") ?? "")
    }
}

/// The brand mark: logo-africa.png used as a mask and filled with a colour
/// (the renderer's -webkit-mask with background-color).
struct BrandLogo: View {
    let size: CGFloat
    let color: Color

    static let image: NSImage? = {
        guard let url = Bundle.main.url(forResource: "logo-africa", withExtension: "png") else { return nil }
        return NSImage(contentsOf: url)
    }()

    var body: some View {
        Group {
            if let image = Self.image {
                Image(nsImage: image)
                    .renderingMode(.template)
                    .resizable()
                    .interpolation(.high)
                    .aspectRatio(contentMode: .fit)
                    .foregroundStyle(color)
            } else {
                Color.clear
            }
        }
        .frame(width: size, height: size)
    }
}

/// An <svg> child of a node, drawn at a CSS size in the node's colour.
struct NodeIcon: View {
    let node: UiNode?
    let size: CGFloat
    let color: Color

    var body: some View {
        if let svg = node?.findTag("svg") ?? (node?.tag == "svg" ? node : nil), let view = SvgView(node: svg, color: color) {
            view.frame(width: size, height: size)
        } else {
            Color.clear.frame(width: size, height: size)
        }
    }
}

/// CSS's `transition` on a colour or opacity, for hover states.
extension View {
    func cssTransition<V: Equatable>(_ value: V, _ seconds: Double = 0.15) -> some View {
        animation(.easeInOut(duration: seconds), value: value)
    }

    /// Draws only when `shown`; [hidden] elements take no space.
    @ViewBuilder
    func shown(_ shown: Bool) -> some View {
        if shown {
            self
        }
    }
}

/// A one-pixel rounded border drawn inside the frame, as CSS's border is.
struct RoundedBorder: ViewModifier {
    let radius: CGFloat
    let color: Color
    var width: CGFloat = 1
    var dash: [CGFloat] = []

    func body(content: Content) -> some View {
        content.overlay(
            RoundedRectangle(cornerRadius: radius, style: .circular)
                .strokeBorder(color, style: StrokeStyle(lineWidth: width, dash: dash))
        )
    }
}

extension View {
    func cssBorder(_ color: Color, radius: CGFloat, width: CGFloat = 1, dash: [CGFloat] = []) -> some View {
        modifier(RoundedBorder(radius: radius, color: color, width: width, dash: dash))
    }
}

/// Chromium's `line-height: normal`: the font's rounded ascent plus its
/// rounded descent (plus line gap), in px.
func cssNormalLineHeight(_ font: NSFont) -> CGFloat {
    (font.ascender).rounded() + (-font.descender).rounded() + font.leading.rounded()
}

/// The spinner (.spinner): a 2px ring in the track colour whose top
/// quarter is the active colour, turning once every 0.85s.
struct Spinner: View {
    var size: CGFloat = 14
    var line: CGFloat = 2
    @Environment(\.look) private var look

    var body: some View {
        TimelineView(.animation) { t in
            let angle = t.date.timeIntervalSinceReferenceDate.truncatingRemainder(dividingBy: 0.85) / 0.85 * 360
            ZStack {
                Circle().strokeBorder(look.p.spinnerTrack.color, lineWidth: line)
                Circle()
                    .inset(by: line / 2)
                    .trim(from: 0, to: 0.25)
                    .stroke(look.p.spinnerActive.color, style: StrokeStyle(lineWidth: line, lineCap: .butt))
                    // The quarter starts at 3 o'clock; centre it on 12, then spin.
                    .rotationEffect(.degrees(angle - 135))
            }
        }
        .frame(width: size, height: size)
    }
}
