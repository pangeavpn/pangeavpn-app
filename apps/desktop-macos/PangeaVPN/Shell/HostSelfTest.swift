import AppKit

/// --host-selftest=<file>: runs each host call the shell implements once,
/// against this machine, writes what came back, and quits. It shows no
/// notification and opens no dialog (they wait on a person); it removes
/// the status item and hot key it adds.
enum HostSelfTest {
    static func run(host: HostService, file: String) {
        let res = Bundle.main.resourcePath ?? ""
        let template = res + "/build/PangeaVPNTemplate.png"
        let connected = res + "/build/PangeaVPN_connectedTemplate.png"
        let dock = res + "/build/dock/PangeaVPN-ocean.png"
        let steps: [(String, [Any])] = [
            ("createWindow", [["width": 640, "height": 440, "frame": false, "useContentSize": false, "resizable": false,
                               "skipTaskbar": true, "alwaysOnTop": true, "panel": true, "center": true]]),
            ("setVisibleOnAllWorkspaces", [true]),
            ("setWindowBounds", [["x": 200, "y": 120, "width": 640, "height": 440]]),
            ("windowPosition", []),
            ("setWindowPosition", [220, 140]),
            ("windowPosition", []),
            ("setWindowOpacity", [0.5]),
            ("showWindow", []),
            ("focusWindow", []),
            ("windowState", []),
            ("setWindowOpacity", [1]),
            ("hideWindow", []),
            ("windowState", []),
            ("cursorScreenPoint", []),
            ("primaryDisplay", []),
            ("allDisplays", []),
            ("createTray", [template, "PangeaVPN"]),
            ("setTrayToolTip", ["PangeaVPN (Disconnected)"]),
            ("setTrayImage", [connected]),
            ("setTrayMenu", [[["id": "status", "label": "Status", "enabled": false], ["separator": true],
                              ["id": "quit", "label": "Quit", "enabled": true]]]),
            ("trayBounds", []),
            ("registerShortcut", ["CommandOrControl+Alt+Shift+F12"]),
            ("isShortcutRegistered", ["CommandOrControl+Alt+Shift+F12"]),
            ("registerShortcut", ["CommandOrControl+Alt+Shift+F12"]),
            ("unregisterShortcut", ["CommandOrControl+Alt+Shift+F12"]),
            ("isShortcutRegistered", ["CommandOrControl+Alt+Shift+F12"]),
            ("registerShortcut", ["NotAKey+Q"]),
            ("notificationsSupported", []),
            ("fileIcon", [Bundle.main.bundlePath, "normal"]),
            ("fileIcon", ["/Applications", "small"]),
            ("openPath", ["/nonexistent/pangea-selftest"]),
            ("readShortcutLink", ["/tmp/x.lnk"]),
            ("locale", []),
            ("setAppUserModelId", ["com.pangea.pangeavpn"]),
            ("setDockIcon", [dock]),
            ("setDockIcon", [""]),
            ("setDockVisible", [false]),
            ("setDockVisible", [true]),
            ("destroyTray", []),
            ("dockVisible", []),
            ("installSecurityGuards", []),
            ("setApplicationMenu", [[
                ["label": "PangeaVPN", "enabled": true, "submenu": [
                    ["role": "about", "enabled": true], ["separator": true, "enabled": true],
                    ["id": "hide", "label": "Hide Window", "accelerator": "CmdOrCtrl+H", "enabled": true],
                    ["id": "quit", "label": "Quit", "accelerator": "CmdOrCtrl+Q", "enabled": true],
                ]],
                ["label": "Edit", "enabled": true, "submenu": [
                    ["role": "undo", "enabled": true], ["role": "redo", "enabled": true],
                    ["role": "copy", "enabled": true], ["role": "paste", "enabled": true],
                    ["role": "selectAll", "enabled": true],
                ]],
            ]]),
            // setOpenAtLogin is left out: it would add a real login item.
            ("openAtLogin", []),
            ("openedAtLogin", []),
            ("destroyWindow", []),
            ("unknownMethod", []),
        ]
        var results: [[String: Any]] = []
        var i = 0
        func next() {
            guard i < steps.count else {
                finish(results, file: file)
                return
            }
            let (method, args) = steps[i]
            i += 1
            host.run(method, args) { result, error in
                var entry: [String: Any] = ["method": method]
                if let error {
                    entry["ok"] = false
                    entry["error"] = error
                } else {
                    entry["ok"] = true
                    if var s = result as? String, s.hasPrefix("data:") {
                        s = String(s.prefix(40)) + "… (\(s.count) chars)"
                        entry["result"] = s
                    } else if let result {
                        entry["result"] = result
                    }
                }
                results.append(entry)
                // Let the window server settle between calls.
                DispatchQueue.main.asyncAfter(deadline: .now() + 0.15) { next() }
            }
        }
        next()
    }

    private static func finish(_ results: [[String: Any]], file: String) {
        if let data = try? JSONSerialization.data(withJSONObject: results, options: [.prettyPrinted, .sortedKeys]) {
            FileManager.default.createFile(atPath: file, contents: data)
            ShellLog.write("selftest: wrote \(results.count) results to \(file)")
        } else {
            ShellLog.write("selftest: results are not JSON")
        }
        // Quit the way the app does, so the run shows that path finishing;
        // the core's before-quit wait is 3s, so past 10s it is stuck.
        DispatchQueue.global().asyncAfter(deadline: .now() + 10) {
            ShellLog.write("selftest: quit did not finish in 10s; exiting")
            exit(3)
        }
        NSApp.terminate(nil)
    }
}
