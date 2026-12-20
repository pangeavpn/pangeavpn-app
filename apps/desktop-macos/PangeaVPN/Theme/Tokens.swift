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

/// html[data-region-style]: which of styles.css's region list layouts is
/// drawn (Settings, Appearance, "Region list"). Classic is the unscoped
/// rules; tiles restyles only the hero, and its picker is classic's.
enum RegionStyle: String {
    case tiles, classic, ledger, chips, sheet, poster, drawer
}

/// What some region layouts draw from CSS (content: var(--region-…)), as
/// applyRegionStyle writes it on <html>, in the user's language.
struct RegionLabels: Equatable {
    /// --region-current-label: the drawer card's "Your location".
    var current = ""
    /// --region-column-location / --region-column-load: ledger's columns.
    var columnLocation = ""
    var columnLoad = ""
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
    var regionLabels = RegionLabels()

    var p: Palette { light ? .light : .dark }

    /// The region layout; one the stylesheet does not know draws as tiles,
    /// the default (view.ResolveRegionStyle).
    var region: RegionStyle { RegionStyle(rawValue: regionStyle) ?? .tiles }

    /// --accent-glow: rgb(var(--accent-rgb) / 0.15), 0.10 on cream.
    var accentGlow: RGBA { accent.alpha(light ? 0.10 : 0.15) }
    var accentSelection: RGBA { accent.alpha(0.4) }
    /// --accent-text.
    var accentText: RGBA { RGBA(hex: 0xFBF9F2) }

    /// The physical left and right edges: CSS's padding, margin, left and
    /// right stay where they are under dir="rtl", where SwiftUI's leading
    /// and trailing turn round.
    var left: Edge.Set { rtl ? .trailing : .leading }
    var right: Edge.Set { rtl ? .leading : .trailing }

    /// A CSS padding (top, right, bottom, left: physical) as insets.
    func insets(_ top: CGFloat, _ right: CGFloat, _ bottom: CGFloat, _ left: CGFloat) -> EdgeInsets {
        EdgeInsets(top: top, leading: rtl ? right : left, bottom: bottom, trailing: rtl ? left : right)
    }

    static func == (a: Look, b: Look) -> Bool {
        a.light == b.light && a.accent == b.accent && a.accentHover == b.accentHover && a.rtl == b.rtl
            && a.regionStyle == b.regionStyle && a.regionLabels == b.regionLabels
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
        look.regionLabels = RegionLabels(
            current: cssString(html?.css("--region-current-label")),
            columnLocation: cssString(html?.css("--region-column-location")),
            columnLoad: cssString(html?.css("--region-column-load"))
        )
        return look
    }

    /// A CSS string as the presenter writes one (clientkit.JSONQuote): in
    /// double quotes, with JSON's escapes.
    static func cssString(_ raw: String?) -> String {
        guard let raw, let data = raw.trimmingCharacters(in: .whitespaces).data(using: .utf8),
              let text = try? JSONSerialization.jsonObject(with: data, options: [.fragmentsAllowed]) as? String
        else { return "" }
        return text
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

    private static var monoCache: [String: NSFont] = [:]

    /// The renderer's mono stack ("SF Mono", "Cascadia Mono", ui-monospace,
    /// monospace) as Chromium resolves it on macOS: SF Mono is not found by
    /// name, so it falls through to the default monospace font, Menlo (0.602em
    /// advance). The monospaced system font is SF Mono at 0.618em at every
    /// size, which ran rail values wide enough to truncate early. Menlo's
    /// faces are Regular and Bold; CSS weight matching takes Bold from 600.
    static func monoNS(_ size: Double, _ weight: NSFont.Weight = .regular) -> NSFont {
        let key = "\(size)@\(weight.rawValue)"
        if let cached = monoCache[key] { return cached }
        let name = weight.rawValue >= NSFont.Weight.semibold.rawValue ? "Menlo-Bold" : "Menlo-Regular"
        let font = NSFont(name: name, size: size) ?? .monospacedSystemFont(ofSize: size, weight: weight)
        ShellLog.write("fonts: mono \(key) \(font.fontName), 0 advances \(String(format: "%.4f", zeroAdvance(font) / size))em")
        monoCache[key] = font
        return font
    }

    /// Logs, for the preview's parity runs, each body size's metrics as
    /// AppKit and CoreText give them, the line cssNormalLineHeight makes of
    /// them, and the height Text sets a line at: what Chromium's
    /// line-height: normal is made from has to be read off these.
    static func logLineMetrics() {
        let sizes: [Double] = [8.48, 9.28, 10.56, 11.2, 11.52, 12, 12.48, 12.8, 13.12, 13.6, 14.08, 14.4, 14.72, 15.2, 17.6]
        for weight in [NSFont.Weight.regular, .semibold, .bold] {
            for size in sizes {
                let f = bodyNS(size, weight)
                let ct = f as CTFont
                let text = NSHostingView(rootView: Text("Hg").font(Font(ct)).fixedSize())
                ShellLog.write(String(format: "fonts: line %.2f@%.2f ns %.3f/%.3f/%.3f ct %.3f/%.3f/%.3f css %.0f text %.2f",
                                      size, weight.rawValue, f.ascender, -f.descender, f.leading,
                                      CTFontGetAscent(ct), CTFontGetDescent(ct), CTFontGetLeading(ct),
                                      cssNormalLineHeight(f), text.fittingSize.height))
            }
        }
    }

    private static func zeroAdvance(_ font: NSFont) -> Double {
        var chars: [UniChar] = [0x30]
        var glyph = CGGlyph()
        CTFontGetGlyphsForCharacters(font as CTFont, &chars, &glyph, 1)
        return CTFontGetAdvancesForGlyphs(font as CTFont, .horizontal, &glyph, nil, 1)
    }

    /// rem in px.
    static func rem(_ r: Double) -> Double { r * 16 }
}
