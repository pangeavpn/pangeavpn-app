// Starts an app's executable and prints how many milliseconds passed before
// one of its windows was on screen. The app is left running.
//
//   macos-window-wait <executable> [owner name, default PangeaVPN]
//
// A window here is what the window server lists as on screen for that owner,
// at least 200 points each way and below the menu bar's layer, so neither a
// status item nor a menu counts. Reading the list needs no permission.
import CoreGraphics
import Foundation

let arguments = CommandLine.arguments
guard arguments.count >= 2 else {
    FileHandle.standardError.write("usage: macos-window-wait <executable> [owner]\n".data(using: .utf8)!)
    exit(2)
}
let owner = arguments.count > 2 ? arguments[2] : "PangeaVPN"

func windowOnScreen() -> Bool {
    let options: CGWindowListOption = [.optionOnScreenOnly, .excludeDesktopElements]
    guard let list = CGWindowListCopyWindowInfo(options, kCGNullWindowID) as? [[String: Any]] else { return false }
    for window in list {
        guard (window[kCGWindowOwnerName as String] as? String) == owner else { continue }
        let layer = (window[kCGWindowLayer as String] as? NSNumber)?.intValue ?? 0
        guard layer >= 0, layer < 24 else { continue }
        guard let bounds = window[kCGWindowBounds as String] as? [String: Any] else { continue }
        let width = (bounds["Width"] as? NSNumber)?.doubleValue ?? 0
        let height = (bounds["Height"] as? NSNumber)?.doubleValue ?? 0
        if width >= 200, height >= 200 { return true }
    }
    return false
}

let task = Process()
task.executableURL = URL(fileURLWithPath: arguments[1])
task.standardOutput = FileHandle.nullDevice
task.standardError = FileHandle.nullDevice
let started = DispatchTime.now().uptimeNanoseconds
do {
    try task.run()
} catch {
    FileHandle.standardError.write("could not start \(arguments[1]): \(error)\n".data(using: .utf8)!)
    exit(1)
}
while DispatchTime.now().uptimeNanoseconds - started < 60_000_000_000 {
    if windowOnScreen() {
        print((DispatchTime.now().uptimeNanoseconds - started) / 1_000_000)
        exit(0)
    }
    usleep(5_000)
}
print("timeout")
exit(3)
