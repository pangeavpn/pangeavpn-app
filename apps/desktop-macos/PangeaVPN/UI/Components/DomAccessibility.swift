import AppKit
import SwiftUI

// What a screen reader is told about the presenter's tree. The names and
// the states are the tree's own, as Chromium read them from the page:
// aria-label (in the user's language already: the presenter applies
// data-i18n-aria-label), aria-labelledby and aria-describedby resolved
// through the document, an element's text, a field's <label>, and the
// aria-* states. No string and no rule is restated here; a view only says
// which node it draws.

extension UiNode {
    /// aria-hidden="true" on this element.
    var ariaHidden: Bool { attr("aria-hidden") == "true" }

    /// aria-hidden="true" on this element or on one it is inside.
    var ariaHiddenInTree: Bool {
        var n: UiNode? = self
        while let cur = n {
            if cur.ariaHidden {
                return true
            }
            n = cur.parent
        }
        return false
    }

    /// An aria-* state that reads "true": aria("pressed"), aria("modal").
    func aria(_ state: String) -> Bool { attr("aria-" + state) == "true" }

    /// A toggle button's state: aria-pressed, nil on an element that has
    /// none and so is no toggle.
    var ariaPressed: Bool? {
        switch attr("aria-pressed") {
        case "true": return true
        case "false": return false
        default: return nil
        }
    }

    /// A disclosing button's state: aria-expanded, nil on an element that
    /// has none and so opens nothing.
    var ariaExpanded: Bool? {
        switch attr("aria-expanded") {
        case "true": return true
        case "false": return false
        default: return nil
        }
    }

    /// aria-haspopup with any value but "false": the button opens a menu,
    /// a list or a dialog.
    var ariaHasPopup: Bool {
        guard let value = attr("aria-haspopup") else { return false }
        return value != "false"
    }

    /// The one of its like that is chosen: aria-pressed (a toggle button),
    /// aria-checked (a role="radio" row or chip), aria-selected, or
    /// aria-current (the region in use, the settings section in view).
    var ariaChosen: Bool {
        aria("pressed") || aria("checked") || aria("selected") || aria("current")
    }

    /// <h1> to <h6>, or role="heading".
    var isHeading: Bool {
        attr("role") == "heading" || UiNode.headingTags.contains(tag)
    }

    static let headingTags: Set<String> = ["h1", "h2", "h3", "h4", "h5", "h6"]
    /// Elements whose content is no part of a name: drawings, and form
    /// controls (a <label> wraps its checkbox).
    static let silentTags: Set<String> = ["svg", "input", "select", "textarea", "option", "script", "style"]
    /// Phrases, which run on within their sentence. Anything else is taken
    /// for a block or a cell of its own (the tree carries no CSS display),
    /// and is a space apart from its neighbours.
    static let phraseTags: Set<String> = ["strong", "em", "b", "i", "a", "code", "u"]
    static let formTags: Set<String> = ["input", "select", "textarea"]

    /// Runs of white space as one space, none at the ends, as a page's
    /// text is read.
    static func collapsed(_ text: String) -> String {
        text.split(whereSeparator: { $0.isWhitespace }).joined(separator: " ")
    }

    /// The text a screen reader takes from the element's content: its text
    /// nodes in order, less what is hidden or aria-hidden; a descendant
    /// with an aria-label stands for its own content.
    var accessibleText: String {
        var out = ""
        appendAccessibleText(into: &out)
        return UiNode.collapsed(out)
    }

    func appendAccessibleText(into out: inout String) {
        for c in children {
            if c.isText {
                out += c.text ?? ""
                continue
            }
            if !c.shown || c.ariaHidden || UiNode.silentTags.contains(c.tag) {
                continue
            }
            let gap = UiNode.phraseTags.contains(c.tag) ? "" : " "
            out += gap
            if let label = c.attr("aria-label"), !label.isEmpty {
                out += label
            } else {
                c.appendAccessibleText(into: &out)
            }
            out += gap
        }
    }

    /// aria-label, or else the content's text.
    var labelOrText: String {
        if let label = attr("aria-label"), !label.isEmpty {
            return label
        }
        return accessibleText
    }

