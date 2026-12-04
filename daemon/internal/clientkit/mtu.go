package clientkit

// WireGuard tunnel MTU. Written into the [Interface] block of the generated
// config; the daemon parses it and applies it to the TUN device.
// Port of src/shared/mtu.ts.

const (
	// MTUMin is IPv6's minimum link MTU — below this, IPv6 breaks outright.
	MTUMin = 1280
	// MTUMax is wg-quick's standard ceiling for a 1500-byte underlay.
	MTUMax = 1420
	// MTUDefault is conservative, unchanged from before the setting existed.
	MTUDefault = 1380
)

// NormalizeMTU parses and range-checks an MTU from an untrusted source. ok is
// false when it is unusable (TS: null).
func NormalizeMTU(value any) (mtu int, ok bool) {
	var n float64
	switch v := value.(type) {
	case string:
		trimmed := JSTrim(v)
		// Number("") is 0 and Number(" ") is 0, so an empty string would otherwise
		// sail through as a number and get rejected only by the range check.
		if trimmed == "" {
			return 0, false
		}
		n = JSNumber(trimmed)
	default:
		f, isNumber := jsNumberValue(value)
		if !isNumber {
			return 0, false
		}
		n = f
	}
	if !IsJSInteger(n) || n < MTUMin || n > MTUMax {
		return 0, false
	}
	return int(n), true
}

// NormalizeMTUOrDefault falls back to the default rather than reporting failure.
func NormalizeMTUOrDefault(value any) int {
	if mtu, ok := NormalizeMTU(value); ok {
		return mtu
	}
	return MTUDefault
}
