// Package linuxos holds the parts of the Linux host that need neither GTK
// nor a D-Bus connection: Electron accelerator parsing, the locale
// app.getLocale() reported, xdg-open for shell.openExternal/openPath,
// desktop-file and icon helpers. It builds and tests anywhere.
package linuxos

import (
	"fmt"
	"strings"
)

// Modifier bits, as X11's state masks name them.
const (
	ModShift   = 1 << 0
	ModControl = 1 << 2
	ModAlt     = 1 << 3 // Mod1
	ModSuper   = 1 << 6 // Mod4
)

// Accelerator is an Electron accelerator ("CommandOrControl+Alt+Shift+F12")
// resolved for Linux: modifier bits and the X keysym name of the key.
type Accelerator struct {
	Mods   uint
	Keysym string
}

// keysyms maps Electron key codes (lower-cased) to X keysym names
// (/usr/include/X11/keysymdef.h without the XK_ prefix).
var keysyms = map[string]string{
	"plus": "plus", "space": "space", "tab": "Tab", "capslock": "Caps_Lock",
	"numlock": "Num_Lock", "scrolllock": "Scroll_Lock", "backspace": "BackSpace",
	"delete": "Delete", "insert": "Insert", "return": "Return", "enter": "Return",
	"up": "Up", "down": "Down", "left": "Left", "right": "Right",
	"home": "Home", "end": "End", "pageup": "Page_Up", "pagedown": "Page_Down",
	"escape": "Escape", "esc": "Escape", "printscreen": "Print",
	"volumeup": "XF86AudioRaiseVolume", "volumedown": "XF86AudioLowerVolume",
	"volumemute": "XF86AudioMute", "medianexttrack": "XF86AudioNext",
	"mediaprevioustrack": "XF86AudioPrev", "mediastop": "XF86AudioStop",
	"mediaplaypause": "XF86AudioPlay",
	"numdec":         "KP_Decimal", "numadd": "KP_Add", "numsub": "KP_Subtract",
	"nummult": "KP_Multiply", "numdiv": "KP_Divide",
	")": "parenright", "!": "exclam", "@": "at", "#": "numbersign", "$": "dollar",
	"%": "percent", "^": "asciicircum", "&": "ampersand", "*": "asterisk",
	"(": "parenleft", ":": "colon", ";": "semicolon", "<": "less", "=": "equal",
	">": "greater", "?": "question", "_": "underscore", "-": "minus", ",": "comma",
	".": "period", "/": "slash", "`": "grave", "~": "asciitilde", "[": "bracketleft",
	"{": "braceleft", "\\": "backslash", "|": "bar", "]": "bracketright",
	"}": "braceright", "'": "apostrophe", "\"": "quotedbl",
}

// ParseAccelerator reads an Electron accelerator as Electron did on Linux:
// Command/Cmd and CommandOrControl/CmdOrCtrl are Control, Super/Meta is the
// Super key, Option is Alt.
func ParseAccelerator(acc string) (Accelerator, error) {
	var a Accelerator
	parts := strings.Split(acc, "+")
	// "Ctrl++" ends with an empty part for the plus key.
	if strings.HasSuffix(acc, "++") {
		parts = append(parts[:len(parts)-2], "Plus")
	}
	if len(parts) == 0 || strings.TrimSpace(acc) == "" {
		return a, fmt.Errorf("linuxos: empty accelerator")
	}
	for i, raw := range parts {
		p := strings.ToLower(strings.TrimSpace(raw))
		last := i == len(parts)-1
		switch p {
		case "command", "cmd", "commandorcontrol", "cmdorctrl", "control", "ctrl":
			a.Mods |= ModControl
			continue
		case "alt", "option", "altgr":
			a.Mods |= ModAlt
			continue
		case "shift":
			a.Mods |= ModShift
			continue
		case "super", "meta":
			a.Mods |= ModSuper
			continue
		}
		if !last {
			return a, fmt.Errorf("linuxos: %q: %q is not a modifier", acc, raw)
		}
		key, err := keysymOf(strings.TrimSpace(raw))
		if err != nil {
			return a, fmt.Errorf("linuxos: %q: %w", acc, err)
		}
		a.Keysym = key
	}
	if a.Keysym == "" {
		return a, fmt.Errorf("linuxos: %q has no key", acc)
	}
	return a, nil
}

func keysymOf(key string) (string, error) {
	lower := strings.ToLower(key)
	if k, ok := keysyms[lower]; ok {
		return k, nil
	}
	switch {
	case len(key) == 1 && (key[0] >= 'a' && key[0] <= 'z' || key[0] >= 'A' && key[0] <= 'Z'):
		return lower, nil
	case len(key) == 1 && key[0] >= '0' && key[0] <= '9':
		return key, nil
	case len(lower) >= 2 && lower[0] == 'f' && isDigits(lower[1:]):
		n := atoi(lower[1:])
		if n >= 1 && n <= 24 {
			return "F" + lower[1:], nil
		}
	case strings.HasPrefix(lower, "num") && len(lower) == 4 && lower[3] >= '0' && lower[3] <= '9':
		return "KP_" + lower[3:], nil
	}
	return "", fmt.Errorf("unknown key %q", key)
}

func isDigits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return s != ""
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n
}

// PortalTrigger is the accelerator in the XDG shortcuts format the
// GlobalShortcuts portal takes as preferred_trigger: "CTRL+ALT+SHIFT+F12".
func (a Accelerator) PortalTrigger() string {
	var parts []string
	if a.Mods&ModControl != 0 {
		parts = append(parts, "CTRL")
	}
	if a.Mods&ModAlt != 0 {
		parts = append(parts, "ALT")
	}
	if a.Mods&ModShift != 0 {
		parts = append(parts, "SHIFT")
	}
	if a.Mods&ModSuper != 0 {
		parts = append(parts, "LOGO")
	}
	return strings.Join(append(parts, a.Keysym), "+")
}

// ShortcutID is a stable portal shortcut id for an accelerator.
func ShortcutID(acc string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(acc) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return "pangeavpn-" + b.String()
}