    /// The texts of the elements an id list names (aria-labelledby,
    /// aria-describedby), in the list's order. A named element counts
    /// hidden or not, as in a page.
    func referencedText(_ attribute: String) -> String {
        guard let doc, let list = attr(attribute) else { return "" }
        var parts: [String] = []
        for id in list.split(separator: " ") {
            guard let target = doc[String(id)] else { continue }
            let text = target.labelOrText
            if !text.isEmpty {
                parts.append(text)
            }
        }
        return parts.joined(separator: " ")
    }

    /// The <label> of a form control: the one that wraps it, or the one
    /// whose `for` names it, looked for near it (they are never far apart:
    /// a field and its label share a .settings-field or an .option-row).
    var labelElement: UiNode? {
        var ancestor = parent
        var depth = 0
        while let cur = ancestor, depth < 4 {
            if cur.tag == "label" {
                return cur
            }
            if let own = id {
                let named = cur.find({ $0.tag == "label" && $0.attr("for") == own })
                if let hit = named {
                    return hit
                }
            }
            ancestor = cur.parent
            depth += 1
        }
        return nil
    }

    /// The name ARIA gives the element outright: aria-labelledby, else
    /// aria-label. Empty where it has neither.
    var ariaName: String {
        let referenced = referencedText("aria-labelledby")
        if !referenced.isEmpty {
            return referenced
        }
        return attr("aria-label") ?? ""
    }

    /// The accessible name: the ARIA one, then what HTML falls back on: a
    /// form control's <label> and its placeholder, any other element's
    /// text, and the title last.
    var accessibleName: String {
        let named = ariaName
        if !named.isEmpty {
            return named
        }
        if UiNode.formTags.contains(tag) {
            if let label = labelElement {
                let text = label.accessibleText
                if !text.isEmpty {
                    return text
                }
            }
            if let placeholder = attr("placeholder"), !placeholder.isEmpty {
                return placeholder
            }
        } else {
            let text = accessibleText
            if !text.isEmpty {
                return text
            }
        }
        return attr("title") ?? ""
    }

    /// The accessible description: aria-describedby, else the title where
    /// that is not the name already.
    var accessibleDescription: String {
        let referenced = referencedText("aria-describedby")
        if !referenced.isEmpty {
            return referenced
        }
        let title = attr("title") ?? ""
        if title.isEmpty || title == accessibleName {
            return ""
        }
        return title
    }

    /// The politeness of the live region the element is in: aria-live, or
    /// what role="alert" (assertive) and role="status" (polite) imply. Nil
    /// outside one.
    var liveSetting: String? {
        var n: UiNode? = self
        while let cur = n {
            if let live = cur.attr("aria-live") {
                return live == "off" ? nil : live
            }
            let role = cur.attr("role") ?? ""
            if role == "alert" {
                return "assertive"
            }
            if role == "status" {
                return "polite"
            }
            n = cur.parent
        }
        return nil
    }

    /// Has words of its own: an aria-label, or a text node that is not
    /// blank.
    var speaks: Bool {
        if let label = attr("aria-label"), !label.isEmpty {
            return true
        }
        for c in children where c.isText {
            if !UiNode.collapsed(c.text ?? "").isEmpty {
                return true
            }
        }
        return false
    }
}

// MARK: Controls

/// A control of the tree (a <button>, a checkbox), to a screen reader. The
/// shell draws each control itself, from shapes and text, so what it says
/// of itself is a standard control standing in for it: a button, or a
/// switch for a checkbox, with the node's name, its description as the
/// hint, dimmed while the node is disabled, selected while its aria state
/// says it is chosen; a button with aria-pressed is a switch too.
/// Pressing the stand-in is the DOM click. Nothing of the stand-in is
/// drawn or laid out.
///
/// A button with aria-expanded (the menu button, the region picker's, the
/// settings' pickers, the logs' toggle) says collapsed or expanded, which
/// SwiftUI has no way to say of a button: its stand-in is an AppKit
/// element (DomDisclosingElement).
///
/// Which stand-in it is, is decided outside the representation, and each
/// representation is one kind of view. One that chose inside itself (an
/// if between the switch and the button) had the room its parent offered
/// for its frame on macOS 26, not the control's: the header's 30px
/// buttons were 128 and 225px wide to VoiceOver's cursor, past the
/// window's edge. A node is a checkbox or is not for as long as it lives,
/// so the choice never changes under a view.
struct DomControl: ViewModifier {
    let node: UiNode?
    let active: Bool
    let press: () -> Void

