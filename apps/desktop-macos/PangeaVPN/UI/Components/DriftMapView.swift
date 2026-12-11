import SwiftUI

/// The map's geometry from the core's view.driftMap, the same coastline
/// buildDriftMap() drew in the renderer. Loaded once at startup.
struct DriftMapData {
    struct Plate {
        let outline: CGPath
        let ridge: CGPath?
        let stipple: [CGPoint]
        let dx: CGFloat
        let dy: CGFloat
        let dr: Double
        /// transform-box: fill-box; transform-origin: center.
        let center: CGPoint
    }

    var viewBox: CGFloat = 800
    var circles: [CGRect] = []
    var ellipses: [CGRect] = []
    var lines: [(CGPoint, CGPoint)] = []
    var orbit = CGRect.zero
    var plates: [Plate] = []
    var roseLines: [(CGPoint, CGPoint)] = []
    var roseCircle = CGRect.zero
    var roseDot = CGRect.zero
    var graticuleStroke: CGFloat = 0.75
    var graticuleOpacity: Double = 0.16
    var orbitStroke: CGFloat = 0.75
    var orbitDash: [CGFloat] = [2, 10]
    var orbitOpacity: Double = 0.14
    var orbitPeriod: Double = 90
    var fragStroke: CGFloat = 2
    var fragFillOpacity: Double = 0.05
    var ridgeStroke: CGFloat = 1
    var ridgeOpacity: Double = 0.4
    var stippleRadius: CGFloat = 1.6
    var stippleOpacity: Double = 0.3
    var roseStroke: CGFloat = 0.9
    var roseOpacity: Double = 0.5

    static private(set) var shared = DriftMapData()

    static func load(_ core: PangeaCore) {
        guard let m = JSON.object(try? core.call("view.driftMap")) else {
            ShellLog.write("ui: view.driftMap returned nothing")
            return
        }
        shared = DriftMapData(json: m)
    }

    init() {}

    init(json m: [String: Any]) {
        func d(_ o: [String: Any]?, _ k: String) -> CGFloat { CGFloat(JSON.double(o?[k]) ?? 0) }
        func circle(_ o: [String: Any]?) -> CGRect {
            let r = d(o, "r")
            return CGRect(x: d(o, "cx") - r, y: d(o, "cy") - r, width: 2 * r, height: 2 * r)
        }
        func line(_ o: [String: Any]?) -> (CGPoint, CGPoint) {
            (CGPoint(x: d(o, "x1"), y: d(o, "y1")), CGPoint(x: d(o, "x2"), y: d(o, "y2")))
        }
        viewBox = CGFloat(JSON.double(m["viewBox"]) ?? 800)
        circles = JSON.array(m["graticuleCircles"]).map { circle($0 as? [String: Any]) }
        ellipses = JSON.array(m["graticuleEllipses"]).map { e in
            let o = e as? [String: Any]
            let rx = d(o, "rx")
            let ry = d(o, "ry")
            return CGRect(x: d(o, "cx") - rx, y: d(o, "cy") - ry, width: 2 * rx, height: 2 * ry)
        }
        lines = JSON.array(m["graticuleLines"]).map { line($0 as? [String: Any]) }
        orbit = circle(JSON.object(m["orbit"]))
        roseLines = JSON.array(m["roseLines"]).map { line($0 as? [String: Any]) }
        roseCircle = circle(JSON.object(m["roseCircle"]))
        roseDot = circle(JSON.object(m["roseDot"]))
        let s = JSON.object(m["style"])
        graticuleStroke = d(s, "graticuleStroke")
        graticuleOpacity = Double(d(s, "graticuleOpacity"))
        orbitStroke = d(s, "orbitStroke")
        orbitDash = JSON.array(s?["orbitDash"]).compactMap { JSON.double($0).map { CGFloat($0) } }
        orbitOpacity = Double(d(s, "orbitOpacity"))
        orbitPeriod = Double(d(s, "orbitPeriodMs")) / 1000
        fragStroke = d(s, "fragStroke")
        fragFillOpacity = Double(d(s, "fragFillOpacity"))
        ridgeStroke = d(s, "ridgeStroke")
        ridgeOpacity = Double(d(s, "ridgeOpacity"))
        stippleRadius = d(s, "stippleRadius")
        stippleOpacity = Double(d(s, "stippleOpacity"))
        roseStroke = d(s, "roseStroke")
        roseOpacity = Double(d(s, "roseOpacity"))
        let radius = stippleRadius
        plates = JSON.array(m["fragments"]).compactMap { raw -> Plate? in
            guard let f = raw as? [String: Any], let dText = JSON.string(f["d"]) else { return nil }
            let outline = SvgPath.parse(dText)
            var bounds = outline.boundingBoxOfPath
            var ridge: CGPath?
            if let r = JSON.string(f["ridge"]), !r.isEmpty {
                let rp = SvgPath.parse(r)
                ridge = rp
                bounds = bounds.union(rp.boundingBoxOfPath)
            }
            var dots: [CGPoint] = []
            for p in JSON.array(f["stipple"]) {
                let xy = JSON.array(p)
                if xy.count == 2, let x = JSON.double(xy[0]), let y = JSON.double(xy[1]) {
                    let c = CGPoint(x: x, y: y)
                    dots.append(c)
                    bounds = bounds.union(CGRect(x: c.x - radius, y: c.y - radius, width: 2 * radius, height: 2 * radius))
                }
            }
            let drift = JSON.object(f["drift"])
            return Plate(
                outline: outline, ridge: ridge, stipple: dots,
                dx: d(drift, "dx"), dy: d(drift, "dy"), dr: Double(d(drift, "dr")),
                center: CGPoint(x: bounds.midX, y: bounds.midY)
            )
        }
    }
}

