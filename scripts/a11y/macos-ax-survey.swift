// What VoiceOver is given: a running app's accessibility tree, read through
// the API VoiceOver reads it with (AXUIElement). The macOS counterpart of
// linux-atspi-survey.py and windows-uia-survey.ps1: it lists the interactive
// elements in the app's windows with the name each one has, the ones without
// a name first.
//
//   swiftc -O scripts/a11y/macos-ax-survey.swift -o ax-survey
//   ./ax-survey <pid> [--label name] [--all] [--enhanced] [--strict] [--min-interactive N]
//   ./ax-survey <pid> --press NAME
//   ./ax-survey <pid> --click NAME [--times N]
//
// --press NAME  press the first element with that name (or that text), as
//               VoiceOver's VO-space does (AXPress), and say what came of it
// --click NAME  click in the middle of that element with the pointer,
//               --times N times, 0.15s apart
// --all       every element, indented, not only the interactive ones
// --attributes  with --all, the names of each element's attributes
// --navigation  walk AXChildrenInNavigationOrder where an element has it
// --enhanced  set AXEnhancedUserInterface on the app first, as VoiceOver does
// --strict    exit 1 when an interactive element has no name, an element
//             that is there to say something (text, an image, an unknown)
//             has neither name nor value, a control's frame runs past its
//             window's side, or there are fewer than --min-interactive
//             interactive elements
//
// The caller needs the Accessibility permission (the first line says whether
// it has it). The menu bar is counted apart: it is AppKit's, and tells a
// window with nothing in it from an API that answers nothing at all.

import ApplicationServices
import Foundation

setvbuf(stdout, nil, _IOLBF, 0)

var label = "app"
var showAll = false
var showAttributes = false
var navigationOrder = false
var enhanced = false
var strict = false
var minInteractive = 0
var target: Int32 = 0
var pressName = ""
var clickName = ""
var clickTimes = 1
var sought: AXUIElement?

let arguments = Array(CommandLine.arguments.dropFirst())
var position = 0
while position < arguments.count {
    let argument = arguments[position]
    if argument == "--all" {
        showAll = true
    } else if argument == "--attributes" {
        showAttributes = true
    } else if argument == "--navigation" {
        navigationOrder = true
    } else if argument == "--enhanced" {
        enhanced = true
    } else if argument == "--strict" {
        strict = true
    } else if argument == "--press", position + 1 < arguments.count {
        position += 1
        pressName = arguments[position]
    } else if argument == "--click", position + 1 < arguments.count {
        position += 1
        clickName = arguments[position]
    } else if argument == "--times", position + 1 < arguments.count {
        position += 1
        clickTimes = Int(arguments[position]) ?? 1
    } else if argument == "--label", position + 1 < arguments.count {
        position += 1
        label = arguments[position]
    } else if argument == "--min-interactive", position + 1 < arguments.count {
        position += 1
        minInteractive = Int(arguments[position]) ?? 0
    } else if let number = Int32(argument) {
        target = number
    }
    position += 1
}
if target <= 0 {
    print("usage: ax-survey <pid> [--label name] [--all] [--enhanced] [--strict] [--min-interactive N]")
    exit(2)
}

let interactiveRoles: Set<String> = [
    "AXButton", "AXTextField", "AXSecureTextField", "AXTextArea", "AXCheckBox", "AXRadioButton",
    "AXPopUpButton", "AXMenuButton", "AXLink", "AXSlider", "AXComboBox", "AXDisclosureTriangle",
    "AXIncrementor", "AXSwitch", "AXToggle",
]

func axValue(_ element: AXUIElement, _ name: String) -> (CFTypeRef?, AXError) {
    var value: CFTypeRef?
    let error = AXUIElementCopyAttributeValue(element, name as CFString, &value)
    return (value, error)
}

func axText(_ element: AXUIElement, _ name: String) -> String {
    let (value, _) = axValue(element, name)
    if let text = value as? String {
        return text
    }
    if let number = value as? NSNumber {
        return number.stringValue
    }
    return ""
}

func axElements(_ element: AXUIElement, _ name: String) -> ([AXUIElement], AXError) {
    let (value, error) = axValue(element, name)
    if let list = value as? [AXUIElement] {
        return (list, error)
    }
    return ([], error)
}

/// The text of the element a control names as its title (a label beside it).
func titleElementText(_ element: AXUIElement) -> String {
    let (value, _) = axValue(element, "AXTitleUIElement")
    guard let value, CFGetTypeID(value) == AXUIElementGetTypeID() else {
        return ""
    }
    let titled = value as! AXUIElement
    let text = axText(titled, "AXValue")
    return text.isEmpty ? axText(titled, "AXTitle") : text
}