    func body(content: Content) -> some View {
        let name = node?.accessibleName ?? ""
        let hint = node?.accessibleDescription ?? ""
        // A checkbox, or a button the page says is pressed or not (the
        // theme, multihop): on or off to VoiceOver, as the renderer's
        // toggle button was. Unpressed, a plain button said nothing of
        // being one.
        let checkbox: Bool? = node?.tag == "input" ? node?.checked : nil
        if let on = checkbox ?? node?.ariaPressed {
            content.accessibilityRepresentation {
                Toggle(isOn: Binding(get: { on }, set: { _ in press() })) {
                    Text(name)
                }
                .disabled(!active)
                .accessibilityHint(Text(hint))
            }
            .domInLayer()
        } else if let expanded = node?.ariaExpanded {
            content.accessibilityRepresentation {
                DomDisclosing(name: name, hint: hint, expanded: expanded, popup: node?.ariaHasPopup ?? false,
                              active: active, press: press)
            }
            .domInLayer()
        } else {
            let chosen = node?.ariaChosen ?? false
            let traits: AccessibilityTraits = chosen ? .isSelected : []
            content.accessibilityRepresentation {
                Button(action: press) {
                    Text(name)
                }
                .disabled(!active)
                .accessibilityAddTraits(traits)
                .accessibilityHint(Text(hint))
            }
            .domInLayer()
        }
    }
}

/// A button that opens or closes something, to a screen reader: AppKit's
/// own element, which can say collapsed or expanded (AXExpanded) where
/// SwiftUI's button cannot. It is the role the renderer gave the same
/// element: a pop-up button where the page says aria-haspopup, a button
/// otherwise. It draws nothing and takes no clicks; as a control's
/// representation it has the control's frame. Read from a probe's tree on
/// macOS 15 and 26: the state follows the node, AXPress reaches press, and
/// a hidden layer takes the element with it.
final class DomDisclosingElement: NSView {
    var name = ""
    var hint = ""
    var expanded = false
    var popup = false
    var active = true
    var press: () -> Void = {}

    override func hitTest(_ point: NSPoint) -> NSView? { nil }

    override func isAccessibilityElement() -> Bool { true }

    override func accessibilityRole() -> NSAccessibility.Role? { popup ? .popUpButton : .button }

    override func accessibilityLabel() -> String? { name }

    override func accessibilityHelp() -> String? { hint.isEmpty ? nil : hint }

    override func isAccessibilityExpanded() -> Bool { expanded }

    override func isAccessibilityEnabled() -> Bool { active }

    override func accessibilityPerformPress() -> Bool {
        guard active else { return false }
        press()
        return true
    }
}

struct DomDisclosing: NSViewRepresentable {
    let name: String
    let hint: String
    let expanded: Bool
    let popup: Bool
    let active: Bool
    let press: () -> Void

    func makeNSView(context: Context) -> DomDisclosingElement {
        let view = DomDisclosingElement()
        view.expanded = expanded
        return view
    }

    func updateNSView(_ view: DomDisclosingElement, context: Context) {
        view.name = name
        view.hint = hint
        view.popup = popup
        view.active = active
        view.press = press
        if view.expanded != expanded {
            view.expanded = expanded
            // What the renderer posted when aria-expanded changed, for a
            // screen reader on the button to say the new state.
            NSAccessibility.post(element: view, notification: NSAccessibility.Notification(rawValue: "AXExpandedChanged"))
        }
    }
}

// MARK: Out of reach

// What the page puts out of a screen reader's reach (aria-hidden, a layer
// under an aria-modal dialog, the closed menu) is hidden, and what it does
// not is left alone: nothing that holds other views is ever said to be not
// hidden.
//
// accessibilityHidden(false) does not leave a view alone. It shows
// everything inside the view, whatever a view further in says, so the one
// false on the window's outer layer (no modal is open) brought back the
// closed menu's items, the map, the click-catchers and every layer under
// the settings or the picker. Read from the accessibility tree of the app
// and of a probe on macOS 15 and 26 (scripts/a11y/macos-ax-survey.swift).
//
// macOS 15 can hide or say nothing (accessibilityHidden(true, isEnabled:)).
// macOS 14 cannot, so there a layer says nothing at all of itself: it
// tells the views inside it, through the environment, and each element
// (a text, a control, a field, a named group) hides itself. A false on an
// element shows nothing it should not: an element holds no other.

