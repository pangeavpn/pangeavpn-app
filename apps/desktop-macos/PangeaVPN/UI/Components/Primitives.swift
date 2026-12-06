import AppKit
import SwiftUI

/// Text set the way a CSS rule sets it: one font, a colour, letter-spacing
/// (which also follows the last letter, as CSS's does), an optional
/// line-height (the extra split above and below each line, as Blink's
/// half-leading), text-transform: uppercase, and an underline at a
/// text-underline-offset.
struct CSSText: View {
    let text: String
    let font: NSFont
    var color: Color
    var tracking: CGFloat = 0
    var lineHeight: CGFloat?
    var uppercase = false
    var lines: Int? = 1
    var align: TextAlignment = .leading
    /// text-decoration: underline with this text-underline-offset, in px
    /// below the baseline. Text's own underline hugs the baseline and
    /// breaks around descenders; the renderer's sits clear of them.
    var underlineOffset: CGFloat?
    /// user-select: text on a wrapped paragraph. Only a Text can be
    /// selected, so the paragraph keeps Text's own lines (below).
    var selectable = false

    init(_ text: String, _ font: NSFont, _ color: Color, tracking: CGFloat = 0, lineHeight: CGFloat? = nil,
         uppercase: Bool = false, lines: Int? = 1, align: TextAlignment = .leading, underlineOffset: CGFloat? = nil,
         selectable: Bool = false) {
        self.text = text
        self.font = font
        self.color = color
        self.tracking = tracking
        self.lineHeight = lineHeight
        self.uppercase = uppercase
        self.lines = lines
        self.align = align
        self.underlineOffset = underlineOffset
        self.selectable = selectable
    }

    var body: some View {
        // Text's own line and Chromium's are not the same: Text's can be a
        // pixel taller below the baseline (11.52px: 14 for 13), and Blink
        // raises Helvetica's ascent. The CSS line box is built around
        // Text's line from the difference.
        let own = textLineHeight(font)
        let raised = blinkAscentAdjust(font)
        let normal = cssNormalLineHeight(font)
        // Blink lays out in 1/64px units and cuts a length to one.
        let target = lineHeight.map { ($0 * 64).rounded(.down) / 64 } ?? normal
        // Blink's half-leading: the extra (or, in a box tighter than the
        // font, the shortfall) split with the floored half above the
        // glyphs. Split evenly, a 1.92px leading put the settings
        // description a pixel low.
        let above = ((target - normal) / 2).rounded(.down) + raised
        let set = Text(uppercase ? text.uppercased() : text)
            .font(Font(font as CTFont))
            .tracking(tracking)
            .foregroundStyle(color)
            .lineLimit(lines)
            .multilineTextAlignment(align)
            // Lines `target` apart; a box tighter than Text's line cannot
            // be, and only its first line is placed.
            .lineSpacing(max(0, target - own))
        Group {
            if lines == 1 {
                Advance(width: LineSetter.of(uppercase ? text.uppercased() : text, font, tracking).lines(in: nil).widest) {
                    set
                        // Negative where the box is tighter than Text's
                        // line: the glyphs rise by the half, and what Text
                        // adds under the line is given back.
                        .padding(.top, above)
                        .padding(.bottom, target - own - above)
                        .fixedSize(horizontal: false, vertical: true)
                        // One line is its line box's height, the glyphs
                        // where Blink puts them from its top.
                        .frame(height: target, alignment: .top)
                }
            } else if lines == nil, !selectable {
                Paragraph(text: uppercase ? text.uppercased() : text, font: font, color: color, tracking: tracking,
                          target: target, above: above, align: align)
            } else {
                // A line limit, or a selection: Text's own paragraph. It
                // will not leave a last word alone on a line, and it sets
                // each line a whole number of pixels from the first,
                // rounded up, so one can sit a pixel low.
                LineBoxes(own: own, target: target, above: above) { set }
            }
        }
        .overlay(alignment: .topLeading) {
            if let underlineOffset {
                // A pixel thick, its top the offset below the baseline.
                Rectangle()
                    .fill(color)
                    .frame(height: 1)
                    .offset(y: above + font.ascender.rounded() + underlineOffset)
            }
        }
    }
}

