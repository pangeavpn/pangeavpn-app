package app

import (
	"fmt"
	"net/netip"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// requestURL is what loopbackCallback.ts read from
// `new URL(req.url, "http://127.0.0.1:<port>")`: the pathname and the raw
// query. parseRequestURL follows the WHATWG URL parser for every request
// target an HTTP server can be handed (origin-form, "*", absolute-form),
// including where it fails, which the TS answered with 400.
type requestURL struct {
	pathname string
	query    string
}

var specialSchemes = map[string]bool{"http": true, "https": true, "ws": true, "wss": true, "ftp": true, "file": true}

// latin1 is how Node hands an HTTP request target to JavaScript: one
// UTF-16 unit per byte.
func latin1(b string) string {
	r := make([]rune, len(b))
	for i := 0; i < len(b); i++ {
		r[i] = rune(b[i])
	}
	return string(r)
}

func parseRequestURL(target string) (requestURL, bool) {
	s := strings.TrimFunc(latin1(target), func(r rune) bool { return r <= 0x20 })
	s = strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, s)

	if scheme, rest, ok := splitScheme(s); ok {
		switch {
		case !specialSchemes[scheme]:
			return parseNonSpecial(rest)
		case scheme == "file":
			return parseFile(rest)
		case scheme == "http":
			// The base's own scheme: what follows is relative to the base
			// unless it starts with two slashes, as with no scheme at all.
			return parseRelative(rest)
		}
		// Another special scheme parses as absolute: any slashes after the
		// colon are skipped.
		return parseAuthorityAndPath(strings.TrimLeft(rest, `/\`), true, false)
	}
	return parseRelative(s)
}

// parseRelative resolves s against the special base http://127.0.0.1:<port>/.
func parseRelative(s string) (requestURL, bool) {
	switch {
	case len(s) >= 2 && isSlash(s[0], true) && isSlash(s[1], true):
		// Special authority: every further slash is skipped too.
		return parseAuthorityAndPath(strings.TrimLeft(s, `/\`), true, false)
	case len(s) >= 1 && isSlash(s[0], true):
		return parsePathQuery(s[1:], true, false, nil)
	case s == "":
		return requestURL{pathname: "/"}, true
	case s[0] == '?':
		u, _ := parsePathQuery("", true, false, nil)
		u.query = queryPart(s[1:])
		return u, true
	case s[0] == '#':
		return requestURL{pathname: "/"}, true
	}
	// A relative path replaces the base path's last (and only, empty) segment.
	return parsePathQuery(s, true, false, nil)
}

func isSlash(c byte, special bool) bool { return c == '/' || special && c == '\\' }

// splitScheme reads a URL scheme: an ASCII letter, then letters, digits and
// + - . up to the colon.
func splitScheme(s string) (scheme, rest string, ok bool) {
	for i := 0; i < len(s); i++ {
		c := s[i]
		alpha := (c|0x20) >= 'a' && (c|0x20) <= 'z'
		switch {
		case i == 0 && !alpha:
			return "", "", false
		case c == ':':
			return strings.ToLower(s[:i]), s[i+1:], true
		case !alpha && !(c >= '0' && c <= '9') && c != '+' && c != '-' && c != '.':
			return "", "", false
		}
	}
	return "", "", false
}

// queryPart drops the fragment.
func queryPart(s string) string {
	if i := strings.IndexByte(s, '#'); i >= 0 {
		return s[:i]
	}
	return s
}

// parseAuthorityAndPath is the special authority state onwards: userinfo
// up to the last @, host, optional port, then path.
func parseAuthorityAndPath(s string, special, file bool) (requestURL, bool) {
	end := len(s)
	for i := 0; i < len(s); i++ {
		if isSlash(s[i], special) || s[i] == '?' || s[i] == '#' {
			end = i
			break
		}
	}
	authority, rest := s[:end], s[end:]
	if at := strings.LastIndexByte(authority, '@'); at >= 0 {
		authority = authority[at+1:]
		if authority == "" {
			return requestURL{}, false
		}
	}
	host, port := authority, ""
	inBrackets := false
	for i := 0; i < len(authority); i++ {
		switch authority[i] {
		case '[':
			inBrackets = true
		case ']':
			inBrackets = false
		case ':':
			if !inBrackets {
				host, port = authority[:i], authority[i+1:]
				i = len(authority)
			}
		}
	}
	if special && host == "" {
		return requestURL{}, false
	}
	if !validPort(port) {
		return requestURL{}, false
	}
	if !validHost(host, special) {
		return requestURL{}, false
	}
	return parsePathStart(rest, special, file)
}

// parsePathStart is the path start state: a leading separator is consumed.
func parsePathStart(s string, special, file bool) (requestURL, bool) {
	if s != "" && isSlash(s[0], special) {
		s = s[1:]
	} else if s != "" && (s[0] == '?' || s[0] == '#') {
		if !special {
			// A non-special URL with a host and no path has an empty path.
			u := requestURL{}
			if s[0] == '?' {
				u.query = queryPart(s[1:])
			}
			return u, true
		}
		u := requestURL{pathname: "/"}
		if s[0] == '?' {
			u.query = queryPart(s[1:])
		}
		return u, true
	} else if s == "" && !special {
		return requestURL{}, true
	}
	return parsePathQuery(s, special, file, nil)
}

// validHost is the host parser's verdict.
func validHost(host string, special bool) bool {
	if strings.HasPrefix(host, "[") {
		if !strings.HasSuffix(host, "]") {
			return false
		}
		addr, err := netip.ParseAddr(host[1 : len(host)-1])
		return err == nil && addr.Is6() && addr.Zone() == ""
	}
	if !special {
		// Opaque host: forbidden host code points fail; the rest is encoded.
		for _, r := range host {
			if r == 0 || r == '\t' || r == '\n' || r == '\r' || r == ' ' || strings.ContainsRune("#/:<>?@[\\]^|", r) {
				return false
			}
		}
		return true
	}
	ascii, ok := domainToASCII(host)
	if !ok {
		return false
	}
	if endsInANumber(ascii) {
		return validIPv4(ascii)
	}
	return true
}

// validIPv4 is whether the WHATWG IPv4 parser accepts host.
func validIPv4(host string) bool {
	parts := strings.Split(host, ".")
	if parts[len(parts)-1] == "" && len(parts) > 1 {
		parts = parts[:len(parts)-1]
	}
	if len(parts) > 4 {
		return false
	}
	nums := make([]uint64, len(parts))
	for i, p := range parts {
		n, ok := ipv4Number(p)
		if !ok {
			return false
		}
		nums[i] = n
	}
	for _, n := range nums[:len(nums)-1] {
		if n > 255 {
			return false
		}
	}
	limit := uint64(1) << (8 * (5 - len(nums)))
	return nums[len(nums)-1] < limit
}

// ipv4Number parses one dotted part in decimal, octal (0 prefix) or hex
// (0x prefix); values past 2^32 saturate, since they fail anyway.
func ipv4Number(p string) (uint64, bool) {
	if p == "" {
		return 0, false
	}
	radix := uint64(10)
	switch {
	case len(p) >= 2 && p[0] == '0' && (p[1]|0x20) == 'x':
		radix, p = 16, p[2:]
	case len(p) >= 2 && p[0] == '0':
		radix, p = 8, p[1:]
	}
	var n uint64
	for i := 0; i < len(p); i++ {
		var d uint64
		c := p[i]
		switch {
		case c >= '0' && c <= '9':
			d = uint64(c - '0')
		case (c|0x20) >= 'a' && (c|0x20) <= 'f':
			d = uint64((c|0x20)-'a') + 10
		default:
			return 0, false
		}
		if d >= radix {
			return 0, false
		}
		if n < 1<<40 {
			n = n*radix + d
		}
	}
	return n, true
}

func parseNonSpecial(rest string) (requestURL, bool) {
	if strings.HasPrefix(rest, "//") {
		return parseAuthorityAndPath(rest[2:], false, false)
	}
	if strings.HasPrefix(rest, "/") {
		return parsePathQuery(rest[1:], false, false, nil)
	}
	// An opaque path is kept as written, C0 controls encoded.
	end := strings.IndexAny(rest, "?#")
	if end < 0 {
		end = len(rest)
	}
	u := requestURL{pathname: encodeSet(rest[:end], func(r rune) bool { return r < 0x20 || r > 0x7e })}
	if end < len(rest) && rest[end] == '?' {
		u.query = queryPart(rest[end+1:])
	}
	return u, true
}

func parseFile(rest string) (requestURL, bool) {
	if len(rest) >= 2 && isSlash(rest[0], true) && isSlash(rest[1], true) {
		s := rest[2:]
		end := len(s)
		for i := 0; i < len(s); i++ {
			if isSlash(s[i], true) || s[i] == '?' || s[i] == '#' {
				end = i
				break
			}
		}
		host := s[:end]
		if isWindowsDriveLetter(host, false) {
			// "file://C:/x": the drive letter starts the path.
			return parsePathQuery(s, true, true, nil)
		}
		if host != "" && !validHost(host, true) {
			return requestURL{}, false
		}
		return parsePathStart(s[end:], true, true)
	}
	if rest != "" && isSlash(rest[0], true) {
		return parsePathQuery(rest[1:], true, true, nil)
	}
	return parsePathQuery(rest, true, true, nil)
}

func isWindowsDriveLetter(s string, normalized bool) bool {
	if len(s) != 2 || !((s[0]|0x20) >= 'a' && (s[0]|0x20) <= 'z') {
		return false
	}
	return s[1] == ':' || !normalized && s[1] == '|'
}

// parsePathQuery is the path state: segments split on / (and \ when
// special), dot segments resolved, each segment percent-encoded with the
// path set; then the query.
func parsePathQuery(s string, special, file bool, path []string) (requestURL, bool) {
	end := strings.IndexAny(s, "?#")
	if end < 0 {
		end = len(s)
	}
	raw := s[:end]
	pathSet := func(r rune) bool {
		return r < 0x20 || r > 0x7e || strings.ContainsRune(" \"#<>?`{}", r)
	}
	segStart := 0
	for i := 0; i <= len(raw); i++ {
		atSep := i < len(raw) && isSlash(raw[i], special)
		if i < len(raw) && !atSep {
			continue
		}
		buf := encodeSet(raw[segStart:i], pathSet)
		segStart = i + 1
		switch {
		case isDoubleDot(buf):
			if !(file && len(path) == 1 && isWindowsDriveLetter(path[0], true)) && len(path) > 0 {
				path = path[:len(path)-1]
			}
			if !atSep {
				path = append(path, "")
			}
		case isSingleDot(buf):
			if !atSep {
				path = append(path, "")
			}
		default:
			if file && len(path) == 0 && isWindowsDriveLetter(buf, false) {
				buf = buf[:1] + ":"
			}
			path = append(path, buf)
		}
	}
	u := requestURL{pathname: "/" + strings.Join(path, "/")}
	if end < len(s) && s[end] == '?' {
		u.query = queryPart(s[end+1:])
	}
	return u, true
}

func isSingleDot(s string) bool { return s == "." || strings.EqualFold(s, "%2e") }

func isDoubleDot(s string) bool {
	switch strings.ToLower(s) {
	case "..", ".%2e", "%2e.", "%2e%2e":
		return true
	}
	return false
}

// encodeSet percent-encodes the UTF-8 of every code point in set.
func encodeSet(s string, set func(rune) bool) string {
	var b strings.Builder
	for _, r := range s {
		if !set(r) {
			b.WriteRune(r)
			continue
		}
		for _, c := range []byte(string(r)) {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// searchParam is URLSearchParams.get(name) over a raw query: pairs split
// on &, + as space, percent-decoded, UTF-8 decoded; the first match wins.
func searchParam(query, name string) (string, bool) {
	for _, pair := range strings.Split(query, "&") {
		if pair == "" {
			continue
		}
		k, v, _ := strings.Cut(pair, "=")
		if formDecode(k) == name {
			return formDecode(v), true
		}
	}
	return "", false
}

func formDecode(s string) string {
	// The query was percent-encoded as UTF-8 by the URL parser before
	// URLSearchParams decoded it, so raw code points come back as written.
	raw := []byte(strings.ReplaceAll(s, "+", " "))
	return clientkit.NodeUTF8Decode(percentDecode(string(raw)))
}
