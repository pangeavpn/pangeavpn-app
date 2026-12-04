package hub

// jsNumber reports v as a number when `typeof v === "number"`, accepting Go's
// integer types too so values built by Go callers read the same as decoded JSON.
func jsNumber(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case int32:
		return float64(n), true
	}
	return 0, false
}
