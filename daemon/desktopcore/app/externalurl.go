package app

import (
	"strings"

	"golang.org/x/net/idna"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// Port of src/main/externalUrl.ts.

// AllowedExternalHosts are the hosts (and their subdomains) the app may hand
// to the OS browser.
var AllowedExternalHosts = []string{"github.com", "pangeavpn.org", "pangeavpn.it"}

// IsSafeExternalURL reports whether a URL may be opened outside the app;
// shell.openExternal reaches the OS, so every caller is held to the same
// list as release links. The TS parsed with WHATWG `new URL`; httpHostname
// follows that parser wherever it decides the answer.
func IsSafeExternalURL(url string) bool {
	hostname, ok := httpHostname(url)
	if !ok {
		return false
	}
	for _, host := range AllowedExternalHosts {
		if hostname == host || strings.HasSuffix(hostname, "."+host) {
			return true
		}
	}
	return false
}

// httpHostname is `new URL(input).hostname` for an http: or https: URL,
// with ok false when the URL does not parse or has another scheme. IPv4
// and IPv6 hosts report ok false too: as dotted numbers or bracketed
// literals they could never match a domain, parsed or not.
func httpHostname(input string) (string, bool) {
	// Strip leading and trailing C0 controls and spaces, then every tab and
	// newline.
	input = strings.TrimFunc(input, func(r rune) bool { return r <= 0x20 })
	input = strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, input)

	// Scheme: an ASCII letter, then letters, digits, + - . up to ':'.
	colon := -1
	for i := 0; i < len(input); i++ {
		c := input[i]
		isAlpha := (c|0x20) >= 'a' && (c|0x20) <= 'z'
		if i == 0 && !isAlpha {
			return "", false
		}
		if c == ':' {
			colon = i
			break
		}
		if !isAlpha && !(c >= '0' && c <= '9') && c != '+' && c != '-' && c != '.' {
			return "", false
		}
	}
	if colon < 0 {
		return "", false
	}
	scheme := strings.ToLower(input[:colon])
	if scheme != "http" && scheme != "https" {
		return "", false
	}

	// Special authority: any run of / and \ is skipped, then the authority
	// runs to the next / \ ? # and its host follows the last @.
	rest := strings.TrimLeft(input[colon+1:], `/\`)
	end := strings.IndexAny(rest, `/\?#`)
	if end < 0 {
		end = len(rest)
	}
	authority := rest[:end]
	if at := strings.LastIndexByte(authority, '@'); at >= 0 {
		authority = authority[at+1:]
		if authority == "" {
			return "", false
		}
	}

	// Host, then an optional port (outside brackets).
	hostPart, port := authority, ""
	inBrackets := false
	for i := 0; i < len(authority); i++ {
		switch authority[i] {
		case '[':
			inBrackets = true
		case ']':
			inBrackets = false
		case ':':
			if !inBrackets {
				hostPart, port = authority[:i], authority[i+1:]
				i = len(authority)
			}
		}
	}
	if hostPart == "" {
		return "", false
	}
	if !validPort(port) {
		return "", false
	}
	if hostPart[0] == '[' {
		return "", false
	}
	host, ok := domainToASCII(hostPart)
	if !ok || endsInANumber(host) {
		return "", false
	}
	return host, true
}

// validPort is the port state: ASCII digits only, at most 65535; empty is
// no port.
func validPort(port string) bool {
	n := 0
	for i := 0; i < len(port); i++ {
		c := port[i]
		if c < '0' || c > '9' {
			return false
		}
		n = n*10 + int(c-'0')
		if n > 65535 {
			return false
		}
	}
	return true
}

// uts46 is WHATWG's domain to ASCII with beStrict false: UTS #46
// nontransitional processing, CheckHyphens off, CheckBidi and CheckJoiners
// on, no STD3 rules, no DNS length check.
var uts46 = idna.New(
	idna.MapForLookup(),
	idna.Transitional(false),
	idna.CheckHyphens(false),
	idna.CheckJoiners(true),
	idna.BidiRule(),
	idna.StrictDomainName(false),
	idna.VerifyDNSLength(false),
)

// domainToASCII is the host parser's domain path: percent-decode, UTF-8
// decode, UTS #46 ToASCII, then the forbidden domain code point check.
// As in Node's URL parser (Ada), a domain that is ASCII throughout is only
// lowercased: its xn-- labels are not checked, so "xn--a" passes as is,
// while the same label beside a non-ASCII one fails.
func domainToASCII(input string) (string, bool) {
	domain := clientkit.NodeUTF8Decode(percentDecode(input))
	var ascii string
	if isASCII(domain) {
		ascii = strings.ToLower(domain)
	} else {
		var err error
		if ascii, err = uts46.ToASCII(domain); err != nil || ascii == "" {
			return "", false
		}
	}
	for i := 0; i < len(ascii); i++ {
		c := ascii[i]
		if c <= 0x20 || c == 0x7f || strings.IndexByte("#%/:<>?@[\\]^|", c) >= 0 {
			return "", false
		}
	}
	return ascii, true
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func percentDecode(s string) []byte {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) && isHex(s[i+1]) && isHex(s[i+2]) {
			out = append(out, unhex(s[i+1])<<4|unhex(s[i+2]))
			i += 2
			continue
		}
		out = append(out, s[i])
	}
	return out
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || (c|0x20) >= 'a' && (c|0x20) <= 'f'
}

func unhex(c byte) byte {
	if c <= '9' {
		return c - '0'
	}
	return (c | 0x20) - 'a' + 10
}

// endsInANumber is the host parser's ends-in-a-number check: such a host
// is parsed (or refused) as IPv4.
func endsInANumber(host string) bool {
	labels := strings.Split(host, ".")
	if labels[len(labels)-1] == "" {
		if len(labels) == 1 {
			return false
		}
		labels = labels[:len(labels)-1]
	}
	last := labels[len(labels)-1]
	if last != "" && strings.Trim(last, "0123456789") == "" {
		return true
	}
	// An IPv4 number in hex: 0x followed by hex digits, or nothing.
	if len(last) >= 2 && last[0] == '0' && (last[1]|0x20) == 'x' {
		for i := 2; i < len(last); i++ {
			if !isHex(last[i]) {
				return false
			}
		}
		return true
	}
	return false
}
