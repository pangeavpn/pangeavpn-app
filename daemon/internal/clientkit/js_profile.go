package clientkit

// JavaScript semantics the clientkit/profile ports need beyond js.go.

// JSLength is String.prototype.length: UTF-16 code units, not bytes, so a
// length cap counts what the TS counted.
func JSLength(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// JSNumberToString lives in js_channel.go.