/// Where the element is on screen, nil when it does not say.
func axRect(_ element: AXUIElement) -> CGRect? {
    let (value, _) = axValue(element, "AXFrame")
    guard let value, CFGetTypeID(value) == AXValueGetTypeID() else {
        return nil
    }
    var rect = CGRect.zero
    guard AXValueGetValue(value as! AXValue, .cgRect, &rect) else {
        return nil
    }
    return rect
}

/// The same for --all: "x,y WxH".
func axFrame(_ element: AXUIElement) -> String {
    guard let rect = axRect(element) else {
        return ""
    }
    // An element that is nowhere has a null rectangle, whose origin is
    // infinite: Int() of that traps.
    func whole(_ number: CGFloat) -> String {
        number.isFinite && abs(number) < 1e9 ? String(Int(number.rounded())) : "?"
    }
    return "\(whole(rect.origin.x)),\(whole(rect.origin.y)) \(whole(rect.size.width))x\(whole(rect.size.height))"
}

func oneLine(_ text: String) -> String {
    let flat = text.split(whereSeparator: { $0.isNewline }).joined(separator: " ")
    return flat.count > 70 ? String(flat.prefix(70)) + "…" : flat
}

var total = 0
var interactiveCount = 0
var listed: [String] = []
var unnamed: [String] = []
var silent: [String] = []
var astray: [String] = []
var windowFrame: CGRect?
/// Roles that are there to say something: one with no name and no value is
/// a thing the app meant to hide, or an empty line of text.
let speakingRoles: Set<String> = ["AXUnknown", "AXStaticText", "AXImage"]
var failures: [Int32: Int] = [:]
var roles: Set<String> = []

func walk(_ element: AXUIElement, _ depth: Int) {
    if total >= 5000 || depth > 80 {
        return
    }
    total += 1
    let role = axText(element, "AXRole")
    let subrole = axText(element, "AXSubrole")
    roles.insert(role)
    var name = axText(element, "AXDescription")
    if name.isEmpty {
        name = axText(element, "AXTitle")
    }
    if name.isEmpty {
        name = titleElementText(element)
    }
    let (rawValue, _) = axValue(element, "AXValue")
    let value = axText(element, "AXValue")
    let isInteractive = interactiveRoles.contains(role)
    let wanted = pressName.isEmpty ? clickName : pressName
    if sought == nil, !wanted.isEmpty, name == wanted || value == wanted {
        sought = element
    }
    if speakingRoles.contains(role), name.isEmpty, value.isEmpty, depth > 0 {
        silent.append("\(role)  [\(axFrame(element))]")
    }
    // A control's frame is where VoiceOver draws its cursor and where a
    // click through it lands. One that runs past the window's side is not
    // the control's own (a list may run past the bottom, scrolled).
    if isInteractive, let window = windowFrame, let rect = axRect(element), !rect.isNull, !rect.isInfinite,
       rect.minX < window.minX - 2 || rect.maxX > window.maxX + 2 {
        astray.append("\(role)  '\(oneLine(name))'  [\(axFrame(element))]")
    }
    if isInteractive || showAll {
        let pad = showAll ? String(repeating: "  ", count: min(depth, 30)) : "     "
        var line = "\(pad)\(role)"
        if !subrole.isEmpty {
            line += "/\(subrole)"
        }
        line += "  '\(oneLine(name))'"
        if !value.isEmpty {
            // A number is a state (a switch's 1 or 0), which VoiceOver
            // speaks as on or off; text is read out as it is.
            line += rawValue is NSNumber ? "  value \(value)" : "  value '\(oneLine(value))'"
        }
        // The states VoiceOver speaks after the name. A 0 counts only
        // from an element that lists the attribute: the link inside a
        // text answers 0 to anything it is asked, and would be collapsed,
        // disabled and not hidden. (A 1 for AXSelected is taken as it
        // comes: SwiftUI's elements answer it without listing it.)
        var names: CFArray?
        let attributes = AXUIElementCopyAttributeNames(element, &names) == .success ? (names as? [String] ?? []) : []
        if axText(element, "AXSelected") == "1" {
            line += "  selected"
        }
        if attributes.contains("AXExpanded") {
            line += axText(element, "AXExpanded") == "1" ? "  expanded" : "  collapsed"
        }
        if attributes.contains("AXEnabled"), axText(element, "AXEnabled") == "0" {
            line += "  disabled"
        }
        if showAll {
            line += "  [\(axFrame(element))]"
            if attributes.contains("AXHidden") {
                line += "  hidden=\(axText(element, "AXHidden"))"
            }
            if showAttributes {
                line += "  {\(attributes.joined(separator: " "))}"
            }
        }
        if isInteractive {
            interactiveCount += 1
            if name.isEmpty {
                unnamed.append(line)
            }
        }
        listed.append(line)
    }
    var (children, error) = axElements(element, "AXChildren")
    if navigationOrder {
        let (ordered, orderedError) = axElements(element, "AXChildrenInNavigationOrder")
        if orderedError == .success {
            children = ordered
            error = orderedError
        }
    }
    if error != .success && error != .noValue && error != .attributeUnsupported {
        failures[error.rawValue, default: 0] += 1
    }
    for child in children {
        walk(child, depth + 1)
    }
}

