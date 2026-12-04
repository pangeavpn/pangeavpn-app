import CoreGraphics
import Foundation

/// SVG path data ("M 10 20 C …") as a CGPath: every command, absolute and
/// relative (M L H V C S Q T A Z), implicit repeats, packed numbers
/// ("1.5.5", "-1-2") and packed arc flags ("011").
enum SvgPath {
    static func parse(_ d: String) -> CGPath {
        var s = SvgScanner(Array(d.utf8))
        let path = CGMutablePath()
        var cur = CGPoint.zero
        var start = CGPoint.zero
        var lastControl: CGPoint?
        var lastCommand: UInt8 = 0
        var command: UInt8 = 0

        while true {
            s.skipSeparators()
            guard let c = s.peek() else { break }
            if SvgScanner.isCommand(c) {
                command = c
                s.advance()
            } else if command == 0 {
                break
            }
            let rel = command >= 97 // lower case
            let upper = rel ? command - 32 : command
            switch upper {
            case 77: // M
                guard let x = s.number(), let y = s.number() else { return path }
                cur = rel ? CGPoint(x: cur.x + x, y: cur.y + y) : CGPoint(x: x, y: y)
                path.move(to: cur)
                start = cur
                // Pairs after a moveto are linetos.
                command = rel ? 108 : 76
                lastControl = nil
            case 76: // L
                guard let x = s.number(), let y = s.number() else { return path }
                cur = rel ? CGPoint(x: cur.x + x, y: cur.y + y) : CGPoint(x: x, y: y)
                addLine(path, cur)
                lastControl = nil
            case 72: // H
                guard let x = s.number() else { return path }
                cur = CGPoint(x: rel ? cur.x + x : x, y: cur.y)
                addLine(path, cur)
                lastControl = nil
            case 86: // V
                guard let y = s.number() else { return path }
                cur = CGPoint(x: cur.x, y: rel ? cur.y + y : y)
                addLine(path, cur)
                lastControl = nil
            case 67: // C
                guard let x1 = s.number(), let y1 = s.number(), let x2 = s.number(), let y2 = s.number(),
                      let x = s.number(), let y = s.number() else { return path }
                let o = rel ? cur : .zero
                let c1 = CGPoint(x: o.x + x1, y: o.y + y1)
                let c2 = CGPoint(x: o.x + x2, y: o.y + y2)
                let end = CGPoint(x: o.x + x, y: o.y + y)
                ensureStart(path, cur)
                path.addCurve(to: end, control1: c1, control2: c2)
                lastControl = c2
                cur = end
            case 83: // S
                guard let x2 = s.number(), let y2 = s.number(), let x = s.number(), let y = s.number() else { return path }
                let o = rel ? cur : .zero
                let c1: CGPoint
                if let lc = lastControl, lastCommand == 67 || lastCommand == 83 {
                    c1 = CGPoint(x: 2 * cur.x - lc.x, y: 2 * cur.y - lc.y)
                } else {
                    c1 = cur
                }
                let c2 = CGPoint(x: o.x + x2, y: o.y + y2)
                let end = CGPoint(x: o.x + x, y: o.y + y)
                ensureStart(path, cur)
                path.addCurve(to: end, control1: c1, control2: c2)
                lastControl = c2
                cur = end
            case 81: // Q
                guard let x1 = s.number(), let y1 = s.number(), let x = s.number(), let y = s.number() else { return path }
                let o = rel ? cur : .zero
                let c = CGPoint(x: o.x + x1, y: o.y + y1)
                let end = CGPoint(x: o.x + x, y: o.y + y)
                ensureStart(path, cur)
                path.addQuadCurve(to: end, control: c)
                lastControl = c
                cur = end
            case 84: // T
                guard let x = s.number(), let y = s.number() else { return path }
                let o = rel ? cur : .zero
                let c: CGPoint
                if let lc = lastControl, lastCommand == 81 || lastCommand == 84 {
                    c = CGPoint(x: 2 * cur.x - lc.x, y: 2 * cur.y - lc.y)
                } else {
                    c = cur
                }
                let end = CGPoint(x: o.x + x, y: o.y + y)
                ensureStart(path, cur)
                path.addQuadCurve(to: end, control: c)
                lastControl = c
                cur = end
            case 65: // A
                guard let rx = s.number(), let ry = s.number(), let rot = s.number(),
                      let large = s.flag(), let sweep = s.flag(),
                      let x = s.number(), let y = s.number() else { return path }
                let end = rel ? CGPoint(x: cur.x + x, y: cur.y + y) : CGPoint(x: x, y: y)
                ensureStart(path, cur)
                addArc(path, from: cur, to: end, rx: rx, ry: ry, rotation: rot, large: large, sweep: sweep)
                cur = end
                lastControl = nil
            case 90: // Z
                path.closeSubpath()
                cur = start
                lastControl = nil
                // Z takes no numbers: anything but a command after it ends the data.
                command = 0
            default:
                return path
            }
            lastCommand = upper
        }
        return path
    }

    private static func addLine(_ path: CGMutablePath, _ p: CGPoint) {
        if path.isEmpty {
            path.move(to: p)
        } else {
            path.addLine(to: p)
        }
    }

    private static func ensureStart(_ path: CGMutablePath, _ p: CGPoint) {
        if path.isEmpty {
            path.move(to: p)
        }
    }

