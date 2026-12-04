import AppKit
import SwiftUI

/// An sRGB colour with alpha, the unit every token is written in.
struct RGBA: Equatable {
    var r: Double
    var g: Double
    var b: Double
    var a: Double = 1

    init(_ r: Double, _ g: Double, _ b: Double, _ a: Double = 1) {
        self.r = r
        self.g = g
        self.b = b
        self.a = a
    }

    /// 0xRRGGBB.
    init(hex: UInt32, alpha: Double = 1) {
        r = Double((hex >> 16) & 0xFF) / 255
        g = Double((hex >> 8) & 0xFF) / 255
        b = Double(hex & 0xFF) / 255
        a = alpha
    }

    /// 0-255 channels, as CSS rgb() writes them.
    static func bytes(_ r: Double, _ g: Double, _ b: Double, _ a: Double = 1) -> RGBA {
        RGBA(r / 255, g / 255, b / 255, a)
    }

    func alpha(_ a: Double) -> RGBA { RGBA(r, g, b, a) }

    var color: Color { Color(.sRGB, red: r, green: g, blue: b, opacity: a) }

    var nsColor: NSColor { NSColor(srgbRed: r, green: g, blue: b, alpha: a) }

    var cgColor: CGColor { CGColor(srgbRed: r, green: g, blue: b, alpha: a) }

    /// CSS colour parsing for what the tree carries: #rgb, #rrggbb,
    /// rgb(r g b), rgb(r, g, b), rgba(...), and "r g b" (--accent-rgb).
    static func parse(_ raw: String) -> RGBA? {
        let s = raw.trimmingCharacters(in: .whitespaces)
        if s.hasPrefix("#") {
            var hex = String(s.dropFirst())
            if hex.count == 3 {
                hex = hex.map { "\($0)\($0)" }.joined()
            }
            guard hex.count == 6, let v = UInt32(hex, radix: 16) else { return nil }
            return RGBA(hex: v)
        }
        var body = s
        if let open = s.firstIndex(of: "("), s.hasSuffix(")") {
            body = String(s[s.index(after: open)..<s.index(before: s.endIndex)])
        }
        let parts = body
            .replacingOccurrences(of: ",", with: " ")
            .replacingOccurrences(of: "/", with: " ")
            .split(separator: " ")
            .compactMap { Double($0) }
        if parts.count == 3 {
            return .bytes(parts[0], parts[1], parts[2])
        }
        if parts.count == 4 {
            return .bytes(parts[0], parts[1], parts[2], parts[3])
        }
        return nil
    }

    /// Source-over compositing of self on top of `below`.
    func over(_ below: RGBA) -> RGBA {
        let outA = a + below.a * (1 - a)
        if outA <= 0 {
            return RGBA(0, 0, 0, 0)
        }
        func ch(_ top: Double, _ bottom: Double) -> Double {
            (top * a + bottom * below.a * (1 - a)) / outA
        }
        return RGBA(ch(r, below.r), ch(g, below.g), ch(b, below.b), outA)
    }

    /// color-mix(in srgb, self p, other).
    func mix(_ other: RGBA, _ p: Double) -> RGBA {
        RGBA(r * p + other.r * (1 - p), g * p + other.g * (1 - p), b * p + other.b * (1 - p), a * p + other.a * (1 - p))
    }
}

/// The design tokens of apps/desktop/src/renderer/styles.css (:root and
/// body[data-theme="light"]), one field per CSS variable.
struct Palette {
    let bgBase: RGBA
    let bgSurface: RGBA
    let bgElevated: RGBA
    let border: RGBA
    let borderSubtle: RGBA
    let textPrimary: RGBA
    let textSecondary: RGBA
    let textMuted: RGBA
    let success: RGBA
    let successGlow: RGBA
    let warning: RGBA
    let warningGlow: RGBA
    let danger: RGBA
    let dangerHover: RGBA
    let fieldBg: RGBA
    let fieldBorder: RGBA
    let pillBg: RGBA
    let pillText: RGBA
    let pillDotOff: RGBA
    let pillDotOn: RGBA
    let logsBg: RGBA
    let logsText: RGBA
    let btnGhostBg: RGBA
    let btnGhostText: RGBA
    let btnGhostHover: RGBA
    let spinnerTrack: RGBA
    let spinnerActive: RGBA
    /// .region-flag's 1px ring: rgba(255,255,255,.1) dark, rgba(0,0,0,.12) light.
    let flagRing: RGBA
    /// --card-shadow's two layers (y, blur, colour).
    let cardShadow: [(y: Double, blur: Double, color: RGBA)]
    let isLight: Bool

