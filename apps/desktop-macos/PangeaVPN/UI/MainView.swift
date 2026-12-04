import SwiftUI

// TODO(i18n): strings move to a String Catalog generated from the shared
// translation table, like the iOS app's (scripts/gen-ios-strings.mjs).
struct MainView: View {
    @Environment(DaemonStore.self) private var daemon

    var body: some View {
        VStack(spacing: 16) {
            Text("PangeaVPN")
                .font(.title2.weight(.semibold))
                .frame(maxWidth: .infinity, alignment: .leading)

            Spacer()

            VStack(spacing: 8) {
                Text(stateText).font(.title3)
                if !daemon.transport.isEmpty {
                    Text("via \(daemon.transport)").foregroundStyle(.secondary)
                }
            }

            Spacer()

            Button {
                Task { await daemon.toggle() }
            } label: {
                Text(daemon.isActive ? "Disconnect" : "Connect")
                    .frame(maxWidth: .infinity)
            }
            .buttonStyle(.borderedProminent)
            .controlSize(.large)
            .disabled(!daemon.reachable || daemon.busy || daemon.state == "DISCONNECTING")
        }
        .padding(24)
        .alert("PangeaVPN", isPresented: Binding(
            get: { daemon.notice != nil },
            set: { if !$0 { daemon.notice = nil } }
        )) {
            Button("OK", role: .cancel) {}
        } message: {
            Text(daemon.notice ?? "")
        }
    }

    private var stateText: String {
        guard daemon.reachable else { return "Service not running" }
        switch daemon.state {
        case "CONNECTED": return "Connected"
        case "CONNECTING": return "Connecting…"
        case "DISCONNECTING": return "Disconnecting…"
        case "ERROR": return "Connection problem"
        default: return "Disconnected"
        }
    }
}
