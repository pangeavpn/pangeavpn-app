package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/view"

// src/renderer/regionStyles.ts -> daemon/internal/clientkit/view/region_styles.go
func init() {
	registerPure("renderer/regionStyles.constants", func([]any) (any, error) {
		return map[string]any{"REGION_STYLES": view.RegionStyles, "DEFAULT_REGION_STYLE": view.DefaultRegionStyle}, nil
	})
	registerPure("renderer/regionStyles.isRegionStyle", func(a []any) (any, error) {
		return view.IsRegionStyle(arg(a, 0)), nil
	})
	registerPure("renderer/regionStyles.resolveRegionStyle", func(a []any) (any, error) {
		return view.ResolveRegionStyle(arg(a, 0)), nil
	})
	registerPure("renderer/regionStyles.pickerAlwaysReachable", func(a []any) (any, error) {
		return view.PickerAlwaysReachable(str(a, 0)), nil
	})
}