    static let dark = Palette(
        bgBase: RGBA(hex: 0x141312),
        bgSurface: RGBA(hex: 0x1E1C1C),
        bgElevated: RGBA(hex: 0x272424),
        border: RGBA(hex: 0x332F2F),
        borderSubtle: RGBA(hex: 0x272424),
        textPrimary: RGBA(hex: 0xFBF9F2),
        textSecondary: RGBA(hex: 0xAEA299),
        textMuted: RGBA(hex: 0x84847C),
        success: RGBA(hex: 0x10B981),
        successGlow: RGBA.bytes(16, 185, 129, 0.15),
        warning: RGBA(hex: 0xF59E0B),
        warningGlow: RGBA.bytes(245, 158, 11, 0.15),
        danger: RGBA(hex: 0xF43F5E),
        dangerHover: RGBA(hex: 0xE11D48),
        fieldBg: RGBA(hex: 0x181616),
        fieldBorder: RGBA(hex: 0x332F2F),
        pillBg: RGBA(hex: 0x272424),
        pillText: RGBA(hex: 0xAEA299),
        pillDotOff: RGBA(hex: 0x5A5654),
        pillDotOn: RGBA(hex: 0x10B981),
        logsBg: RGBA(hex: 0x100F0E),
        logsText: RGBA(hex: 0xCCC8C0),
        btnGhostBg: RGBA(hex: 0x272424),
        btnGhostText: RGBA(hex: 0xFBF9F2),
        btnGhostHover: RGBA(hex: 0x332F2F),
        spinnerTrack: RGBA.bytes(251, 249, 242, 0.12),
        spinnerActive: RGBA(hex: 0xAEA299),
        flagRing: RGBA(1, 1, 1, 0.1),
        cardShadow: [(1, 3, RGBA(0, 0, 0, 0.12)), (8, 32, RGBA(0, 0, 0, 0.24))],
        isLight: false
    )

    static let light = Palette(
        bgBase: RGBA(hex: 0xFBF9F2),
        bgSurface: RGBA(hex: 0xFFFFFF),
        bgElevated: RGBA(hex: 0xFFFFFF),
        border: RGBA(hex: 0xDDD8CF),
        borderSubtle: RGBA(hex: 0xEEE9E0),
        textPrimary: RGBA(hex: 0x1E1C1C),
        textSecondary: RGBA(hex: 0x5F5B53),
        textMuted: RGBA(hex: 0x6D685F),
        success: RGBA(hex: 0x10B981),
        successGlow: RGBA.bytes(16, 185, 129, 0.08),
        warning: RGBA(hex: 0xF59E0B),
        warningGlow: RGBA.bytes(245, 158, 11, 0.08),
        danger: RGBA(hex: 0xF43F5E),
        dangerHover: RGBA(hex: 0xE11D48),
        fieldBg: RGBA(hex: 0xFBF9F2),
        fieldBorder: RGBA(hex: 0xDDD8CF),
        pillBg: RGBA(hex: 0xF0ECE4),
        pillText: RGBA(hex: 0x84847C),
        pillDotOff: RGBA(hex: 0xCCC8C0),
        pillDotOn: RGBA(hex: 0x10B981),
        logsBg: RGBA(hex: 0x1E1C1C),
        logsText: RGBA(hex: 0xDDD8CF),
        btnGhostBg: RGBA(hex: 0xF0ECE4),
        btnGhostText: RGBA(hex: 0x1E1C1C),
        btnGhostHover: RGBA(hex: 0xDDD8CF),
        spinnerTrack: RGBA.bytes(30, 28, 28, 0.12),
        spinnerActive: RGBA(hex: 0x84847C),
        flagRing: RGBA(0, 0, 0, 0.12),
        cardShadow: [(1, 3, RGBA(0, 0, 0, 0.04)), (8, 32, RGBA.bytes(26, 26, 26, 0.06))],
        isLight: true
    )
}

/// The look the tree asks for: theme from body[data-theme], accent from
/// <html>'s --accent-rgb / --accent-hover (applyAccent in index.ts), and
/// direction from <html dir>. Views read it from the environment.
struct Look: Equatable {
    var light: Bool = false
    var accent: RGBA = RGBA.bytes(195, 86, 43)
    var accentHover: RGBA = RGBA(hex: 0xA84A25)
    var rtl: Bool = false
    var regionStyle: String = "tiles"

    var p: Palette { light ? .light : .dark }

    /// --accent-glow: rgb(var(--accent-rgb) / 0.15), 0.10 on cream.
    var accentGlow: RGBA { accent.alpha(light ? 0.10 : 0.15) }
    var accentSelection: RGBA { accent.alpha(0.4) }
    /// --accent-text.
    var accentText: RGBA { RGBA(hex: 0xFBF9F2) }

    static func == (a: Look, b: Look) -> Bool {
        a.light == b.light && a.accent == b.accent && a.accentHover == b.accentHover && a.rtl == b.rtl && a.regionStyle == b.regionStyle
    }

