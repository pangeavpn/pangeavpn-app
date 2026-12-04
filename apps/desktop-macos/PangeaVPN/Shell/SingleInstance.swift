import AppKit

/// app.requestSingleInstanceLock and "second-instance": a second launch
/// hands its argv to the running instance over a distributed notification,
/// brings it forward, and exits.
enum SingleInstance {
    static let notification = Notification.Name("com.pangea.pangeavpn.secondInstance")

    /// True when another instance is running and was told about this one;
    /// the caller then exits.
    static func handOff(argv: [String]) -> Bool {
        guard let bundleId = Bundle.main.bundleIdentifier else { return false }
        let me = ProcessInfo.processInfo.processIdentifier
        let others = NSRunningApplication.runningApplications(withBundleIdentifier: bundleId)
            .filter { $0.processIdentifier != me }
        guard let running = others.first else { return false }
        DistributedNotificationCenter.default().postNotificationName(
            notification,
            object: nil,
            userInfo: ["argv": argv],
            deliverImmediately: true
        )
        running.activate(options: [])
        ShellLog.write("app: another instance (pid \(running.processIdentifier)) is running; handed over")
        return true
    }

    /// Calls `handler` on the main queue with each later launch's argv.
    static func listen(_ handler: @escaping ([String]) -> Void) -> NSObjectProtocol {
        DistributedNotificationCenter.default().addObserver(forName: notification, object: nil, queue: .main) { note in
            let argv = (note.userInfo?["argv"] as? [String]) ?? []
            handler(argv)
        }
    }
}