    /// SVG's endpoint arc (F.6.5) as a unit-circle arc under a transform.
    private static func addArc(_ path: CGMutablePath, from p0: CGPoint, to p1: CGPoint,
                               rx rxIn: CGFloat, ry ryIn: CGFloat, rotation: CGFloat, large: Bool, sweep: Bool) {
        var rx = abs(rxIn)
        var ry = abs(ryIn)
        if rx == 0 || ry == 0 || (p0.x == p1.x && p0.y == p1.y) {
            path.addLine(to: p1)
            return
        }
        let phi = rotation * .pi / 180
        let cosP = cos(phi)
        let sinP = sin(phi)
        let dx = (p0.x - p1.x) / 2
        let dy = (p0.y - p1.y) / 2
        let x1p = cosP * dx + sinP * dy
        let y1p = -sinP * dx + cosP * dy
        let lambda = (x1p * x1p) / (rx * rx) + (y1p * y1p) / (ry * ry)
        if lambda > 1 {
            let k = sqrt(lambda)
            rx *= k
            ry *= k
        }
        let num = rx * rx * ry * ry - rx * rx * y1p * y1p - ry * ry * x1p * x1p
        let den = rx * rx * y1p * y1p + ry * ry * x1p * x1p
        var coef = den == 0 ? 0 : sqrt(max(0, num / den))
        if large == sweep {
            coef = -coef
        }
        let cxp = coef * (rx * y1p / ry)
        let cyp = coef * -(ry * x1p / rx)
        let cx = cosP * cxp - sinP * cyp + (p0.x + p1.x) / 2
        let cy = sinP * cxp + cosP * cyp + (p0.y + p1.y) / 2
        func angle(_ ux: CGFloat, _ uy: CGFloat, _ vx: CGFloat, _ vy: CGFloat) -> CGFloat {
            let a = atan2(ux * vy - uy * vx, ux * vx + uy * vy)
            return a
        }
        let theta1 = angle(1, 0, (x1p - cxp) / rx, (y1p - cyp) / ry)
        var delta = angle((x1p - cxp) / rx, (y1p - cyp) / ry, (-x1p - cxp) / rx, (-y1p - cyp) / ry)
        if !sweep && delta > 0 {
            delta -= 2 * .pi
        } else if sweep && delta < 0 {
            delta += 2 * .pi
        }
        var t = CGAffineTransform(translationX: cx, y: cy)
        t = t.rotated(by: phi)
        t = t.scaledBy(x: rx, y: ry)
        path.addRelativeArc(center: .zero, radius: 1, startAngle: theta1, delta: delta, transform: t)
    }

    /// A rounded rectangle as SVG's <rect rx ry> draws it.
    static func roundedRect(_ r: CGRect, rx: CGFloat, ry: CGFloat) -> CGPath {
        let cw = min(rx, r.width / 2)
        let ch = min(ry, r.height / 2)
        if cw <= 0 || ch <= 0 {
            return CGPath(rect: r, transform: nil)
        }
        return CGPath(roundedRect: r, cornerWidth: cw, cornerHeight: ch, transform: nil)
    }
}

/// A byte scanner for path data and number lists.
struct SvgScanner {
    private let b: [UInt8]
    private var i = 0

    init(_ bytes: [UInt8]) {
        b = bytes
    }

    func peek() -> UInt8? { i < b.count ? b[i] : nil }

    mutating func advance() { i += 1 }

    static func isCommand(_ c: UInt8) -> Bool {
        switch c {
        case 77, 109, 76, 108, 72, 104, 86, 118, 67, 99, 83, 115, 81, 113, 84, 116, 65, 97, 90, 122:
            return true
        default:
            return false
        }
    }

    mutating func skipSeparators() {
        while i < b.count, b[i] == 32 || b[i] == 9 || b[i] == 10 || b[i] == 13 || b[i] == 44 {
            i += 1
        }
    }

    /// One arc flag: a single 0 or 1, which may run into the next number.
    mutating func flag() -> Bool? {
        skipSeparators()
        guard i < b.count else { return nil }
        if b[i] == 48 {
            i += 1
            return false
        }
        if b[i] == 49 {
            i += 1
            return true
        }
        return nil
    }

    mutating func number() -> CGFloat? {
        skipSeparators()
        let startIndex = i
        if i < b.count, b[i] == 43 || b[i] == 45 {
            i += 1
        }
        var digits = false
        var dot = false
        while i < b.count {
            let c = b[i]
            if c >= 48 && c <= 57 {
                digits = true
                i += 1
            } else if c == 46 && !dot {
                dot = true
                i += 1
            } else {
                break
            }
        }
        if i < b.count, digits, b[i] == 101 || b[i] == 69 {
            var j = i + 1
            if j < b.count, b[j] == 43 || b[j] == 45 {
                j += 1
            }
            if j < b.count, b[j] >= 48 && b[j] <= 57 {
                i = j
                while i < b.count, b[i] >= 48 && b[i] <= 57 {
                    i += 1
                }
            }
        }
        guard digits else {
            i = startIndex
            return nil
        }
        let text = String(decoding: b[startIndex..<i], as: UTF8.self)
        guard let v = Double(text) else { return nil }
        return CGFloat(v)
    }

    /// Every number in a list ("0 0 24 24", "2,10", "1 2.5").
    static func numbers(_ text: String) -> [CGFloat] {
        var s = SvgScanner(Array(text.utf8))
        var out: [CGFloat] = []
        while let n = s.number() {
            out.append(n)
        }
        return out
    }
}