enum DomHiding {
    /// macOS 14's way on any macOS: PANGEAVPN_AX_LEGACY_HIDING=1. No
    /// runner has macOS 14, so CI reads the tree this way too and holds
    /// it to the same elements.
    static let legacy = ProcessInfo.processInfo.environment["PANGEAVPN_AX_LEGACY_HIDING"] == "1"

    /// Whether a layer hides what is in it itself.
    static var modern: Bool {
        if #available(macOS 15, *) {
            return !legacy
        }
        return false
    }
}

private struct DomLayerAwayKey: EnvironmentKey {
    static let defaultValue = false
}

extension EnvironmentValues {
    /// A layer this view is in is out of a screen reader's reach
    /// (DomLayerAway).
    var domLayerAway: Bool {
        get { self[DomLayerAwayKey.self] }
        set { self[DomLayerAwayKey.self] = newValue }
    }
}

/// A view that holds others (a screen, the menu's items, the layers under
/// a modal), out of reach while away.
struct DomLayerAway: ViewModifier {
    let away: Bool
    @Environment(\.domLayerAway) private var outer

    func body(content: Content) -> some View {
        if #available(macOS 15, *), !DomHiding.legacy {
            content
                .accessibilityHidden(true, isEnabled: away)
                .environment(\.domLayerAway, away || outer)
        } else {
            content.environment(\.domLayerAway, away || outer)
        }
    }
}

/// One element with nothing of its own to hide (a control, a field, a
/// heading): on macOS 14, out of reach while a layer it is in is. Where a
/// layer hides what is in it, the element is left as it is.
struct DomInLayer: ViewModifier {
    @Environment(\.domLayerAway) private var layerAway

    func body(content: Content) -> some View {
        if DomHiding.modern {
            content
        } else {
            content.accessibilityHidden(layerAway)
        }
    }
}

/// One element (a text, a named image), out of reach while it is away
/// itself or, on macOS 14, a layer it is in is.
struct DomAway: ViewModifier {
    let away: Bool
    @Environment(\.domLayerAway) private var layerAway

    func body(content: Content) -> some View {
        if #available(macOS 15, *), !DomHiding.legacy {
            content.accessibilityHidden(true, isEnabled: away)
        } else {
            content.accessibilityHidden(away || layerAway)
        }
    }
}

// MARK: Groups

/// A part of the page with a role of its own (role="dialog",
/// "alertdialog", "group", "radiogroup"): its views are one group to a
/// screen reader, under the node's ARIA name, its description the hint.
/// A node with no such role is left as it is. Which branch a node takes
/// never changes: its role is fixed in the page.
struct DomGroup: ViewModifier {
    let node: UiNode?
    @Environment(\.domLayerAway) private var layerAway

    static let roles: Set<String> = ["dialog", "alertdialog", "group", "radiogroup"]

    @ViewBuilder
    func body(content: Content) -> some View {
        if let node, DomGroup.roles.contains(node.attr("role") ?? "") {
            // A group holds other views, so it is never said to be hidden
            // or not (see Out of reach): in a layer that is away on macOS
            // 14, where its elements hide themselves, it keeps no name.
            let unsaid = layerAway && !DomHiding.modern
            content
                .accessibilityElement(children: .contain)
                .accessibilityLabel(Text(unsaid ? "" : node.ariaName))
                .accessibilityHint(Text(unsaid ? "" : node.referencedText("aria-describedby")))
        } else {
            content
        }
    }
}

extension View {
    /// An element out of a screen reader's reach while away, and left as
    /// it is otherwise: see Out of reach. Never accessibilityHidden with
    /// a flag, and never on a view that holds others: that is
    /// domLayerAway.
    func domAway(_ away: Bool) -> some View {
        modifier(DomAway(away: away))
    }

    /// An element that goes out of reach with its layer and has nothing
    /// of its own to hide: see DomInLayer.
    func domInLayer() -> some View {
        modifier(DomInLayer())
    }

    /// A view that holds others, out of reach while away: see
    /// DomLayerAway.
    func domLayerAway(_ away: Bool) -> some View {
        modifier(DomLayerAway(away: away))
    }

    /// A control drawn from a node: see DomControl.
    func domControl(_ node: UiNode?, active: Bool, press: @escaping () -> Void) -> some View {
        modifier(DomControl(node: node, active: active, press: press))
    }

    /// A group drawn from a node with a group's role: see DomGroup.
    func domGroup(_ node: UiNode?) -> some View {
        modifier(DomGroup(node: node))
    }