/// CSS cubic-bezier timing functions.
struct CubicBezier {
    let x1: Double
    let y1: Double
    let x2: Double
    let y2: Double

    static let ease = CubicBezier(x1: 0.25, y1: 0.1, x2: 0.25, y2: 1)
    /// .drift-frag's transition.
    static let drift = CubicBezier(x1: 0.32, y1: 0.72, x2: 0, y2: 1)
    /// login-drift.
    static let loginDrift = CubicBezier(x1: 0.45, y1: 0, x2: 0.55, y2: 1)

    private func sample(_ t: Double, _ a: Double, _ b: Double) -> Double {
        let u = 1 - t
        return 3 * u * u * t * a + 3 * u * t * t * b + t * t * t
    }

    func callAsFunction(_ progress: Double) -> Double {
        let p = min(max(progress, 0), 1)
        if p == 0 || p == 1 {
            return p
        }
        var lo = 0.0
        var hi = 1.0
        var t = p
        for _ in 0..<48 {
            t = (lo + hi) / 2
            if sample(t, x1, x2) < p {
                lo = t
            } else {
                hi = t
            }
        }
        return sample(t, y1, y2)
    }
}

/// What the map looks like for a state: plate spread, ink and opacity.
struct DriftLook: Equatable {
    var spread: Double
    var ink: RGBA
    var opacity: Double
}

/// The continental-drift map (driftMap.ts and the .drift-* rules). Plate
/// position and colour follow the connection state with the CSS
/// transitions' timings; the dashed orbit turns once every 90s. The login
/// map breathes between 0.55 and 0.08 of each drift, in the accent.
struct DriftMapView: View {
    let state: String
    var offline = false
    var login = false

    @Environment(\.look) private var look
    @State private var from: DriftLook?
    @State private var to: DriftLook?
    @State private var started = Date.distantPast
    /// A state transition is running: draw every frame. Otherwise the orbit
    /// and the sign-in drift move under a pixel in a tenth of a second, and
    /// drawing them at the display's rate kept an idle window at a tenth of
    /// a core.
    @State private var moving = false

    private var target: DriftLook {
        let p = look.p
        if login {
            return DriftLook(spread: 0, ink: look.accent, opacity: 1)
        }
        let spread: Double
        switch state {
        case "CONNECTED": spread = 0
        case "CONNECTING": spread = 0.12
        case "DISCONNECTED", "DISCONNECTING", "ERROR", "KILL_SWITCH": spread = 1
        default: spread = 0
        }
        if offline {
            return DriftLook(spread: spread, ink: p.warning, opacity: 0.55)
        }
        switch state {
        case "DISCONNECTED", "DISCONNECTING": return DriftLook(spread: spread, ink: p.textMuted, opacity: 0.5)
        case "CONNECTING": return DriftLook(spread: spread, ink: look.accent, opacity: 0.85)
        case "CONNECTED": return DriftLook(spread: spread, ink: p.success, opacity: 1)
        case "ERROR": return DriftLook(spread: spread, ink: p.danger, opacity: 0.55)
        case "KILL_SWITCH": return DriftLook(spread: spread, ink: p.warning, opacity: 0.55)
        default: return DriftLook(spread: spread, ink: look.accent, opacity: 1)
        }
    }

    var body: some View {
        TimelineView(.animation(minimumInterval: moving ? nil : 0.1)) { timeline in
            let now = timeline.date
            let current = lookAt(now)
            Canvas { ctx, size in
                draw(&ctx, size: size, look: current, now: now)
            }
            .opacity(current.opacity)
        }
        .allowsHitTesting(false)
        .accessibilityHidden(true)
        .onChange(of: target) { old, next in
            let now = Date()
            // Mid-flight, start from where the map is; else from the old look.
            from = to == nil ? old : lookAt(now)
            to = next
            started = now
            moving = true
            // The slower of the two transitions takes 1.4s.
            DispatchQueue.main.asyncAfter(deadline: .now() + 1.5) {
                if started == now {
                    moving = false
                }
            }
        }
    }

