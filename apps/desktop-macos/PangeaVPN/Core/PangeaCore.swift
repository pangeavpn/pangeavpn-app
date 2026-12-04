import Foundation

/// A failed core call. `code` is what the UI localises from.
struct CoreError: Error, LocalizedError {
    let code: String
    let message: String
    var errorDescription: String? { message }
}

/// The reply of a method whose result carries nothing.
struct Empty: Decodable, Sendable {}

private struct Envelope<R: Decodable>: Decodable {
    struct Failure: Decodable { let code: String; let message: String }
    let ok: Bool
    let result: R?
    let error: Failure?
}

/// Swift face of daemon/cmd/pangeacore (daemon/desktopcore behind a C ABI).
/// Every call blocks inside Go, so `call` hops off the main actor.
final class PangeaCore: @unchecked Sendable {
    init(version: String) {
        version.withCString { PangeaCoreInit(UnsafeMutablePointer(mutating: $0)) }
    }

    deinit {
        PangeaCoreShutdown()
    }

    func call<R: Decodable & Sendable>(
        _ method: String,
        args: (any Encodable & Sendable)? = nil,
        as: R.Type = R.self
    ) async throws -> R {
        let argsData = try args.map { try JSONEncoder().encode($0) }
        return try await Task.detached(priority: .userInitiated) {
            let raw = Self.rawCall(method, argsData.map { String(decoding: $0, as: UTF8.self) })
            let reply = try JSONDecoder().decode(Envelope<R>.self, from: raw)
            if reply.ok, let result = reply.result {
                return result
            }
            if let failure = reply.error {
                throw CoreError(code: failure.code, message: failure.message)
            }
            throw CoreError(code: "internal", message: "\(method) returned no result")
        }.value
    }

    /// Blocks up to `timeoutMs` for the next event's JSON; nil on timeout.
    func nextEvent(timeoutMs: Int32) -> Data? {
        guard let p = PangeaCoreNextEvent(timeoutMs) else { return nil }
        defer { PangeaCoreFree(p) }
        return Data(String(cString: p).utf8)
    }

    private static func rawCall(_ method: String, _ args: String?) -> Data {
        // Go takes char*, never writes through it.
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
}
