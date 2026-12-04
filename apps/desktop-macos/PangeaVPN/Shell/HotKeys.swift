import Carbon.HIToolbox
import Foundation

/// Electron accelerator strings ("CommandOrControl+Alt+Shift+F12") as a
/// Carbon virtual key code and modifier mask for RegisterEventHotKey.
enum Accelerator {
    static func parse(_ accelerator: String) -> (keyCode: UInt32, modifiers: UInt32)? {
        var parts = accelerator.components(separatedBy: "+")
        // "Plus" is the key; a trailing "+" (as in "Cmd++") is too.
        if accelerator.hasSuffix("++") || accelerator == "+" {
            parts = Array(parts.dropLast(2)) + ["Plus"]
        }
        var mods: UInt32 = 0
        var key: UInt32?
        for raw in parts where !raw.isEmpty {
            switch raw.lowercased() {
            case "commandorcontrol", "cmdorctrl", "command", "cmd", "super", "meta":
                mods |= UInt32(cmdKey)
            case "control", "ctrl":
                mods |= UInt32(controlKey)
            case "alt", "option", "altgr":
                mods |= UInt32(optionKey)
            case "shift":
                mods |= UInt32(shiftKey)
            default:
                guard key == nil, let code = keyCode(raw) else { return nil }
                key = code
            }
        }
        guard let key else { return nil }
        return (key, mods)
    }

    private static let letters: [Character: Int] = [
        "A": kVK_ANSI_A, "B": kVK_ANSI_B, "C": kVK_ANSI_C, "D": kVK_ANSI_D, "E": kVK_ANSI_E,
        "F": kVK_ANSI_F, "G": kVK_ANSI_G, "H": kVK_ANSI_H, "I": kVK_ANSI_I, "J": kVK_ANSI_J,
        "K": kVK_ANSI_K, "L": kVK_ANSI_L, "M": kVK_ANSI_M, "N": kVK_ANSI_N, "O": kVK_ANSI_O,
        "P": kVK_ANSI_P, "Q": kVK_ANSI_Q, "R": kVK_ANSI_R, "S": kVK_ANSI_S, "T": kVK_ANSI_T,
        "U": kVK_ANSI_U, "V": kVK_ANSI_V, "W": kVK_ANSI_W, "X": kVK_ANSI_X, "Y": kVK_ANSI_Y,
        "Z": kVK_ANSI_Z,
        "0": kVK_ANSI_0, "1": kVK_ANSI_1, "2": kVK_ANSI_2, "3": kVK_ANSI_3, "4": kVK_ANSI_4,
        "5": kVK_ANSI_5, "6": kVK_ANSI_6, "7": kVK_ANSI_7, "8": kVK_ANSI_8, "9": kVK_ANSI_9,
        ";": kVK_ANSI_Semicolon, "=": kVK_ANSI_Equal, ",": kVK_ANSI_Comma, "-": kVK_ANSI_Minus,
        ".": kVK_ANSI_Period, "/": kVK_ANSI_Slash, "`": kVK_ANSI_Grave, "[": kVK_ANSI_LeftBracket,
        "\\": kVK_ANSI_Backslash, "]": kVK_ANSI_RightBracket, "'": kVK_ANSI_Quote,
    ]

    private static let named: [String: Int] = [
        "f1": kVK_F1, "f2": kVK_F2, "f3": kVK_F3, "f4": kVK_F4, "f5": kVK_F5, "f6": kVK_F6,
        "f7": kVK_F7, "f8": kVK_F8, "f9": kVK_F9, "f10": kVK_F10, "f11": kVK_F11, "f12": kVK_F12,
        "f13": kVK_F13, "f14": kVK_F14, "f15": kVK_F15, "f16": kVK_F16, "f17": kVK_F17,
        "f18": kVK_F18, "f19": kVK_F19, "f20": kVK_F20,
        "space": kVK_Space, "tab": kVK_Tab, "return": kVK_Return, "enter": kVK_Return,
        "escape": kVK_Escape, "esc": kVK_Escape, "backspace": kVK_Delete, "delete": kVK_ForwardDelete,
        "insert": kVK_Help, "home": kVK_Home, "end": kVK_End, "pageup": kVK_PageUp, "pagedown": kVK_PageDown,
        "up": kVK_UpArrow, "down": kVK_DownArrow, "left": kVK_LeftArrow, "right": kVK_RightArrow,
        "plus": kVK_ANSI_Equal, "capslock": kVK_CapsLock,
        "volumeup": kVK_VolumeUp, "volumedown": kVK_VolumeDown, "volumemute": kVK_Mute,
        "num0": kVK_ANSI_Keypad0, "num1": kVK_ANSI_Keypad1, "num2": kVK_ANSI_Keypad2,
        "num3": kVK_ANSI_Keypad3, "num4": kVK_ANSI_Keypad4, "num5": kVK_ANSI_Keypad5,
        "num6": kVK_ANSI_Keypad6, "num7": kVK_ANSI_Keypad7, "num8": kVK_ANSI_Keypad8,
        "num9": kVK_ANSI_Keypad9, "numdec": kVK_ANSI_KeypadDecimal, "numadd": kVK_ANSI_KeypadPlus,
        "numsub": kVK_ANSI_KeypadMinus, "nummult": kVK_ANSI_KeypadMultiply, "numdiv": kVK_ANSI_KeypadDivide,
    ]

