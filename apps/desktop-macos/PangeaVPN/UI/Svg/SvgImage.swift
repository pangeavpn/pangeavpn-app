import AppKit
import SwiftUI

/// A paint as the renderer's SVGs write it.
enum SvgPaint {
    case none
    case current
    case color(RGBA)
    /// var(--pill-bg) and the like: a theme token, resolved when drawn.
    case token(String)

    static func parse(_ raw: String?) -> SvgPaint? {
        guard let raw else { return nil }
        let v = raw.trimmingCharacters(in: .whitespaces)
        if v == "none" || v == "transparent" {
            return SvgPaint.none
        }
        if v == "currentColor" {
            return .current
        }
        if v.hasPrefix("var(--"), v.hasSuffix(")") {
            return .token(String(v.dropFirst(6).dropLast()))
        }
        switch v.lowercased() {
        case "white": return .color(RGBA(1, 1, 1))
        case "black": return .color(RGBA(0, 0, 0))
        case "red": return .color(RGBA(1, 0, 0))
        default: break
        }
        if let c = RGBA.parse(v) {
            return .color(c)
        }
        return .color(RGBA(0, 0, 0))
    }
}

/// One drawable leaf, with its transform already applied.
struct SvgShape {
    var path: CGPath
    var fill: SvgPaint
    var stroke: SvgPaint
    var strokeWidth: CGFloat
    var lineCap: CGLineCap
    var lineJoin: CGLineJoin
    var dash: [CGFloat]
    var opacity: Double
    var fillOpacity: Double
    var strokeOpacity: Double
    var evenOdd: Bool
}

struct SvgDrawing {
    var viewBox: CGRect
    var shapes: [SvgShape]
}

/// Parses the renderer's inline SVGs: path, circle, ellipse, rect, line,
/// polyline, polygon and g, with the presentation attributes they use
/// (fill, stroke, widths, caps, joins, opacities, dashes, transforms).
final class SvgParser: NSObject, XMLParserDelegate {
    private struct Paint {
        var fill: SvgPaint = .color(RGBA(0, 0, 0))
        var stroke: SvgPaint = .none
        var strokeWidth: CGFloat = 1
        var lineCap: CGLineCap = .butt
        var lineJoin: CGLineJoin = .miter
        var dash: [CGFloat] = []
        var opacity: Double = 1
        var fillOpacity: Double = 1
        var strokeOpacity: Double = 1
        var evenOdd = false
        var transform: CGAffineTransform = .identity
    }

    private var stack: [Paint] = []
    private var shapes: [SvgShape] = []
    private var viewBox: CGRect?

    private static var cache: [String: SvgDrawing] = [:]

    /// The drawing for an <svg> node of the tree: its own attributes plus
    /// its inner markup.
    static func drawing(attrs: [String: String], inner: String) -> SvgDrawing {
        var head = "<svg"
        for (k, v) in attrs.sorted(by: { $0.key < $1.key }) where k != "class" && !k.hasPrefix("aria-") && k != "xmlns" {
            head += " \(k)=\"\(escape(v))\""
        }
        head += ">"
        return drawing(markup: head + inner + "</svg>")
    }

    static func drawing(markup: String) -> SvgDrawing {
        if let hit = cache[markup] {
            return hit
        }
        let p = SvgParser()
        let parser = XMLParser(data: Data(markup.utf8))
        parser.delegate = p
        parser.shouldProcessNamespaces = false
        if !parser.parse() {
            ShellLog.write("svg: parse failed: \(parser.parserError?.localizedDescription ?? "?")")
        }
        let d = SvgDrawing(viewBox: p.viewBox ?? CGRect(x: 0, y: 0, width: 24, height: 24), shapes: p.shapes)
        cache[markup] = d
        return d
    }

    private static func escape(_ s: String) -> String {
        s.replacingOccurrences(of: "&", with: "&amp;")
            .replacingOccurrences(of: "\"", with: "&quot;")
            .replacingOccurrences(of: "<", with: "&lt;")
    }

