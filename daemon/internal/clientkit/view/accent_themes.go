package view

// Port of src/renderer/accentThemes.ts.

// AccentTheme is one accent preset. Single source of truth for the accent:
// the stylesheet keeps only the per-theme alphas, deriving every accent
// shade from RGB.
type AccentTheme struct {
	Name string
	// RGB is a space-separated triple, "195 86 43".
	RGB   string
	Hover string
}

// AccentThemes lists the presets in their shipped order.
var AccentThemes = []AccentTheme{
	{Name: "terra", RGB: "195 86 43", Hover: "#a84a25"},
	{Name: "purple", RGB: "132 81 201", Hover: "#6f41b0"},
	{Name: "ocean", RGB: "43 123 195", Hover: "#226499"},
	{Name: "emerald", RGB: "38 128 79", Hover: "#1d6a40"},
	{Name: "rose", RGB: "195 43 94", Hover: "#a32450"},
}

// DefaultAccent is the accent of a fresh install.
const DefaultAccent = "terra"

// AccentNames is the preset names in order (TS: ACCENT_NAMES).
func AccentNames() []string {
	names := make([]string, len(AccentThemes))
	for i, theme := range AccentThemes {
		names[i] = theme.Name
	}
	return names
}

func accentTheme(name string) (AccentTheme, bool) {
	for _, theme := range AccentThemes {
		if theme.Name == name {
			return theme, true
		}
	}
	return AccentTheme{}, false
}

// IsAccentName reports whether value is a shipped preset name. value is
// untrusted: anything that is not one of those strings is false.
func IsAccentName(value any) bool {
	name, ok := value.(string)
	if !ok {
		return false
	}
	_, ok = accentTheme(name)
	return ok
}

// ResolveAccent reads a stored accent (a string, or nil when none was
// stored), falling back to the default for missing or corrupt values.
func ResolveAccent(stored any) string {
	if IsAccentName(stored) {
		return stored.(string)
	}
	return DefaultAccent
}

// SwatchColor renders a preset as a CSS colour for its swatch button.
func SwatchColor(name string) string {
	theme, _ := accentTheme(name)
	return "rgb(" + theme.RGB + ")"
}
