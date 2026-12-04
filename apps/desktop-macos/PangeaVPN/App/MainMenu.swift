import AppKit

/// main.ts's buildApplicationMenu on macOS: the app menu (About, Hide
/// Window, Quit) and an Edit menu, whose standard items give the sign-in
/// field copy and paste, with main.ts's labels from the core's catalogue.
/// It is the menu until main (Go) sets its own through setApplicationMenu
/// (AppMenu), and the preview's, which runs no main process.
enum MainMenu {
    static func install(core: PangeaCore, hide: @escaping () -> Void) {
        var labels: [String: String] = [:]
        if let cat = JSON.object(try? core.call("i18n.catalog", ["stored": "system", "os": HostService.locale()])) {
            labels = JSON.stringMap(cat["main"])
        }
        func t(_ key: String, _ fallback: String) -> String { labels[key] ?? fallback }

        let main = NSMenu()

        let appItem = NSMenuItem()
        main.addItem(appItem)
        let appMenu = NSMenu(title: "PangeaVPN")
        appMenu.addItem(withTitle: "About PangeaVPN", action: #selector(NSApplication.orderFrontStandardAboutPanel(_:)), keyEquivalent: "")
        appMenu.addItem(.separator())
        let hideItem = NSMenuItem(title: t("menu.hideWindow", "Hide Window"), action: #selector(MenuTarget.fire(_:)), keyEquivalent: "h")
        hideItem.target = MenuTarget.shared
        MenuTarget.shared.hide = hide
        appMenu.addItem(hideItem)
        appMenu.addItem(.separator())
        appMenu.addItem(withTitle: t("menu.quit", "Quit"), action: #selector(NSApplication.terminate(_:)), keyEquivalent: "q")
        appItem.submenu = appMenu

        let editItem = NSMenuItem()
        main.addItem(editItem)
        let edit = NSMenu(title: t("menu.edit", "Edit"))
        edit.addItem(withTitle: "Undo", action: Selector(("undo:")), keyEquivalent: "z")
        let redo = edit.addItem(withTitle: "Redo", action: Selector(("redo:")), keyEquivalent: "z")
        redo.keyEquivalentModifierMask = [.command, .shift]
        edit.addItem(.separator())
        edit.addItem(withTitle: "Cut", action: #selector(NSText.cut(_:)), keyEquivalent: "x")
        edit.addItem(withTitle: "Copy", action: #selector(NSText.copy(_:)), keyEquivalent: "c")
        edit.addItem(withTitle: "Paste", action: #selector(NSText.paste(_:)), keyEquivalent: "v")
        edit.addItem(withTitle: "Select All", action: #selector(NSText.selectAll(_:)), keyEquivalent: "a")
        editItem.submenu = edit

        NSApp.mainMenu = main
    }
}

/// Target for menu items whose action is a Swift closure.
final class MenuTarget: NSObject {
    static let shared = MenuTarget()
    var hide: (() -> Void)?

    @objc func fire(_ sender: Any?) {
        hide?()
    }
}