    func parser(_ parser: XMLParser, didStartElement name: String, namespaceURI: String?,
                qualifiedName: String?, attributes a: [String: String] = [:]) {
        var paint = inherit(stack.last ?? Paint(), a)
        if name == "svg" && viewBox == nil {
            let n = SvgScanner.numbers(a["viewBox"] ?? "")
            if n.count == 4 {
                viewBox = CGRect(x: n[0], y: n[1], width: n[2], height: n[3])
            } else if let w = a["width"].flatMap({ Double($0) }), let h = a["height"].flatMap({ Double($0) }) {
                viewBox = CGRect(x: 0, y: 0, width: w, height: h)
            }
        }
        if let path = geometry(name, a) {
            var p = paint
            if name == "line" || name == "polyline" {
                // Open shapes are never filled... unless asked: SVG fills a
                // polyline, but a line has no interior.
                if name == "line" {
                    p.fill = SvgPaint.none
                }
            }
            var t = p.transform
            let placed = path.copy(using: &t) ?? path
            shapes.append(SvgShape(
                path: placed, fill: p.fill, stroke: p.stroke, strokeWidth: p.strokeWidth,
                lineCap: p.lineCap, lineJoin: p.lineJoin, dash: p.dash, opacity: p.opacity,
                fillOpacity: p.fillOpacity, strokeOpacity: p.strokeOpacity, evenOdd: p.evenOdd
            ))
        }
        // opacity does not inherit as such; it multiplies down the tree.
        paint.opacity = (stack.last?.opacity ?? 1) * (Double(a["opacity"] ?? "") ?? 1)
        stack.append(paint)
    }

    func parser(_ parser: XMLParser, didEndElement name: String, namespaceURI: String?, qualifiedName: String?) {
        if !stack.isEmpty {
            stack.removeLast()
        }
    }

    private func inherit(_ parent: Paint, _ a: [String: String]) -> Paint {
        var p = parent
        // style="fill:…;stroke:…" wins over the attributes.
        var attrs = a
        if let style = a["style"] {
            for decl in style.split(separator: ";") {
                let kv = decl.split(separator: ":", maxSplits: 1).map { $0.trimmingCharacters(in: .whitespaces) }
                if kv.count == 2 {
                    attrs[kv[0]] = kv[1]
                }
            }
        }
        if let f = SvgPaint.parse(attrs["fill"]) { p.fill = f }
        if let s = SvgPaint.parse(attrs["stroke"]) { p.stroke = s }
        if let w = attrs["stroke-width"].flatMap({ Double($0) }) { p.strokeWidth = CGFloat(w) }
        switch attrs["stroke-linecap"] {
        case "round": p.lineCap = .round
        case "square": p.lineCap = .square
        case "butt": p.lineCap = .butt
        default: break
        }
        switch attrs["stroke-linejoin"] {
        case "round": p.lineJoin = .round
        case "bevel": p.lineJoin = .bevel
        case "miter": p.lineJoin = .miter
        default: break
        }
        if let d = attrs["stroke-dasharray"] {
            p.dash = d == "none" ? [] : SvgScanner.numbers(d)
        }
        if let fo = attrs["fill-opacity"].flatMap({ Double($0) }) { p.fillOpacity = fo }
        if let so = attrs["stroke-opacity"].flatMap({ Double($0) }) { p.strokeOpacity = so }
        if let rule = attrs["fill-rule"] { p.evenOdd = rule == "evenodd" }
        p.opacity = parent.opacity * (Double(attrs["opacity"] ?? "") ?? 1)
        if let t = attrs["transform"] {
            p.transform = Self.transform(t).concatenating(parent.transform)
        }
        return p
    }

    private func num(_ a: [String: String], _ k: String) -> CGFloat {
        CGFloat(Double(a[k] ?? "") ?? 0)
    }

    private func geometry(_ name: String, _ a: [String: String]) -> CGPath? {
        switch name {
        case "path":
            guard let d = a["d"], !d.isEmpty else { return nil }
            return SvgPath.parse(d)
        case "circle":
            let r = num(a, "r")
            guard r > 0 else { return nil }
            return CGPath(ellipseIn: CGRect(x: num(a, "cx") - r, y: num(a, "cy") - r, width: 2 * r, height: 2 * r), transform: nil)
        case "ellipse":
            let rx = num(a, "rx")
            let ry = num(a, "ry")
            guard rx > 0, ry > 0 else { return nil }
            return CGPath(ellipseIn: CGRect(x: num(a, "cx") - rx, y: num(a, "cy") - ry, width: 2 * rx, height: 2 * ry), transform: nil)
        case "rect":
            let r = CGRect(x: num(a, "x"), y: num(a, "y"), width: num(a, "width"), height: num(a, "height"))
            guard r.width > 0, r.height > 0 else { return nil }
            var rx = a["rx"] != nil ? num(a, "rx") : num(a, "ry")
            var ry = a["ry"] != nil ? num(a, "ry") : rx
            rx = min(rx, r.width / 2)
            ry = min(ry, r.height / 2)
            return SvgPath.roundedRect(r, rx: rx, ry: ry)
        case "line":
            let p = CGMutablePath()
            p.move(to: CGPoint(x: num(a, "x1"), y: num(a, "y1")))
            p.addLine(to: CGPoint(x: num(a, "x2"), y: num(a, "y2")))
            return p
        case "polyline", "polygon":
            let n = SvgScanner.numbers(a["points"] ?? "")
            guard n.count >= 4 else { return nil }
            let p = CGMutablePath()
            p.move(to: CGPoint(x: n[0], y: n[1]))
            var i = 2
            while i + 1 < n.count {
                p.addLine(to: CGPoint(x: n[i], y: n[i + 1]))
                i += 2
            }
            if name == "polygon" {
                p.closeSubpath()
            }
            return p
        default:
            return nil
        }
    }