    private static func keyCode(_ raw: String) -> UInt32? {
        if raw.count == 1, let ch = raw.uppercased().first, let code = letters[ch] {
            return UInt32(code)
        }
        if let code = named[raw.lowercased()] {
            return UInt32(code)
        }
        return nil
    }
}

/// Global shortcuts through Carbon's RegisterEventHotKey, which needs no
/// accessibility permission (unlike an NSEvent global monitor). One
/// application-level handler dispatches every hot key by its id.
final class HotKeys {
    static let shared = HotKeys()

    private var refs: [String: EventHotKeyRef] = [:]
    private var names: [UInt32: String] = [:]
    private var ids: [String: UInt32] = [:]
    private var nextId: UInt32 = 1
    private var handlerInstalled = false
    /// Called on the main thread with the accelerator that fired.
    var onFire: ((String) -> Void)?

    // 'PNGA'
    private let signature: OSType = 0x504E_4741

    private func installHandler() {
        if handlerInstalled {
            return
        }
        var spec = EventTypeSpec(eventClass: OSType(kEventClassKeyboard), eventKind: UInt32(kEventHotKeyPressed))
        let status = InstallEventHandler(GetApplicationEventTarget(), { _, event, _ -> OSStatus in
            guard let event else { return OSStatus(eventNotHandledErr) }
            var hk = EventHotKeyID()
            let err = GetEventParameter(
                event,
                EventParamName(kEventParamDirectObject),
                EventParamType(typeEventHotKeyID),
                nil,
                MemoryLayout<EventHotKeyID>.size,
                nil,
                &hk
            )
            if err != 0 {
                return err
            }
            let id = hk.id
            DispatchQueue.main.async {
                HotKeys.shared.fire(id)
            }
            return 0
        }, 1, &spec, nil, nil)
        handlerInstalled = status == 0
        if status != 0 {
            ShellLog.write("hotkeys: InstallEventHandler failed \(status)")
        }
    }

    private func fire(_ id: UInt32) {
        if let accel = names[id] {
            onFire?(accel)
        }
    }

    /// globalShortcut.register: false when already registered, unparsable,
    /// or taken by another app.
    func register(_ accelerator: String) -> Bool {
        if refs[accelerator] != nil {
            return false
        }
        guard let parsed = Accelerator.parse(accelerator) else {
            ShellLog.write("hotkeys: cannot parse \(accelerator)")
            return false
        }
        installHandler()
        let id = nextId
        nextId += 1
        var ref: EventHotKeyRef?
        let hk = EventHotKeyID(signature: signature, id: id)
        let status = RegisterEventHotKey(parsed.keyCode, parsed.modifiers, hk, GetApplicationEventTarget(), 0, &ref)
        guard status == 0, let ref else {
            ShellLog.write("hotkeys: RegisterEventHotKey(\(accelerator)) failed \(status)")
            return false
        }
        refs[accelerator] = ref
        names[id] = accelerator
        ids[accelerator] = id
        return true
    }

    func unregister(_ accelerator: String) {
        if let ref = refs.removeValue(forKey: accelerator) {
            UnregisterEventHotKey(ref)
        }
        if let id = ids.removeValue(forKey: accelerator) {
            names.removeValue(forKey: id)
        }
    }

    func isRegistered(_ accelerator: String) -> Bool { refs[accelerator] != nil }

    func unregisterAll() {
        for accel in Array(refs.keys) {
            unregister(accel)
        }
    }
}