/// One line of text as wide as its advance. A Text reports its width to
/// the whole pixel above, where an inline box is its text's advance to
/// 1/64px: in a row of buttons the halves add up (the logs' fifth was 3px
/// along). The Text is still given the pixel it asks for, or it would
/// truncate; given less than the advance it truncates as before.
private struct Advance: Layout {
    let width: CGFloat

    private func offer(_ offered: CGFloat?) -> CGFloat? {
        guard let offered, offered >= width - 0.01 else { return offered }
        return max(offered, width.rounded(.up))
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard let text = subviews.first else { return .zero }
        let size = text.sizeThatFits(ProposedViewSize(width: offer(proposal.width), height: proposal.height))
        // Anything else is not this advance rounded up: a truncated
        // line, or a text Core Text measures otherwise than Text does.
        guard size.width >= width, size.width - width < 1 else { return size }
        return CGSize(width: width, height: size.height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        subviews.first?.place(at: bounds.origin, anchor: .topLeading,
                              proposal: ProposedViewSize(width: offer(bounds.width), height: bounds.height))
    }
}

/// A wrapped paragraph as its CSS line boxes: n lines are n line-heights
/// tall, the first line's glyphs `above` below the top. Text reports its
/// own height rounded up to a whole pixel (three 15px lines 2.47px apart
/// are 50px to it, not 49.94), and the fractions added up down a pane: the
/// settings pane's first switch was laid out at y 261.52 for the
/// renderer's 261.48, and drawn a pixel lower. The number of lines is read
/// back from that height.
private struct LineBoxes: Layout {
    let own: CGFloat
    let target: CGFloat
    let above: CGFloat

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard let text = subviews.first else { return .zero }
        let size = text.sizeThatFits(ProposedViewSize(width: proposal.width, height: nil))
        let gap = max(0, target - own)
        let lines = max(1, ((size.height + gap) / (own + gap)).rounded())
        // A box tighter than Text's line keeps Text's lines, as one line
        // does: the last gives back what the first gave up.
        return CGSize(width: size.width, height: lines * own + (lines - 1) * gap + target - own)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        subviews.first?.place(at: CGPoint(x: bounds.minX, y: bounds.minY + above), anchor: .topLeading,
                              proposal: ProposedViewSize(width: bounds.width, height: nil))
    }
}

/// A wrapped paragraph as Blink sets one. Text's own paragraph differs in
/// two ways: it pulls a word down rather than leave the last alone on a
/// line, where Blink gives each line every word that fits; and its lines
/// are a whole number of pixels from the first, rounded up, where Blink
/// keeps the fractions (12.48px at 1.45 is 18.09375px a line) and rounds
/// each line where it lands on the screen. So the lines are broken here,
/// by Core Text, and each is drawn as a Text of its own at Blink's place.
private struct Paragraph: View {
    let text: String
    let font: NSFont
    let color: Color
    let tracking: CGFloat
    let target: CGFloat
    let above: CGFloat
    let align: TextAlignment
    @Environment(\.layoutDirection) private var direction
    @Environment(\.displayScale) private var scale
    @State private var placed = PlacedWidth()

    var body: some View {
        let setter = LineSetter.of(text, font, tracking)
        ParagraphBox(setter: setter, target: target, placed: placed) {
            GeometryReader { g in
                // Where the paragraph's corner falls within a pixel: all
                // the drawing needs of the position, and it changes seldom
                // (scrolling moves by whole pixels).
                let frame = g.frame(in: .global)
                let bleed = ParagraphBox.bleed
                ParagraphLines(setter: setter, font: font, color: color, tracking: tracking, target: target,
                               above: above, edge: edge, width: placed.width ?? frame.width - 2 * bleed,
                               phase: CGPoint(x: Self.phase((frame.minX + bleed) * scale), y: Self.phase((frame.minY + bleed) * scale)),
                               scale: scale)
                    .equatable()
            }
        }
        .allowsHitTesting(false)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(text)
        .accessibilityAddTraits(.isStaticText)
    }

