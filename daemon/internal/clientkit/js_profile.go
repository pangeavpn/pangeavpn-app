package clientkit

// JavaScript semantics the clientkit/profile ports need beyond js.go.

import (
	"math"
	"strconv"
	"strings"
)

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

// JSNumberToString is String(n) for a number (Number::toString with radix
// 10): the shortest round-tripping digits, in fixed notation from 1e-6 up to
// 1e21 and in exponent notation ("1e+21", "1.5e-7") outside it.
func JSNumberToString(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case f == 0:
		// -0 too: String(-0) is "0".
		return "0"
	case f < 0:
		return "-" + JSNumberToString(-f)
	case math.IsInf(f, 1):
		return "Infinity"
	}
	// "d.ddde±x": the digits s (k of them) and n, with s × 10^(n−k) = f.
	e := strconv.FormatFloat(f, 'e', -1, 64)
	mantissa, exponent, _ := strings.Cut(e, "e")
	digits := strings.Replace(mantissa, ".", "", 1)
	exp, _ := strconv.Atoi(exponent)
	k, n := len(digits), exp+1
	switch {
	case k <= n && n <= 21:
		return digits + strings.Repeat("0", n-k)
	case 0 < n && n <= 21:
		return digits[:n] + "." + digits[n:]
	case -6 < n && n <= 0:
		return "0." + strings.Repeat("0", -n) + digits
	}
	sign := "+"
	if n-1 < 0 {
		sign = "-"
	}
	abs := strconv.Itoa(int(math.Abs(float64(n - 1))))
	if k == 1 {
		return digits + "e" + sign + abs
	}
	return digits[:1] + "." + digits[1:] + "e" + sign + abs
}