    /// Reads <html> and <body> as index.ts left them.
    static func from(_ doc: UiDocument) -> Look {
        var look = Look()
        let html = doc.html
        let body = doc.body
        let theme = body?.attr("data-theme") ?? html?.attr("data-theme") ?? "dark"
        look.light = theme == "light"
        if let rgb = html?.css("--accent-rgb"), let c = RGBA.parse(rgb) {
            look.accent = c
        }
        if let hover = html?.css("--accent-hover"), let c = RGBA.parse(hover) {
            look.accentHover = c
        }
        look.rtl = html?.attr("dir") == "rtl"
        look.regionStyle = html?.attr("data-region-style") ?? "tiles"
        return look
    }
}

private struct LookKey: EnvironmentKey {
    static let defaultValue = Look()
}

extension EnvironmentValues {
    var look: Look {
        get { self[LookKey.self] }
        set { self[LookKey.self] = newValue }
    }
}

/// The renderer's font stacks as Chromium resolves them on macOS. The
/// custom webfonts never load (the page CSP blocks them), so:
///   "Space Grotesk", system-ui, sans-serif      -> system-ui: SF Pro
///   "Sora", "Space Grotesk", sans-serif         -> sans-serif: Helvetica
///   "SF Mono", "Cascadia Mono", ui-monospace    -> SF Mono
/// rem is 16px; the body is 14px.
enum Fonts {
    static func body(_ size: Double, _ weight: Font.Weight = .regular) -> Font {
        .system(size: size, weight: weight)
    }

    static func bodyNS(_ size: Double, _ weight: NSFont.Weight = .regular) -> NSFont {
        .systemFont(ofSize: size, weight: weight)
    }

    /// Helvetica has Light, Regular and Bold faces; CSS weight matching picks
    /// the nearest: 300 -> Light, 400/500 -> Regular, 600+ -> Bold.
    static func displayNS(_ size: Double, weight: Int) -> NSFont {
        let name: String
        if weight <= 350 {
            name = "Helvetica-Light"
        } else if weight < 600 {
            name = "Helvetica"
        } else {
            name = "Helvetica-Bold"
        }
        return NSFont(name: name, size: size) ?? .systemFont(ofSize: size)
    }

    static func display(_ size: Double, weight: Int) -> Font {
        Font(displayNS(size, weight: weight) as CTFont)
    }

    static func monoNS(_ size: Double, _ weight: NSFont.Weight = .regular) -> NSFont {
        .monospacedSystemFont(ofSize: size, weight: weight)
    }

    static func mono(_ size: Double, _ weight: Font.Weight = .regular) -> Font {
        .system(size: size, weight: weight, design: .monospaced)
    }

    private static var trackCache: [String: CGFloat] = [:]

    /// The tracking that undoes the size-specific tracking SwiftUI's Text
    /// gives the monospaced system font (its 'trak' table). Chrome lays SF
    /// Mono out on the bare glyph advances; Text adds ~0.17px a letter at
    /// the rail's 0.68rem, enough to truncate values the renderer fit.
    /// Measured on a real Text (CTLine does not apply the table), and
    /// solved from two trackings, so it holds whether an explicit tracking
    /// adds to the table's or replaces it. 0 for proportional fonts, whose
    /// widths already match.
    static func trakCompensation(_ font: NSFont) -> CGFloat {
        guard font.fontDescriptor.symbolicTraits.contains(.monoSpace) else { return 0 }
        let key = "\(font.fontName)@\(font.pointSize)"
        if let cached = trackCache[key] { return cached }
        let count = 40
        let sample = String(repeating: "0", count: count)
        var chars: [UniChar] = [0x30]
        var glyph = CGGlyph()
        CTFontGetGlyphsForCharacters(font as CTFont, &chars, &glyph, 1)
        let advance = CTFontGetAdvancesForGlyphs(font as CTFont, .horizontal, &glyph, nil, 1)
        let bare = CGFloat(advance) * CGFloat(count)
        func width(_ tracking: CGFloat?) -> CGFloat {
            var text = Text(sample).font(Font(font as CTFont))
            if let tracking { text = text.tracking(tracking) }
            return NSHostingView(rootView: text.fixedSize()).fittingSize.width
        }
        var result: CGFloat = 0
        if advance > 0, width(0) - bare > 1 {
            // Linear in the tracking: two samples fix it.
            let t1: CGFloat = -0.1, t2: CGFloat = -0.3
            let w1 = width(t1), w2 = width(t2)
            let slope = (w1 - w2) / (t1 - t2)
            if slope > 0 {
                result = t1 + (bare - w1) / slope
            }
            // A tracking that replaces the table's solves to ~0, which
            // would leave the table on: keep one set.
            if abs(result) < 0.001 {
                result = -0.001
            }
        }
        ShellLog.write("fonts: \(key) tracking \(String(format: "%.3f", result)) (bare \(String(format: "%.1f", bare)), Text \(String(format: "%.1f", width(0))) over \(count))")
        trackCache[key] = result
        return result
    }

    /// rem in px.
    static func rem(_ r: Double) -> Double { r * 16 }
}