    /// The part of a pixel a position is into one, to 1/64.
    private static func phase(_ at: CGFloat) -> CGFloat {
        ((at - at.rounded(.down)) * 64).rounded() / 64
    }

    /// 0 for lines at the left, 0.5 centred, 1 at the right.
    private var edge: CGFloat {
        switch align {
        case .center: return 0.5
        case .leading: return direction == .rightToLeft ? 1 : 0
        case .trailing: return direction == .rightToLeft ? 0 : 1
        }
    }
}

/// The paragraph's lines, drawn. Not redrawn while nothing of it changes.
private struct ParagraphLines: View, Equatable {
    let setter: LineSetter
    let font: NSFont
    let color: Color
    let tracking: CGFloat
    let target: CGFloat
    let above: CGFloat
    let edge: CGFloat
    /// The width the paragraph was laid out at. The canvas's own is that
    /// to a whole pixel, and a pixel less broke the lines a word early.
    let width: CGFloat
    let phase: CGPoint
    let scale: CGFloat

    static func == (a: ParagraphLines, b: ParagraphLines) -> Bool {
        a.setter === b.setter && a.color == b.color && a.target == b.target && a.above == b.above
            && a.edge == b.edge && a.width == b.width && a.phase == b.phase && a.scale == b.scale
    }

    var body: some View {
        Canvas { context, _ in
            let bleed = ParagraphBox.bleed
            for (k, line) in setter.lines(in: width).lines.enumerated() where !line.text.isEmpty {
                let set = context.resolve(
                    Text(line.text)
                        .font(Font(font as CTFont))
                        .tracking(tracking)
                        .foregroundStyle(color)
                )
                // Blink rounds each line box's top where it lands on the
                // screen. The canvas is itself drawn from the nearest
                // pixel, so a line is a whole number of pixels from its
                // corner: at a fraction, the Text was drawn from the pixel
                // below (a paragraph 0.78px into a pixel sat one low).
                let left = (phase.x + (width - line.width) * edge * scale).rounded() - phase.x.rounded()
                let top = (phase.y + CGFloat(k) * target * scale).rounded() - phase.y.rounded()
                context.draw(set, at: CGPoint(x: bleed + left / scale, y: bleed + top / scale + above), anchor: .topLeading)
            }
        }
    }
}

/// A paragraph's box: n lines are n line-heights tall and as wide as the
/// widest. The drawing is given `bleed` more on every side, for the glyphs
/// that leave their line box (a line-height tighter than the font).
private struct ParagraphBox: Layout {
    let setter: LineSetter
    let target: CGFloat
    let placed: PlacedWidth
    static let bleed: CGFloat = 4

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let set = setter.lines(in: proposal.width)
        return CGSize(width: set.widest, height: CGFloat(set.lines.count) * target)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let bleed = Self.bleed
        placed.width = bounds.width
        subviews.first?.place(at: CGPoint(x: bounds.minX - bleed, y: bounds.minY - bleed), anchor: .topLeading,
                              proposal: ProposedViewSize(width: bounds.width + 2 * bleed, height: bounds.height + 2 * bleed))
    }
}

/// The width a paragraph's box was placed at, from its layout to its
/// drawing: a view is told its size only to the whole pixel.
private final class PlacedWidth {
    var width: CGFloat?
}

/// A text's line breaks at a width, as Core Text's typesetter suggests
/// them: each line takes all that fits, the space it breaks at hanging
/// past the edge, and a newline ends one (white-space: pre-wrap).
final class LineSetter {
    struct Line {
        /// Without the space or newline it broke at.
        let text: String
        let width: CGFloat
    }