print("trusted for accessibility: \(AXIsProcessTrusted())")
let app = AXUIElementCreateApplication(target)
AXUIElementSetMessagingTimeout(app, 5)
if enhanced {
    let set = AXUIElementSetAttributeValue(app, "AXEnhancedUserInterface" as CFString, kCFBooleanTrue)
    print("AXEnhancedUserInterface set: error \(set.rawValue)")
    Thread.sleep(forTimeInterval: 1.5)
}

var menuItems = 0
let (menuBar, menuError) = axValue(app, "AXMenuBar")
if let menuBar, CFGetTypeID(menuBar) == AXUIElementGetTypeID() {
    menuItems = axElements(menuBar as! AXUIElement, "AXChildren").0.count
}
let (windows, windowsError) = axElements(app, "AXWindows")
print("== \(label): \(windows.count) window(s) (error \(windowsError.rawValue)), menu bar of \(menuItems) (error \(menuError.rawValue))")
for window in windows {
    let before = total
    windowFrame = axRect(window)
    walk(window, 0)
    print("   window '\(axText(window, "AXTitle"))': \(total - before - 1) elements in it")
}

if !pressName.isEmpty || !clickName.isEmpty {
    let wanted = pressName.isEmpty ? clickName : pressName
    guard let element = sought else {
        print("== \(label): no element named '\(wanted)'")
        exit(3)
    }
    if !pressName.isEmpty {
        let error = AXUIElementPerformAction(element, "AXPress" as CFString)
        print("== \(label): pressed '\(wanted)' (\(axText(element, "AXRole"))): error \(error.rawValue)")
        exit(error == .success ? 0 : 3)
    }
    guard let rect = axRect(element), !rect.isNull, !rect.isInfinite else {
        print("== \(label): '\(wanted)' does not say where it is")
        exit(3)
    }
    // The accessibility API and the pointer's events share a space: the
    // main display's, from its top left.
    let point = CGPoint(x: rect.midX, y: rect.midY)
    let source = CGEventSource(stateID: .hidSystemState)
    CGEvent(mouseEventSource: source, mouseType: .mouseMoved, mouseCursorPosition: point, mouseButton: .left)?.post(tap: .cghidEventTap)
    Thread.sleep(forTimeInterval: 0.2)
    for _ in 0..<clickTimes {
        for type in [CGEventType.leftMouseDown, CGEventType.leftMouseUp] {
            let event = CGEvent(mouseEventSource: source, mouseType: type, mouseCursorPosition: point, mouseButton: .left)
            event?.setIntegerValueField(.mouseEventClickState, value: 1)
            event?.post(tap: .cghidEventTap)
            Thread.sleep(forTimeInterval: 0.03)
        }
        Thread.sleep(forTimeInterval: 0.15)
    }
    print("== \(label): clicked '\(wanted)' (\(axText(element, "AXRole"))) \(clickTimes) time(s) at \(Int(point.x)),\(Int(point.y))")
    exit(0)
}

if !unnamed.isEmpty {
    print("   UNNAMED interactive elements:")
    for line in unnamed {
        print("   !\(line)")
    }
}
if !silent.isEmpty {
    print("   elements with NOTHING TO SAY (no name, no value):")
    for line in silent {
        print("   ! \(line)")
    }
}
if !astray.isEmpty {
    print("   controls whose frame runs PAST THE WINDOW's side:")
    for line in astray {
        print("   ! \(line)")
    }
}
for line in listed.prefix(400) {
    print(line)
}
if !failures.isEmpty {
    print("   AXChildren errors: \(failures.map { "\($0.key) x\($0.value)" }.sorted().joined(separator: ", "))")
}
print("   roles in the tree: \(roles.filter { !$0.isEmpty }.sorted().joined(separator: ", "))")
print("== \(label): \(total) elements, \(interactiveCount) interactive, \(unnamed.count) unnamed, \(silent.count) with nothing to say, \(astray.count) past the window")

if strict {
    if !unnamed.isEmpty {
        print("FAILED: \(unnamed.count) interactive element(s) without a name")
        exit(1)
    }
    if !silent.isEmpty {
        print("FAILED: \(silent.count) element(s) with nothing to say: something meant to be hidden is not, or a text is empty")
        exit(1)
    }
    if !astray.isEmpty {
        print("FAILED: \(astray.count) control(s) whose frame runs past the window's side")
        exit(1)
    }
    if interactiveCount < minInteractive {
        print("FAILED: \(interactiveCount) interactive element(s), fewer than \(minInteractive): the tree was not read")
        exit(1)
    }
}
exit(0)
