import Foundation

/// A failed core call. `code` is what the UI localises from.
struct CoreError: Error, LocalizedError {
    let code: String
    let message: String
    var errorDescription: String? { message }
}

/// One event from the core's queue: a "ui.patch", "host.call", "status"…
/// `data` is the decoded JSON (dictionary, array, string, number or nil).
struct CoreEvent {
    let type: String
    let data: Any?
}

/// Swift face of daemon/cmd/pangeacore (daemon/desktopcore behind a C ABI):
/// init, call, next-event and shutdown, over UTF-8 JSON strings.
///
/// Calls block inside Go, so `call` is for methods that answer from memory
/// (ui.*, view.*, i18n.*, host.*) and `callAsync` for the rest. Events are
/// drained on one background thread and handed to the listener there:
/// listeners hop to the main queue themselves.
final class PangeaCore: @unchecked Sendable {
    private let lock = NSLock()
    private var listeners: [(CoreEvent) -> Void] = []
    private var pump: Thread?
    private var stopped = false
    private let callQueue = DispatchQueue(label: "pangeacore.calls", qos: .userInitiated, attributes: .concurrent)

    init(version: String) {
        version.withCString { PangeaCoreInit(UnsafeMutablePointer(mutating: $0)) }
    }

    // MARK: calls

    /// Runs a method on this thread and returns its result (nil when the
    /// method returns nothing). Throws the core's error.
    @discardableResult
    func call(_ method: String, _ args: Any? = nil) throws -> Any? {
        var argsJSON: String?
        if let args {
            guard let s = JSON.encodeString(args) else {
                throw CoreError(code: "bad_arguments", message: "\(method): arguments are not JSON")
            }
            argsJSON = s
        }
        let raw = Self.rawCall(method, argsJSON)
        guard let reply = JSON.object(JSON.parse(raw)) else {
            throw CoreError(code: "internal", message: "\(method): unreadable reply")
        }
        if JSON.bool(reply["ok"]) == true {
            let result = reply["result"]
            return result is NSNull ? nil : result
        }
        let failure = JSON.object(reply["error"]) ?? [:]
        throw CoreError(
            code: JSON.string(failure["code"]) ?? "internal",
            message: JSON.string(failure["message"]) ?? "\(method) failed"
        )
    }

    /// Runs a method off the main thread; `done` (if any) is called on the main queue.
    func callAsync(_ method: String, _ args: Any? = nil, done: ((Result<Any?, CoreError>) -> Void)? = nil) {
        callQueue.async {
            let result: Result<Any?, CoreError>
            do {
                result = .success(try self.call(method, args))
            } catch let e as CoreError {
                result = .failure(e)
            } catch {
                result = .failure(CoreError(code: "internal", message: error.localizedDescription))
            }
            if case .failure(let e) = result {
                ShellLog.write("core: \(method) failed: \(e.code) \(e.message)")
            }
            if let done {
                DispatchQueue.main.async { done(result) }
            }
        }
    }

    private static func rawCall(_ method: String, _ args: String?) -> Data {
        // Go takes char* and never writes through it.
        let p: UnsafeMutablePointer<CChar>? = method.withCString { m in
            if let args {
                return args.withCString { a in
                    PangeaCoreCall(UnsafeMutablePointer(mutating: m), UnsafeMutablePointer(mutating: a))
                }
            }
            return PangeaCoreCall(UnsafeMutablePointer(mutating: m), nil)
        }
        guard let p else { return Data() }
        defer { PangeaCoreFree(p) }
        return Data(String(cString: p).utf8)
    }

    // MARK: events

    /// Adds a listener. It runs on the event thread, in the order added.
    func onEvent(_ listener: @escaping (CoreEvent) -> Void) {
        lock.lock()
        listeners.append(listener)
        lock.unlock()
    }

    /// Starts draining the event queue (once). The core blocks host calls
    /// while its queue is full, so something must always be draining it.
    func startEvents() {
        lock.lock()
        defer { lock.unlock() }
        if pump != nil {
            return
        }
        let thread = Thread { [weak self] in
            self?.drain()
        }
        thread.name = "pangeacore-events"
        thread.qualityOfService = .userInitiated
        pump = thread
        thread.start()
    }

    private func drain() {
        while true {
            lock.lock()
            let stop = stopped
            lock.unlock()
            if stop {
                return
            }
            guard let p = PangeaCoreNextEvent(500) else {
                continue
            }
            let raw = Data(String(cString: p).utf8)
            PangeaCoreFree(p)
            guard let obj = JSON.object(JSON.parse(raw)), let type = JSON.string(obj["type"]) else {
                ShellLog.write("core: unreadable event \(String(decoding: raw.prefix(200), as: UTF8.self))")
                continue
            }
            let data = obj["data"]
            let event = CoreEvent(type: type, data: data is NSNull ? nil : data)
            lock.lock()
            let current = listeners
            lock.unlock()
            for l in current {
                l(event)
            }
        }
    }

    /// Stops the event thread and the core's background work. Call once, at exit.
    func shutdown() {
        lock.lock()
        stopped = true
        lock.unlock()
        PangeaCoreShutdown()
    }
}