    private let string: NSString
    private let typesetter: CTTypesetter
    private var broken: [CGFloat: (lines: [Line], widest: CGFloat)] = [:]

    private static let known: NSCache<NSString, LineSetter> = {
        let cache = NSCache<NSString, LineSetter>()
        cache.countLimit = 512
        return cache
    }()

    /// One per text, font and tracking: views are rebuilt far more often
    /// than their text changes.
    static func of(_ text: String, _ font: NSFont, _ tracking: CGFloat) -> LineSetter {
        let key = "\(font.fontName)@\(font.pointSize)@\(tracking)\n\(text)" as NSString
        if let setter = known.object(forKey: key) { return setter }
        let setter = LineSetter(text, font, tracking)
        known.setObject(setter, forKey: key)
        return setter
    }

    private init(_ text: String, _ font: NSFont, _ tracking: CGFloat) {
        string = text as NSString
        var attributes: [NSAttributedString.Key: Any] = [.font: font]
        if tracking != 0 {
            attributes[.kern] = tracking
        }
        typesetter = CTTypesetterCreateWithAttributedString(NSAttributedString(string: text, attributes: attributes))
    }

    /// The lines at `width` (nil or infinite: only newlines break), and the
    /// widest of them. An empty text is one empty line.
    func lines(in width: CGFloat?) -> (lines: [Line], widest: CGFloat) {
        var available: CGFloat = 1_000_000
        if let width, width.isFinite {
            // A hair's allowance: a box as wide as its text must hold it,
            // and the advances are sums of fractions.
            available = max(0, width) + 0.01
        }
        if let known = broken[available] { return known }
        var lines: [Line] = []
        var widest: CGFloat = 0
        var start = 0
        let blank = CharacterSet.whitespacesAndNewlines
        while start < string.length {
            let count = max(1, CTTypesetterSuggestLineBreak(typesetter, start, Double(available)))
            let line = CTTypesetterCreateLine(typesetter, CFRange(location: start, length: count))
            let width = CGFloat(CTLineGetTypographicBounds(line, nil, nil, nil) - CTLineGetTrailingWhitespaceWidth(line))
            var end = start + count
            while end > start, let scalar = Unicode.Scalar(string.character(at: end - 1)), blank.contains(scalar) {
                end -= 1
            }
            lines.append(Line(text: string.substring(with: NSRange(location: start, length: end - start)), width: width))
            widest = max(widest, width)
            start += count
        }
        if lines.isEmpty {
            lines = [Line(text: "", width: 0)]
        }
        if broken.count > 16 {
            broken.removeAll()
        }
        broken[available] = (lines, widest)
        return (lines, widest)
    }
}

/// A short paragraph set a word at a time and wrapped as CSS wraps one:
/// each line takes every word that fits, and the lines are a line-height
/// apart. For where Text's own breaking differs from the renderer's.
struct CSSWords: View {
    let text: String
    let font: NSFont
    let color: Color

