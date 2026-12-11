import AppKit
import SwiftUI

/// The window's content: the renderer's <body> as the presenter keeps it,
/// stacked in the CSS z-order:
///   shell (1; its menu dropdown 100, expired 50, hero message 5)
///   < login 900 < device limit 950 < loading 1000
///   < settings 1500 = server picker 1500 (later in the DOM)
///   < update / devices / diagnostics 2000 < recovery 5000 < toasts 9999.
struct RootView: View {
    let session: UiSession
    let shell: PresenterShell

    var body: some View {
        // Reading session.doc ties this view to every patch.
        let doc = session.doc
        let look = Look.from(doc)
        Screens(doc: doc)
            .frame(minWidth: 640, minHeight: 440)
            // The page runs under the hidden title bar, as Electron's
            // frameless window drew it, not below its safe area.
            .ignoresSafeArea()
            .environment(\.look, look)
            .environment(\.layoutDirection, look.rtl ? .rightToLeft : .leftToRight)
            .environment(session)
            .environment(shell.focus)
            .environment(shell.scroll)
            .preferredColorScheme(look.light ? .light : .dark)
            .tint(look.accent.color)
    }
}

struct Screens: View {
    let doc: UiDocument
    @Environment(\.look) private var look
    @Environment(UiSession.self) private var session

    var body: some View {
        // An open modal blurs what is under it (backdrop-filter: blur(6px),
        // the radius a standard deviation as SwiftUI's is), over 200ms.
        let modals = ["devicesModal", "diagnosticsModal", "updateOverlay"]
            .compactMap { doc[$0] }
            .filter { $0.has("visible") && $0.shown }
        // What an aria-modal dialog covers was not there for a screen
        // reader in the page, and is not here: everything under a card or
        // the recovery screen, and the shell and the sign-in screens under
        // the two overlays that slide over them.
        let recoveryNode = doc["daemonRecoveryScreen"]
        let recoveryOver = (recoveryNode?.shown ?? false) && (recoveryNode?.aria("modal") ?? false)
        let modalOver = recoveryOver || modals.contains(where: { $0.aria("modal") })
        let settingsNode = doc["settingsOverlay"]
        let settingsOver = (settingsNode?.has("visible") ?? false) && (settingsNode?.aria("modal") ?? false)
        let pickerNode = doc["serverPickerOverlay"]
        let pickerOver = (pickerNode?.has("visible") ?? false) && (pickerNode?.aria("modal") ?? false)
        let overlaid = settingsOver || pickerOver
        ZStack(alignment: .topLeading) {
            // Behind the blurred layers, whose edges the blur thins.
            look.p.bgBase.color
            ZStack(alignment: .topLeading) {
                look.p.bgBase.color

                if let main = doc.body?.elements.first(where: { $0.tag == "main" && $0.has("shell") }), main.shown {
                    MainScreen(doc: doc)
                        .accessibilityHidden(overlaid)
                    if let expired = doc["expiredScreen"], expired.shown {
                        ExpiredScreen(doc: doc, screen: expired)
                            .accessibilityHidden(overlaid)
                    }
                    HeroMessage(doc: doc)
                        .accessibilityHidden(overlaid)
                    if doc["menuDropdown"]?.has("open") == true {
                        // index.ts closes the menu on a document click outside
                        // it; the click lands on <body>.
                        Color.clear
                            .contentShape(Rectangle())
                            .onTapGesture {
                                if let body = doc.body {
                                    session.click(body)
                                }
                            }
                            // A place to click, not a thing to read.
                            .accessibilityHidden(true)
                    }
                    // Under the menu button: .shell padding 14 + .header padding
                    // 18 from the end; the 30px button is centred in the 46px
                    // header, and the dropdown sits 6px below it.
                    MenuDropdown(doc: doc)
                        .padding(.top, 14 + 8 + 30 + 6)
                        .padding(.trailing, 14 + 18)
                        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topTrailing)
                }

                if let login = doc["loginScreen"], login.shown {
                    LoginView(doc: doc, screen: login)
                        .accessibilityHidden(overlaid)
                }
                if let limit = doc["deviceLimitScreen"], limit.shown {
                    DeviceLimitScreen(doc: doc)
                        .accessibilityHidden(overlaid)
                }
                if let loading = doc["loadingScreen"], loading.shown {
                    LoadingScreen(doc: doc)
                }
                if let settings = doc["settingsOverlay"], SettingsOverlay.isOpen(settings) {
                    SettingsOverlay(doc: doc, overlay: settings)
                }
                if let picker = doc["serverPickerOverlay"], picker.has("visible") {
                    ServerPickerOverlay(doc: doc, overlay: picker)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            // Not the opaque blur: that one took each layer for opaque,
            // and text and the map's glow came out as solid blocks.
            .blur(radius: modals.isEmpty ? 0 : 6)
            .animation(.easeInOut(duration: 0.2), value: modals.isEmpty)
            .accessibilityHidden(modalOver)

            ForEach(modals, id: \.nid) { modal in
                ModalOverlay(doc: doc, overlay: modal)
            }
            if let recovery = doc["daemonRecoveryScreen"], recovery.shown {
                RecoveryScreen(doc: doc, screen: recovery)
            }
            ToastStack(doc: doc)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .clipped()
    }
}