    /// A transform list ("translate(4 2) rotate(45 12 12)"): SVG applies the
    /// rightmost to the point first.
    static func transform(_ text: String) -> CGAffineTransform {
        var result = CGAffineTransform.identity
        var parts: [CGAffineTransform] = []
        var rest = Substring(text)
        while let open = rest.firstIndex(of: "("), let close = rest[open...].firstIndex(of: ")") {
            let name = rest[rest.startIndex..<open].trimmingCharacters(in: CharacterSet(charactersIn: " ,\t\n"))
            let args = SvgScanner.numbers(String(rest[rest.index(after: open)..<close]))
            switch name {
            case "translate":
                parts.append(CGAffineTransform(translationX: args.first ?? 0, y: args.count > 1 ? args[1] : 0))
            case "scale":
                let sx = args.first ?? 1
                parts.append(CGAffineTransform(scaleX: sx, y: args.count > 1 ? args[1] : sx))
            case "rotate":
                let angle = (args.first ?? 0) * .pi / 180
                if args.count >= 3 {
                    let t = CGAffineTransform(translationX: args[1], y: args[2])
                        .rotated(by: angle)
                        .translatedBy(x: -args[1], y: -args[2])
                    parts.append(t)
                } else {
                    parts.append(CGAffineTransform(rotationAngle: angle))
                }
            case "matrix":
                if args.count == 6 {
                    parts.append(CGAffineTransform(a: args[0], b: args[1], c: args[2], d: args[3], tx: args[4], ty: args[5]))
                }
            default:
                break
            }
            rest = rest[rest.index(after: close)...]
        }
        for t in parts.reversed() {
            result = result.concatenating(t)
        }
        return result
    }
}

/// Draws an SVG drawing scaled into its frame (preserveAspectRatio
/// xMidYMid meet). currentColor is `color`; var(--token) comes from the look.
struct SvgView: View {
    let drawing: SvgDrawing
    var color: Color = .primary
    @Environment(\.look) private var look

    init(_ drawing: SvgDrawing, color: Color = .primary) {
        self.drawing = drawing
        self.color = color
    }

    /// An <svg> node of the presenter's tree.
    init?(node: UiNode?, color: Color = .primary) {
        guard let node, let inner = node.svg else { return nil }
        drawing = SvgParser.drawing(attrs: node.attrs, inner: inner)
        self.color = color
    }

    var body: some View {
        Canvas { ctx, size in
            let vb = drawing.viewBox
            guard vb.width > 0, vb.height > 0 else { return }
            let scale = min(size.width / vb.width, size.height / vb.height)
            ctx.translateBy(x: (size.width - vb.width * scale) / 2, y: (size.height - vb.height * scale) / 2)
            ctx.scaleBy(x: scale, y: scale)
            ctx.translateBy(x: -vb.minX, y: -vb.minY)
            for s in drawing.shapes {
                let path = Path(s.path)
                if let fill = resolve(s.fill) {
                    var c = ctx
                    c.opacity = s.opacity * s.fillOpacity
                    c.fill(path, with: .color(fill), style: FillStyle(eoFill: s.evenOdd))
                }
                if let stroke = resolve(s.stroke), s.strokeWidth > 0 {
                    var c = ctx
                    c.opacity = s.opacity * s.strokeOpacity
                    c.stroke(path, with: .color(stroke), style: StrokeStyle(
                        lineWidth: s.strokeWidth, lineCap: s.lineCap, lineJoin: s.lineJoin, miterLimit: 4, dash: s.dash
                    ))
                }
            }
        }
    }

    private func resolve(_ p: SvgPaint) -> Color? {
        switch p {
        case .none: return nil
        case .current: return color
        case .color(let c): return c.color
        case .token(let name): return Self.token(name, look)?.color ?? color
        }
    }

    static func token(_ name: String, _ look: Look) -> RGBA? {
        let p = look.p
        switch name {
        case "pill-bg": return p.pillBg
        case "bg-base": return p.bgBase
        case "bg-surface": return p.bgSurface
        case "bg-elevated": return p.bgElevated
        case "border": return p.border
        case "border-subtle": return p.borderSubtle
        case "text-primary": return p.textPrimary
        case "text-secondary": return p.textSecondary
        case "text-muted": return p.textMuted
        case "success": return p.success
        case "warning": return p.warning
        case "danger": return p.danger
        case "accent": return look.accent
        default: return nil
        }
    }
}
