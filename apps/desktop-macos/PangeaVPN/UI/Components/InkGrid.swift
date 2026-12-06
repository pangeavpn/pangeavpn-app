import AppKit
import SwiftUI

/// A measuring card for the parity runs (--ink-grid), in place of the app's
/// screens: a cap H in each font the renderer's body, mono and display
/// stacks come to, its line's top set at six fractions of a pixel, first as
/// bare Text and then as CSSText. CI screenshots it and
/// scripts/parity/inkgrid.py reads off the rows each H inks: where SwiftUI
/// snaps a line, against Blink's rule (the box's top and the font's ascent
/// each rounded to a pixel).
struct InkGrid: View {
    static let offsets: [CGFloat] = [0, 0.19, 0.31, 0.5, 0.69, 0.81]
    static let cellWidth: CGFloat = 24
    static let cellHeight: CGFloat = 30
    static let rowsPerBlock = 14
    /// The card's inset: clear of the window's rounded corners.
    static let origin = CGPoint(x: 16, y: 10)

    static let fonts: [NSFont] = {
        let body: [(Double, NSFont.Weight)] = [
            (8.48, .bold), (9.28, .bold), (9.92, .bold), (10.4, .regular), (10.56, .bold), (10.88, .regular),
            (11.2, .regular), (11.52, .regular), (11.52, .semibold), (12, .regular), (12.48, .regular),
            (12.48, .semibold), (12.8, .semibold), (13.12, .regular), (13.6, .semibold), (14.4, .semibold),
            (14.72, .semibold), (15.2, .semibold), (16.8, .semibold),
        ]
        var list = body.map { Fonts.bodyNS($0.0, $0.1) }
        list += [9.6, 10.56, 10.88, 12.8, 13.76].map { Fonts.monoNS($0) }
        list += [17.6, 19.2, 22.4, 23.2].map { Fonts.displayNS($0, weight: 700) }
        return list
    }()

    /// The fonts by row, with the metrics the rows are judged by.
    static func log() {
        for (i, f) in fonts.enumerated() {
            let metrics = String(format: "%.2f ascent %.3f descent %.3f leading %.3f text %.2f",
                                 f.pointSize, f.ascender, -f.descender, f.leading, textLineHeight(f))
            ShellLog.write("ink: \(i) \(f.fontName) \(metrics)")
        }
    }

    var body: some View {
        let fonts = Self.fonts
        let blocks = stride(from: 0, to: fonts.count, by: Self.rowsPerBlock).map {
            Array(fonts[$0..<min($0 + Self.rowsPerBlock, fonts.count)])
        }
        HStack(alignment: .top, spacing: 0) {
            ForEach(Array(blocks.enumerated()), id: \.offset) { _, block in
                VStack(alignment: .leading, spacing: 0) {
                    ForEach(Array(block.enumerated()), id: \.offset) { _, font in
                        HStack(spacing: 0) {
                            ForEach(Self.offsets, id: \.self) { dy in
                                cell(dy) {
                                    Text("H").font(Font(font as CTFont)).foregroundStyle(Color.white).fixedSize()
                                }
                            }
                            ForEach(Self.offsets, id: \.self) { dy in
                                cell(dy) {
                                    CSSText("H", font, Color.white)
                                }
                            }
                        }
                    }
                }
            }
        }
        .padding(.leading, Self.origin.x)
        .padding(.top, Self.origin.y)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(Color.black)
        // The hidden title bar's inset would move the card down.
        .ignoresSafeArea()
    }

    /// A cell at whole pixels, its content's top `dy` below the cell's.
    private func cell<Content: View>(_ dy: CGFloat, @ViewBuilder _ content: () -> Content) -> some View {
        content()
            .padding(.top, dy)
            .frame(width: Self.cellWidth, height: Self.cellHeight, alignment: .topLeading)
    }
}
