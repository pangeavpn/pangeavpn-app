package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/view"

// src/renderer/flags.ts -> daemon/internal/clientkit/view/flags.go
func init() {
	registerPure("renderer/flags.hasFlag", func(a []any) (any, error) {
		return view.HasFlag(str(a, 0)), nil
	})
	registerPure("renderer/flags.flagMarkup", func(a []any) (any, error) {
		return map[string]any{"viewBox": view.FlagViewBox, "markup": view.FlagMarkup(str(a, 0))}, nil
	})
}
