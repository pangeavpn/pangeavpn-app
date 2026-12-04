package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/view"

// src/renderer/accentThemes.ts -> daemon/internal/clientkit/view/accent_themes.go
func init() {
	registerPure("renderer/accentThemes.constants", func([]any) (any, error) {
		themes := []any{}
		for _, theme := range view.AccentThemes {
			themes = append(themes, map[string]any{"name": theme.Name, "rgb": theme.RGB, "hover": theme.Hover})
		}
		return map[string]any{"themes": themes, "ACCENT_NAMES": view.AccentNames(), "DEFAULT_ACCENT": view.DefaultAccent}, nil
	})
	registerPure("renderer/accentThemes.isAccentName", func(a []any) (any, error) {
		return view.IsAccentName(arg(a, 0)), nil
	})
	registerPure("renderer/accentThemes.resolveAccent", func(a []any) (any, error) {
		return view.ResolveAccent(arg(a, 0)), nil
	})
	registerPure("renderer/accentThemes.swatchColor", func(a []any) (any, error) {
		return view.SwatchColor(str(a, 0)), nil
	})
}
