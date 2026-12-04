package clientkit

import "testing"

func TestJSToLowerFromAppCatalog(t *testing.T) {
	r := func(codes ...rune) string { return string(codes) }
	const (
		alpha, delta, omicron, sigma          = 0x0391, 0x0394, 0x039f, 0x03a3
		lAlpha, lDelta, lOmicron, lSig, final = 0x03b1, 0x03b4, 0x03bf, 0x03c3, 0x03c2
	)
	for _, c := range []struct{ in, want string }{
		{"", ""},
		{`C:\Program Files`, `c:\program files`},
		{r(0x0130) + "stanbul", "i" + r(0x0307) + "stanbul"},
		{r(omicron, delta, omicron, sigma), r(lOmicron, lDelta, lOmicron, final)},
		{r(omicron, sigma, ' ', omicron, sigma), r(lOmicron, final, ' ', lOmicron, final)},
		{r(sigma), r(lSig)}, // nothing cased before it
		{r(alpha, sigma, alpha), r(lAlpha, lSig, lAlpha)},             // mid-word
		{r(alpha, sigma, '.'), r(lAlpha, final, '.')},                 // case-ignorable after
		{r(alpha, sigma, '\'', alpha), r(lAlpha, lSig, '\'', lAlpha)}, // cased after the ignorable
		{r(0x212a), "k"},       // KELVIN SIGN lowercases to ASCII k
		{r(0x00c0), r(0x00e0)}, // A grave
		{r(0x017f), r(0x017f)}, // long s is already lower case
	} {
		if got := JSToLower(c.in); got != c.want {
			t.Errorf("JSToLower(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
