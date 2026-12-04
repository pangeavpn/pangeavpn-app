import AppKit

/// Menu.setApplicationMenu (host.SetApplicationMenu): builds the menu bar
/// from host.MenuItem JSON. Roles are AppKit's standard items; any other
/// item sends "app.menu" {id} when chosen.
enum AppMenu {
    static func install(_ items: [[String: Any]]?, onPick: @escaping (String) -> Void) {
        guard let items else {
            // null: no menu, as Menu.setApplicationMenu(null).
            NSApp.mainMenu = NSMenu()
            return
        }
        AppMenuTarget.shared.onPick = onPick
        let bar = NSMenu()
        for top in items {
            let item = NSMenuItem(title: JSON.string(top["label"]) ?? "", action: nil, keyEquivalent: "")
            let sub = NSMenu(title: item.title)
            for raw in JSON.array(top["submenu"]) {
                if let child = raw as? [String: Any] {
                    sub.addItem(menuItem(child))
                }
            }
            item.submenu = sub
            bar.addItem(item)
        }
        NSApp.mainMenu = bar
    }

    private static func menuItem(_ j: [String: Any]) -> NSMenuItem {
        if JSON.bool(j["separator"]) == true {
            return .separator()
        }
        let label = JSON.string(j["label"]) ?? ""
        let item: NSMenuItem
        if let role = JSON.string(j["role"]), let std = roleItem(role, label: label) {
            item = std
        } else {
            item = NSMenuItem(title: label, action: #selector(AppMenuTarget.pick(_:)), keyEquivalent: "")
            item.target = AppMenuTarget.shared
            item.representedObject = JSON.string(j["id"]) ?? ""
        }
        if let accel = JSON.string(j["accelerator"]), let (key, mods) = parse(accel) {
            item.keyEquivalent = key
            item.keyEquivalentModifierMask = mods
        }
        item.isEnabled = JSON.bool(j["enabled"]) ?? true
        return item
    }

    /// Electron's menu roles, as AppKit's standard items.
    private static func roleItem(_ role: String, label: String) -> NSMenuItem? {
        func std(_ title: String, _ action: Selector, _ key: String, _ mods: NSEvent.ModifierFlags = .command) -> NSMenuItem {
            let i = NSMenuItem(title: label.isEmpty ? title : label, action: action, keyEquivalent: key)
            i.keyEquivalentModifierMask = mods
            return i
        }
        switch role.lowercased() {
        case "about":
            return std("About PangeaVPN", #selector(NSApplication.orderFrontStandardAboutPanel(_:)), "")
        case "hide":
            return std("Hide PangeaVPN", #selector(NSApplication.hide(_:)), "h")
        case "quit":
            return std("Quit PangeaVPN", #selector(NSApplication.terminate(_:)), "q")
        case "undo":
            return std("Undo", Selector(("undo:")), "z")
        case "redo":
            return std("Redo", Selector(("redo:")), "z", [.command, .shift])
        case "cut":
            return std("Cut", #selector(NSText.cut(_:)), "x")
        case "copy":
            return std("Copy", #selector(NSText.copy(_:)), "c")
        case "paste":
            return std("Paste", #selector(NSText.paste(_:)), "v")
        case "selectall":
            return std("Select All", #selector(NSText.selectAll(_:)), "a")
        default:
            return nil
        }
    }

    /// "CmdOrCtrl+H" → ("h", .command).
    private static func parse(_ accel: String) -> (String, NSEvent.ModifierFlags)? {
        var mods: NSEvent.ModifierFlags = []
        var key = ""
        for part in accel.split(separator: "+").map({ $0.lowercased() }) {
            switch part {
            case "cmd", "command", "cmdorctrl", "commandorcontrol", "super", "meta": mods.insert(.command)
            case "ctrl", "control": mods.insert(.control)
            case "alt", "option": mods.insert(.option)
            case "shift": mods.insert(.shift)
            default: key = part
            }
        }
        guard key.count == 1 else { return nil }
        return (key, mods)
    }
}

final class AppMenuTarget: NSObject {
    static let shared = AppMenuTarget()
    var onPick: ((String) -> Void)?

    @objc func pick(_ sender: NSMenuItem) {
        if let id = sender.representedObject as? String, !id.isEmpty {
            onPick?(id)
        }
    }
}
