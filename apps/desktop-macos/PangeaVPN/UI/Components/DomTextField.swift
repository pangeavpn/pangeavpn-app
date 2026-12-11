import AppKit
import SwiftUI

/// An <input> of the tree as a plain SwiftUI field. Typing sends the DOM
/// input event (the presenter may rewrite the value, as index.ts's token
/// formatter does, and the field follows it); Return sends keydown Enter;
/// focus requests from the presenter (focus()/select()) arrive through
/// the FocusBridge.
struct DomTextField: View {
    let node: UiNode
    let font: NSFont
    var color: Color
    var placeholderColor: Color
    var alignment: TextAlignment = .center
    var tracking: CGFloat = 0
    var secure = false

    @Environment(UiSession.self) private var session
    @Environment(FocusBridge.self) private var focusBridge
    @FocusState private var focused: Bool
    @State private var text = ""

    private var maxLength: Int? { node.attr("maxlength").flatMap { Int($0) } }

    private var placeholderAlignment: Alignment {
        switch alignment {
        case .center: .center
        case .trailing: .trailing
        default: .leading
        }
    }

    var body: some View {
        // The placeholder is drawn under the field, not as its prompt: a
        // plain TextField draws its prompt in the system placeholder colour
        // whatever colour the prompt's Text asks for.
        Group {
            // The field has no title of its own (a plain field would draw
            // it as its prompt): a screen reader is given the node's name
            // (aria-label, its <label>, or the placeholder) and, as the
            // hint, what aria-describedby names.
            if secure {
                SecureField("", text: $text)
                    .accessibilityLabel(Text(node.accessibleName))
                    .accessibilityHint(Text(node.accessibleDescription))
                    .domInLayer()
            } else {
                TextField("", text: $text)
                    .accessibilityLabel(Text(node.accessibleName))
                    .accessibilityHint(Text(node.accessibleDescription))
                    .domInLayer()
            }
        }
        .background(alignment: placeholderAlignment) {
            if text.isEmpty, let placeholder = node.attr("placeholder"), !placeholder.isEmpty {
                Text(placeholder)
                    .font(Font(font as CTFont))
                    .tracking(tracking)
                    .foregroundStyle(placeholderColor)
                    .multilineTextAlignment(alignment)
                    .lineLimit(1)
                    .allowsHitTesting(false)
                    // The field's own business, not a text beside it.
                    .accessibilityHidden(true)
            }
        }
        .textFieldStyle(.plain)
        .font(Font(font as CTFont))
        .tracking(tracking)
        .foregroundStyle(color)
        .multilineTextAlignment(alignment)
        .autocorrectionDisabled(true)
        .disabled(node.disabled)
        .focused($focused)
        .onAppear {
            text = node.value ?? ""
            if focusBridge.target == node.id {
                focused = true
            }
        }
        .onChange(of: node.value ?? "") { _, next in
            if next != text {
                text = next
            }
        }
        .onChange(of: text) { _, next in
            var value = next
            if let maxLength, value.count > maxLength {
                value = String(value.prefix(maxLength))
                text = value
                return
            }
            if value != (node.value ?? "") {
                session.input(node, value: value, selectionStart: (value as NSString).length)
            }
        }
        .onSubmit {
            session.keyDown(node, key: "Enter")
        }
        .onChange(of: focused) { _, isFocused in
            if isFocused {
                session.focus(node)
            }
        }
        .onChange(of: focusBridge.serial) { _, _ in
            guard focusBridge.target != nil, focusBridge.target == node.id else { return }
            focused = true
            if focusBridge.selectAll {
                // The field editor takes first responder on the next pass.
                DispatchQueue.main.async {
                    NSApp.sendAction(#selector(NSText.selectAll(_:)), to: nil, from: nil)
                }
            }
        }
    }
}
