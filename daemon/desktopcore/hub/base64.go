package hub

// nodeBase64Decode is Buffer.from(s, "base64"): it reads both the standard
// and the URL-safe alphabet, skips every other character (whitespace
// included), stops at the first '=', and drops a trailing lone sextet. The
// TS checks lengths and opens ciphertexts on what this yields, so a strict
// decoder would refuse input the Electron app accepted.
func nodeBase64Decode(s string) []byte {
	// Room to spare: it yields three bytes for every four characters.
	out := make([]byte, 0, len(s))
	var acc uint32
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		var v byte
		switch {
		case c >= 'A' && c <= 'Z':
			v = c - 'A'
		case c >= 'a' && c <= 'z':
			v = c - 'a' + 26
		case c >= '0' && c <= '9':
			v = c - '0' + 52
		case c == '+' || c == '-':
			v = 62
		case c == '/' || c == '_':
			v = 63
		case c == '=':
			i = len(s)
			continue
		default:
			continue
		}
		acc = acc<<6 | uint32(v)
		n++
		if n == 4 {
			out = append(out, byte(acc>>16), byte(acc>>8), byte(acc))
			acc, n = 0, 0
		}
	}
	switch n {
	case 2:
		out = append(out, byte(acc>>4))
	case 3:
		out = append(out, byte(acc>>10), byte(acc>>2))
	}
	return out
}
