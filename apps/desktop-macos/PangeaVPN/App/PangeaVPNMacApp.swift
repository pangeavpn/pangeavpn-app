import AppKit
import SwiftUI

@main
struct PangeaVPNMacApp: App {
    @State private var daemon: DaemonStore

    init() {
        let version = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0.0.0"
        let store = DaemonStore(core: PangeaCore(version: version))
        store.start()
        _daemon = State(initialValue: store)
    }

    var body: some Scene {
        Window("PangeaVPN", id: "main") {
            MainView()
                .environment(daemon)
                .frame(width: 380, height: 640)
        }
        .windowResizability(.contentSize)

        // The Electron app's tray icon. Template images keep it legible in
        // light and dark menu bars.
        MenuBarExtra {
            MenuBarContent()
                .environment(daemon)
        } label: {
            Image(systemName: daemon.state == "CONNECTED" ? "lock.shield.fill" : "lock.shield")
        }
    }
}

private struct MenuBarContent: View {
    @Environment(DaemonStore.self) private var daemon
    @Environment(\.openWindow) private var openWindow

    var body: some View {
        Button(daemon.isActive ? "Disconnect" : "Connect") {
            Task { await daemon.toggle() }
        }
        .disabled(!daemon.reachable || daemon.busy)
        Divider()
        Button("Open PangeaVPN") {
            openWindow(id: "main")
            NSApp.activate()
        }
        Button("Quit PangeaVPN") { NSApp.terminate(nil) }
            .keyboardShortcut("q")
    }
}
