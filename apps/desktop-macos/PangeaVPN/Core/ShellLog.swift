import Foundation

/// Startup, host-call and crash lines, kept where a support report can pick
/// them up (the Electron app's userData logs folder) and echoed to stderr so
/// a CI run shows them.
enum ShellLog {
    private static let lock = NSLock()
    private static let maxBytes: Int64 = 1 << 20

    static let fileURL: URL = {
        let base = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first
            ?? URL(fileURLWithPath: NSHomeDirectory()).appendingPathComponent("Library/Application Support")
        return base.appendingPathComponent("pangeavpn-desktop/logs/ui.log")
    }()

    static func write(_ line: String) {
        let stamp = ISO8601DateFormatter().string(from: Date())
        let text = "\(stamp) \(line)\n"
        lock.lock()
        defer { lock.unlock() }
        FileHandle.standardError.write(Data(text.utf8))
        do {
            let dir = fileURL.deletingLastPathComponent()
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            // Kept within a megabyte: past it the log moves to ui.log.1
            // (replacing the one before) and starts again.
            let attributes = try? FileManager.default.attributesOfItem(atPath: fileURL.path)
            if let size = attributes?[.size] as? NSNumber, size.int64Value > maxBytes {
                let previous = fileURL.appendingPathExtension("1")
                try? FileManager.default.removeItem(at: previous)
                try? FileManager.default.moveItem(at: fileURL, to: previous)
            }
            if let handle = try? FileHandle(forWritingTo: fileURL) {
                handle.seekToEndOfFile()
                handle.write(Data(text.utf8))
                try? handle.close()
            } else {
                try Data(text.utf8).write(to: fileURL)
            }
        } catch {
            // Logging must never take the app down.
        }
    }
}
