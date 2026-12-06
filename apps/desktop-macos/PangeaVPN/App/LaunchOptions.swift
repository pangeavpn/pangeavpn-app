import Foundation

/// The command line the shell itself reads. Everything else (--hidden and
/// the like) is main.ts's, and the core reads it from the process.
///
///   --ui-preview=<query>     the presenter on the Go mock bridge, with the
///                            query the renderer's preview server takes
///                            ("state=CONNECTED&theme=light"). --preview=
///                            is accepted as the same thing.
///   --host-selftest=<file>   run every host call once, write the answers
///                            as JSON to <file>, and quit
///   --window-id-file=<file>  write the window's CGWindowID once it is on
///                            screen (for `screencapture -l`)
///   --quit-after=<seconds>   quit on a timer (CI)
///   --ink-grid               with --ui-preview: show InkGrid, the text
///                            measuring card, in place of the screens
struct LaunchOptions {
    var preview: String?
    var hostSelfTest: String?
    var windowIdFile: String?
    var quitAfter: Double?
    var inkGrid = false
    var argv: [String] = []

    static func parse(_ argv: [String]) -> LaunchOptions {
        var o = LaunchOptions()
        o.argv = argv
        func value(_ a: String, _ flag: String) -> String? {
            a.hasPrefix(flag + "=") ? String(a.dropFirst(flag.count + 1)) : nil
        }
        for a in argv.dropFirst() {
            if let v = value(a, "--ui-preview") ?? value(a, "--preview") {
                o.preview = v.removingPercentEncoding ?? v
            } else if a == "--ui-preview" || a == "--preview" {
                o.preview = ""
            } else if let v = value(a, "--host-selftest") {
                o.hostSelfTest = v
            } else if let v = value(a, "--window-id-file") {
                o.windowIdFile = v
            } else if let v = value(a, "--quit-after") {
                o.quitAfter = Double(v)
            } else if a == "--ink-grid" {
                o.inkGrid = true
            }
        }
        return o
    }
}
