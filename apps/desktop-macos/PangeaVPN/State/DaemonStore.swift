import Foundation
import Observation

/// Mirrors the daemon's session as the core reports it, and drives connect
/// and disconnect. The status shape is daemon/internal/state.StatusResponse.
@MainActor
@Observable
final class DaemonStore {
    private(set) var reachable = true
    private(set) var state = "DISCONNECTED"
    private(set) var transport = ""
    private(set) var busy = false
    var notice: String?

    @ObservationIgnored private let core: PangeaCore
    @ObservationIgnored private var pump: Task<Void, Never>?

    init(core: PangeaCore) {
        self.core = core
    }

    var isActive: Bool { ["CONNECTED", "CONNECTING", "ERROR"].contains(state) }

    func start() {
        guard pump == nil else { return }
        let core = core
        // One detached reader drains the core's event queue and hands each
        // event to the main actor.
        pump = Task.detached { [weak self] in
            while !Task.isCancelled {
                guard let raw = core.nextEvent(timeoutMs: 500) else { continue }
                await self?.apply(raw)
            }
        }
        Task {
            do {
                _ = try await core.call("status.watch", args: ["intervalMs": 1000], as: Empty.self)
            } catch {
                notice = error.localizedDescription
            }
        }
    }

    func toggle() async {
        busy = true
        defer { busy = false }
        do {
            if isActive {
                _ = try await core.call("daemon.disconnect", args: ["reason": "user"], as: Empty.self)
                return
            }
            // session.prepare signs in to the hub and stores a profile with the
            // daemon; until it is ported out of daemon/mobile it answers not_ported.
            struct Prepared: Decodable, Sendable { let profileId: String }
            let prepared = try await core.call("session.prepare", as: Prepared.self)
            _ = try await core.call("daemon.connect", args: ["profileId": prepared.profileId], as: Empty.self)
        } catch {
            notice = error.localizedDescription
        }
    }

    private struct Kind: Decodable { let type: String }
    private struct Event<D: Decodable>: Decodable { let data: D }
    private struct Reachability: Decodable { let reachable: Bool }
    private struct Status: Decodable {
        let state: String
        let activeTransport: String?
        let connectingTransport: String?
    }

    private func apply(_ raw: Data) {
        let decoder = JSONDecoder()
        guard let kind = try? decoder.decode(Kind.self, from: raw) else { return }
        switch kind.type {
        case "daemon":
            if let ev = try? decoder.decode(Event<Reachability>.self, from: raw) {
                reachable = ev.data.reachable
            }
        case "status":
            if let ev = try? decoder.decode(Event<Status>.self, from: raw) {
                state = ev.data.state
                let active = ev.data.activeTransport ?? ""
                transport = active.isEmpty ? (ev.data.connectingTransport ?? "") : active
            }
        default:
            break
        }
    }
}
