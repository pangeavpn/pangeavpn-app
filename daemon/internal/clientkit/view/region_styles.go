package view

// Port of src/renderer/regionStyles.ts.

import "slices"

// RegionStyles are the layouts for the region list (hero slots and the full
// picker), chosen under Settings → Appearance, in settings order. In the
// Electron renderer the name lands on html[data-region-style] and the
// stylesheet keys each layout off it, "classic" being the unscoped base styles.
var RegionStyles = []string{"tiles", "classic", "ledger", "chips", "sheet", "poster", "drawer"}

// DefaultRegionStyle leads the settings list.
const DefaultRegionStyle = "tiles"

// IsRegionStyle reports whether value is a shipped style name. value is
// untrusted: anything that is not one of those strings is false.
func IsRegionStyle(value any) bool {
	name, ok := value.(string)
	return ok && slices.Contains(RegionStyles, name)
}

// ResolveRegionStyle reads a stored style (a string, or nil when none was
// stored), falling back to the default for missing or corrupt values.
func ResolveRegionStyle(stored any) string {
	if IsRegionStyle(stored) {
		return stored.(string)
	}
	return DefaultRegionStyle
}

// PickerAlwaysReachable: the drawer hero shows only the current region, so
// the picker is the sole way to switch.
func PickerAlwaysReachable(style string) bool {
	return style == "drawer"
}