    var body: some View {
        let words = text.split(separator: " ").map(String.init)
        let attributes: [NSAttributedString.Key: Any] = [.font: font]
        GreedyLines(
            widths: words.map { ($0 as NSString).size(withAttributes: attributes).width },
            space: (" " as NSString).size(withAttributes: attributes).width,
            lineHeight: cssNormalLineHeight(font)
        ) {
            ForEach(words.indices, id: \.self) { i in
                CSSText(words[i], font, color)
                    .fixedSize()
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(text)
    }
}

/// CSSWords' line breaking: `widths` are the words' advances.
private struct GreedyLines: Layout {
    let widths: [CGFloat]
    let space: CGFloat
    let lineHeight: CGFloat

    /// Each word's line and offset in it, and the widest line.
    private func lines(in available: CGFloat?) -> (places: [(line: Int, x: CGFloat)], widest: CGFloat) {
        var places: [(line: Int, x: CGFloat)] = []
        var line = 0
        var x: CGFloat = 0
        var widest: CGFloat = 0
        for width in widths {
            // A hair's allowance: the advances are sums of fractions.
            if x > 0, let available, x + width > available + 0.01 {
                line += 1
                x = 0
            }
            places.append((line, x))
            widest = max(widest, x + width)
            x += width + space
        }
        return (places, widest)
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let (places, widest) = lines(in: proposal.width)
        return CGSize(width: widest, height: CGFloat((places.last?.line ?? 0) + 1) * lineHeight)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let (places, _) = lines(in: bounds.width)
        for (subview, place) in zip(subviews, places) {
            subview.place(at: CGPoint(x: bounds.minX + place.x, y: bounds.minY + CGFloat(place.line) * lineHeight),
                          anchor: .topLeading, proposal: .unspecified)
        }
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

/// Preview runs log where named views landed, fractions kept: the parity
/// screenshots show only the pixel a view was rounded to, and a view at
/// y 261.5 is drawn a pixel below one at 261.48.
enum ParityFrames {
    static var enabled = false
}

extension View {
    /// Logs the view's frame in the window ("frame: name x,y wxh") in a
    /// preview run; nothing otherwise.
    @ViewBuilder
    func parityFrame(_ name: @autoclosure @escaping () -> String) -> some View {
        if ParityFrames.enabled {
            background(GeometryReader { g in
                Color.clear.onAppear {
                    let f = g.frame(in: .global)
                    ShellLog.write(String(format: "frame: %@ %.4f,%.4f %.4fx%.4f", name(), f.minX, f.minY, f.width, f.height))
                }
            })
        } else {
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

/// The height SwiftUI's Text gives one line of a font. For the system
/// font it is the rounded ascent plus the descent rounded up (11.52px: 14
/// for 13.57), but no one rule was found to hold for every family, so it
/// is measured, once per font.
func textLineHeight(_ font: NSFont) -> CGFloat {
    let key = "\(font.fontName)@\(font.pointSize)"
    if let known = textLineHeights[key] { return known }
    let line = NSHostingView(rootView: Text("Hg").font(Font(font as CTFont)).fixedSize()).fittingSize.height
    textLineHeights[key] = line
    return line
}

private var textLineHeights: [String: CGFloat] = [:]

/// Blink's Mac adjustment for Times, Helvetica and Courier ("to closely
/// match the vertical metrics of their Microsoft counterparts"): 15% of
/// the rounded ascent plus descent, rounded, added to the ascent. Of the
/// renderer's stacks only the display one (Sora's fallback, Helvetica)
/// lands on such a family.
func blinkAscentAdjust(_ font: NSFont) -> CGFloat {
    guard let family = font.familyName, family == "Helvetica" || family == "Times" || family == "Courier" else { return 0 }
    return ((font.ascender.rounded() + (-font.descender).rounded()) * 0.15).rounded()
}

/// Chromium's `line-height: normal`: the font's ascent, descent and line
/// gap, each rounded, plus Blink's adjustment.
func cssNormalLineHeight(_ font: NSFont) -> CGFloat {
    font.ascender.rounded() + (-font.descender).rounded() + font.leading.rounded() + blinkAscentAdjust(font)
}

/// A unitless CSS line-height on a font size, as Blink computes it: in its
/// 1/64px layout units, the font size rounded to one, times the factor
/// (kept as a float percentage), cut to one. 12.8px at 1.4 is 17.90625px,
/// not 17.92, and 9.92px at 1.6 is 15.875, not 15.872. The hundredths add
/// up: with the products themselves, the settings pane's first switch came
/// to y 261.5 for the renderer's 261.48 and was drawn a pixel lower.
func cssLineHeight(_ size: CGFloat, _ factor: CGFloat) -> CGFloat {
    let fontSize = Float((size * 64).rounded() / 64)
    let px = fontSize * Float(factor * 100) / 100
    return CGFloat((px * 64).rounded(.towardZero)) / 64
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