    /// One element that is its node's name, whatever it is drawn from:
    /// role="img" (the brand mark, the hero's chips) is an image with
    /// that name, not the shapes and letters inside it. With no name, or
    /// aria-hidden, it is not there.
    func domNamed(_ node: UiNode?) -> some View {
        let name = node?.accessibleName ?? ""
        let image = node?.attr("role") == "img"
        let traits: AccessibilityTraits = image ? .isImage : []
        return accessibilityElement(children: .ignore)
            .accessibilityLabel(Text(name))
            .accessibilityAddTraits(traits)
            .domAway(name.isEmpty || (node?.ariaHidden ?? true))
    }

    /// Text drawn from a node: a heading where the node is one (<h1> to
    /// <h6>, role="heading").
    func domText(_ node: UiNode?) -> some View {
        let heading = node?.isHeading ?? false
        let traits: AccessibilityTraits = heading ? .isHeader : []
        return accessibilityAddTraits(traits)
            .domInLayer()
    }
}

// MARK: Live regions

/// aria-live, for a screen reader. What the presenter writes into a live
/// region (aria-live, role="status", role="alert": the toasts, the hero's
/// state, the messages under the forms) is read out as it changes, and an
/// alertdialog as it appears, as Chromium did from the same attributes.
/// Only the element whose own words changed is read, not its region.
final class LiveRegions {
    /// What was last read for an element, by nid: a patch that changes an
    /// element's class or state but not its words says nothing.
    private var spoken: [Int64: String] = [:]
    /// The alert dialogs on screen.
    private var dialogs: Set<Int64> = []

    /// One patch, after the document took it. A snapshot is the page as
    /// it stands, and only remembered.
    func observe(_ change: UiChange, window: NSWindow?) {
        if change.replaced {
            spoken.removeAll()
            dialogs.removeAll()
        }
        for nid in change.removed {
            spoken.removeValue(forKey: nid)
            dialogs.remove(nid)
        }
        // A text node that changed is its element's change.
        var changed: [UiNode] = []
        var ids: Set<Int64> = []
        for n in change.nodes {
            let owner: UiNode? = n.isText ? n.parent : n
            guard let element = owner, !ids.contains(element.nid) else { continue }
            ids.insert(element.nid)
            changed.append(element)
        }
        for element in changed {
            if element.attr("role") == "alertdialog" {
                appeared(element, quiet: change.replaced, window: window)
            }
            guard let live = element.liveSetting, element.speaks else { continue }
            let away = element.hiddenInTree || element.ariaHiddenInTree
            let text = away ? "" : element.labelOrText
            if text.isEmpty {
                spoken.removeValue(forKey: element.nid)
                continue
            }
            if spoken[element.nid] == text {
                continue
            }
            spoken[element.nid] = text
            if change.replaced || covered(element, by: ids) {
                continue
            }
            post(text, assertive: live == "assertive", window: window)
        }
    }

    /// True where an element this one is inside changed in the same patch
    /// and has words of its own: its text, which holds this one's, is
    /// what is read.
    private func covered(_ element: UiNode, by ids: Set<Int64>) -> Bool {
        var up = element.parent
        while let cur = up {
            if ids.contains(cur.nid), cur.speaks, cur.liveSetting != nil {
                return true
            }
            up = cur.parent
        }
        return false
    }

    /// role="alertdialog": read once as it comes on screen, its name and
    /// then its description.
    private func appeared(_ dialog: UiNode, quiet: Bool, window: NSWindow?) {
        if dialog.hiddenInTree || dialog.ariaHiddenInTree {
            dialogs.remove(dialog.nid)
            return
        }
        if dialogs.contains(dialog.nid) {
            return
        }
        dialogs.insert(dialog.nid)
        if quiet {
            return
        }
        let name = dialog.ariaName
        let description = dialog.referencedText("aria-describedby")
        let text = description.isEmpty ? name : name + ". " + description
        if !text.isEmpty {
            post(text, assertive: true, window: window)
        }
    }

    private func post(_ text: String, assertive: Bool, window: NSWindow?) {
        guard let window else { return }
        let priority: NSAccessibilityPriorityLevel = assertive ? .high : .medium
        NSAccessibility.post(
            element: window,
            notification: .announcementRequested,
            userInfo: [
                .announcement: text,
                .priority: priority.rawValue,
            ]
        )
    }
}
