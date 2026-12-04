package app

import "testing"

// Expected values are what Node's `new URL` (Ada) gives, checked by hand.
func TestIsSafeExternalURL(t *testing.T) {
	cases := map[string]bool{
		"https://pangeavpn.org":                true,
		"https://www.pangeavpn.it/x":           true,
		"HTTPS://GitHub.COM/org":               true,
		" \t https://github.com ":              true,
		"ht\ttps://git\nhub.com":               true,
		"https:github.com":                     true, // slashes are optional for special schemes
		`https:\\github.com\x`:                 true,
		"https://user:pw@github.com:443/x":     true,
		"https://pangeavpn%2Eorg":              true, // the host is percent-decoded
		"https://pangeavpn\xe3\x80\x82org":     true, // UTS #46 maps the ideographic full stop (U+3002)
		"https://\xef\xbd\x87ithub.com":        true, // and fullwidth letters (U+FF47)
		"https://xn--a.pangeavpn.org":          true, // an ASCII host is only lowercased
		"https://\xc3\xbc.xn--a.pangeavpn.org": false,
		"https://evilpangeavpn.org":            false,
		"https://pangeavpn.org.attacker.com":   false,
		"https://github.com@evil.com":          false,
		`https://evil.com\@github.com`:         false,
		"https://github.com:65536":             false,
		"https://github.com:4a":                false,
		"https://user@":                        false,
		"https://pangeavpn.org%":               false,
		"https://github.com.1":                 false, // parsed as IPv4, and refused
		"https://[::1]":                        false,
		"ftp://github.com":                     false,
		"javascript:alert(1)":                  false,
		`\\attacker\share`:                     false,
		"":                                     false,
		"not a url":                            false,
		"1https://github.com":                  false,
		"https://pangeavpn.org.":               false, // the trailing dot stays in the hostname
		"https://a\xe2\x80\x8dpangeavpn.org":   false, // CheckJoiners (U+200D)
		"https://x\xc2\xadx.github.com":        true,  // soft hyphen (U+00AD) maps to nothing
		"https://\xc3\x9f.github.com":          true,  // nontransitional: sharp s stays, as xn--zca
	}
	for url, want := range cases {
		if got := IsSafeExternalURL(url); got != want {
			t.Errorf("%q: got %v, want %v", url, got, want)
		}
	}
}
