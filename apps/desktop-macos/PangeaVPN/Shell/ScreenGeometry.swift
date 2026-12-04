import AppKit

/// Electron's screen coordinates on macOS: points (DIPs) from the top-left
/// corner of the primary display (the one with the menu bar), y down.
/// Cocoa's are from the primary display's bottom-left corner, y up.
enum ScreenGeometry {
    /// NSScreen.screens[0] is the primary display in Cocoa's sense.
    static var primaryHeight: CGFloat { NSScreen.screens.first?.frame.height ?? 0 }

    /// An Electron rectangle as a Cocoa frame.
    static func cocoaRect(x: CGFloat, y: CGFloat, width: CGFloat, height: CGFloat) -> NSRect {
        NSRect(x: x, y: primaryHeight - y - height, width: width, height: height)
    }

    /// A Cocoa frame as an Electron Rectangle.
    static func electronRect(_ r: NSRect) -> [String: Any] {
        [
            "x": Int(r.minX.rounded()),
            "y": Int((primaryHeight - r.maxY).rounded()),
            "width": Int(r.width.rounded()),
            "height": Int(r.height.rounded()),
        ]
    }

    /// A Cocoa point as an Electron Point.
    static func electronPoint(_ p: NSPoint) -> [String: Any] {
        ["x": Int(p.x.rounded()), "y": Int((primaryHeight - p.y).rounded())]
    }

    static func displayId(_ screen: NSScreen) -> Int64 {
        let key = NSDeviceDescriptionKey("NSScreenNumber")
        if let n = screen.deviceDescription[key] as? NSNumber {
            return n.int64Value
        }
        return 0
    }

    /// Electron's Display for one screen.
    static func display(_ screen: NSScreen) -> [String: Any] {
        [
            "id": displayId(screen),
            "bounds": electronRect(screen.frame),
            "workArea": electronRect(screen.visibleFrame),
            "scaleFactor": Double(screen.backingScaleFactor),
        ]
    }
}
