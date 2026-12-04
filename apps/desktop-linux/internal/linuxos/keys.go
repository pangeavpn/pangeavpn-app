package linuxos

// domKeys maps X keysym names (gdk_keyval_name) to KeyboardEvent.key.
var domKeys = map[string]string{
	"Return": "Enter", "KP_Enter": "Enter", "ISO_Enter": "Enter",
	"Escape": "Escape", "Tab": "Tab", "ISO_Left_Tab": "Tab",
	"BackSpace": "Backspace", "Delete": "Delete", "KP_Delete": "Delete", "Insert": "Insert",
	"Up": "ArrowUp", "Down": "ArrowDown", "Left": "ArrowLeft", "Right": "ArrowRight",
	"KP_Up": "ArrowUp", "KP_Down": "ArrowDown", "KP_Left": "ArrowLeft", "KP_Right": "ArrowRight",
	"Home": "Home", "End": "End", "KP_Home": "Home", "KP_End": "End",
	"Page_Up": "PageUp", "Page_Down": "PageDown", "KP_Page_Up": "PageUp", "KP_Page_Down": "PageDown",
	"space": " ", "KP_Space": " ",
	"Shift_L": "Shift", "Shift_R": "Shift", "Control_L": "Control", "Control_R": "Control",
	"Alt_L": "Alt", "Alt_R": "Alt", "Meta_L": "Meta", "Meta_R": "Meta", "Super_L": "Meta", "Super_R": "Meta",
	"Caps_Lock": "CapsLock", "Menu": "ContextMenu",
}

// DOMKey is KeyboardEvent.key for a key press: name is the keysym's name
// and r the character it types (0 for none). Unknown keys give "".
func DOMKey(name string, r rune) string {
	if k, ok := domKeys[name]; ok {
		return k
	}
	if len(name) >= 2 && len(name) <= 3 && name[0] == 'F' && name[1] >= '1' && name[1] <= '9' {
		return name
	}
	if r >= 0x20 && r != 0x7f {
		return string(r)
	}
	return ""
}
