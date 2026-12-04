import Foundation

/// Runs work on the main thread in every mode the app's run loop spins in.
///
/// DispatchQueue.main is not drained while AppKit waits on a
/// `.terminateLater` reply (it runs the loop in the modal panel mode), so
/// the before-quit reply, its 3s fallback, and the host calls the core makes
/// while quitting never ran, and quitting hung. These blocks and timers are
/// scheduled in the common modes and the modal panel mode as well.
enum MainLoop {
    private static let modes = [
        CFRunLoopMode.commonModes.rawValue,
        RunLoop.Mode.modalPanel.rawValue as CFString,
    ] as CFArray

    /// Like DispatchQueue.main.async: later, in order, on the main thread.
    static func async(_ block: @escaping () -> Void) {
        let loop = CFRunLoopGetMain()
        CFRunLoopPerformBlock(loop, modes, block)
        CFRunLoopWakeUp(loop)
    }

    /// Like DispatchQueue.main.asyncAfter, firing in the same modes.
    static func after(_ seconds: TimeInterval, _ block: @escaping () -> Void) {
        let timer = Timer(timeInterval: seconds, repeats: false) { _ in block() }
        RunLoop.main.add(timer, forMode: .common)
        RunLoop.main.add(timer, forMode: .modalPanel)
    }
}