    private func lookAt(_ now: Date) -> DriftLook {
        let end = to ?? target
        guard let start = from else { return end }
        let elapsed = now.timeIntervalSince(started)
        let slow = CubicBezier.drift(elapsed / 1.4)
        let fast = CubicBezier.ease(elapsed / 0.7)
        func mix(_ a: Double, _ b: Double, _ t: Double) -> Double { a + (b - a) * t }
        return DriftLook(
            spread: mix(start.spread, end.spread, slow),
            ink: RGBA(mix(start.ink.r, end.ink.r, fast), mix(start.ink.g, end.ink.g, fast),
                      mix(start.ink.b, end.ink.b, fast), mix(start.ink.a, end.ink.a, fast)),
            opacity: mix(start.opacity, end.opacity, fast)
        )
    }

    /// login-drift: 9s each way, alternate, from 0.55 to 0.08 of the drift.
    private func loginSpread(_ now: Date) -> Double {
        let t = now.timeIntervalSinceReferenceDate.truncatingRemainder(dividingBy: 18)
        let forward = t < 9
        let progress = CubicBezier.loginDrift(forward ? t / 9 : (18 - t) / 9)
        return 0.55 + (0.08 - 0.55) * progress
    }

    private func draw(_ ctx: inout GraphicsContext, size: CGSize, look current: DriftLook, now: Date) {
        let m = DriftMapData.shared
        let unit = min(size.width, size.height) / m.viewBox
        ctx.scaleBy(x: unit, y: unit)
        let ink = current.ink.color

        // Graticule.
        var grat = ctx
        grat.opacity = m.graticuleOpacity
        let hair = StrokeStyle(lineWidth: m.graticuleStroke, lineCap: .round)
        for c in m.circles {
            grat.stroke(Path(ellipseIn: c), with: .color(ink), style: hair)
        }
        for e in m.ellipses {
            grat.stroke(Path(ellipseIn: e), with: .color(ink), style: hair)
        }
        for (a, b) in m.lines {
            var p = Path()
            p.move(to: a)
            p.addLine(to: b)
            grat.stroke(p, with: .color(ink), style: hair)
        }

        // The dashed orbit, turning about its own centre.
        var orbit = ctx
        orbit.opacity = m.orbitOpacity
        let angle = (now.timeIntervalSinceReferenceDate.truncatingRemainder(dividingBy: m.orbitPeriod) / m.orbitPeriod) * 360
        orbit.translateBy(x: m.orbit.midX, y: m.orbit.midY)
        orbit.rotate(by: .degrees(angle))
        orbit.translateBy(x: -m.orbit.midX, y: -m.orbit.midY)
        orbit.stroke(Path(ellipseIn: m.orbit), with: .color(ink),
                     style: StrokeStyle(lineWidth: m.orbitStroke, lineCap: .round, dash: m.orbitDash))

        let spread = login ? loginSpread(now) : current.spread
        for plate in m.plates {
            var g = ctx
            g.translateBy(x: plate.dx * spread, y: plate.dy * spread)
            g.translateBy(x: plate.center.x, y: plate.center.y)
            g.rotate(by: .degrees(plate.dr * spread))
            g.translateBy(x: -plate.center.x, y: -plate.center.y)
            let outline = Path(plate.outline)
            var fill = g
            fill.opacity = m.fragFillOpacity
            fill.fill(outline, with: .color(ink))
            g.stroke(outline, with: .color(ink), style: StrokeStyle(lineWidth: m.fragStroke, lineCap: .round, lineJoin: .round))
            if let ridge = plate.ridge {
                var r = g
                r.opacity = m.ridgeOpacity
                r.stroke(Path(ridge), with: .color(ink), style: StrokeStyle(lineWidth: m.ridgeStroke, lineCap: .round))
            }
            var dots = g
            dots.opacity = m.stippleOpacity
            let rr = m.stippleRadius
            for c in plate.stipple {
                dots.fill(Path(ellipseIn: CGRect(x: c.x - rr, y: c.y - rr, width: 2 * rr, height: 2 * rr)), with: .color(ink))
            }
        }

        // Compass rose.
        var rose = ctx
        rose.opacity = m.roseOpacity
        let roseStyle = StrokeStyle(lineWidth: m.roseStroke, lineCap: .round)
        for (a, b) in m.roseLines {
            var p = Path()
            p.move(to: a)
            p.addLine(to: b)
            rose.stroke(p, with: .color(ink), style: roseStyle)
        }
        rose.stroke(Path(ellipseIn: m.roseCircle), with: .color(ink), style: roseStyle)
        rose.fill(Path(ellipseIn: m.roseDot), with: .color(ink))
    }
}
