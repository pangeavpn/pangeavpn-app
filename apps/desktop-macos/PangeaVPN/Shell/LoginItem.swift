import AppKit
import ServiceManagement

/// The login item main.ts reached through app.setLoginItemSettings and
/// getLoginItemSettings, now SMAppService.mainApp (host.SetOpenAtLogin,
/// OpenAtLogin, OpenedAtLogin).
enum LoginItem {
    /// Registers or removes the app as a login item; the error text, if any.
    static func set(_ on: Bool) -> String? {
        let service = SMAppService.mainApp
        do {
            if on {
                if service.status != .enabled {
                    try service.register()
                }
            } else if service.status == .enabled || service.status == .requiresApproval {
                try service.unregister()
            }
            return nil
        } catch {
            return error.localizedDescription
        }
    }

    static var enabled: Bool { SMAppService.mainApp.status == .enabled }

    /// getLoginItemSettings().wasOpenedAtLogin, as Electron read it: the
    /// launch's open-application Apple event says it came from the login
    /// item. Read once while that event is current (didFinishLaunching).
    private(set) static var openedAtLogin = false

    static func captureLaunch() {
        let event = NSAppleEventManager.shared().currentAppleEvent
        openedAtLogin = event?.eventID == kAEOpenApplication
            && event?.paramDescriptor(forKeyword: keyAEPropData)?.enumCodeValue == keyAELaunchedAsLogInItem
    }
}
