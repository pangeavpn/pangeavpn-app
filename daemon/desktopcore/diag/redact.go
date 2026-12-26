package diag

import (
	"math"
	"os"
	"os/user"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// Port of src/main/diagnosticsRedact.ts: strips identifying values out of log
// text bound for the hub. Stronger than logSanitize, which only guards the
// console against forged lines.

var (
	redactIPv4        = clientkit.MustCompileJS(`(?<![\d.])(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})(?![\d.])`, "g")
	redactIPv6Full    = clientkit.MustCompileJS(`(?<![0-9A-Za-z:])(?:[0-9A-Fa-f]{1,4}:){7}[0-9A-Fa-f]{1,4}(?![0-9A-Za-z:])`, "g")
	redactIPv6Compact = clientkit.MustCompileJS(`(?<![0-9A-Za-z:])(?:[0-9A-Fa-f]{1,4})?(?::[0-9A-Fa-f]{1,4}){0,6}::(?:[0-9A-Fa-f]{1,4})?(?::[0-9A-Fa-f]{1,4}){0,6}(?![0-9A-Za-z:])`, "g")
	// An IPv4-mapped address, whole: the IPv6 rules would stop at its first dot.
	redactIPv4Mapped = clientkit.MustCompileJS(`(?<![0-9A-Za-z])::ffff:(\d{1,3}(?:\.\d{1,3}){3})(?![\d.])`, "gi")
	// netstat's shortened networks, "203.0.113/24".
	redactIPv4Prefix = clientkit.MustCompileJS(`(?<![\d./])\d{1,3}(?:\.\d{1,3}){1,2}(?=\/\d)`, "g")
)

// isKeptPrefix is IsKeptIPv4 for a network written without its trailing octets.
func isKeptPrefix(value string) bool {
	return IsKeptIPv4(value + strings.Repeat(".0", max(3-strings.Count(value, "."), 0)))
}

// mappedIPv4 leaves a private mapped address as its plain IPv4 form, which the
// IPv6 rules do not cut in half.
func mappedIPv4(value string) string {
	if plain := value[strings.LastIndexByte(value, ':')+1:]; IsKeptIPv4(plain) {
		return plain
	}
	return "[redacted:ipv4]"
}

func octets(value string) []float64 {
	split := strings.Split(value, ".")
	parts := make([]float64, len(split))
	for i, part := range split {
		parts[i] = clientkit.JSNumber(part)
	}
	if len(parts) != 4 {
		return nil
	}
	for _, n := range parts {
		if !clientkit.IsJSInteger(n) || n < 0 || n > 255 {
			return nil
		}
	}
	return parts
}

// IsKeptIPv4 is isKeptIpv4: loopback, 172.16/12, 192.168/16, link-local and
// the unspecified/broadcast addresses. These say how the machine was wired and
// identify nobody, so they survive. 10/8 does not: the tunnel pools live there,
// and a device's own tunnel address names its account to the hub.
func IsKeptIPv4(value string) bool {
	parts := octets(value)
	if parts == nil {
		return true
	}
	a, b := parts[0], parts[1]
	if a == 127 || a == 0 {
		return true
	}
	if a == 172 && b >= 16 && b <= 31 {
		return true
	}
	if a == 192 && b == 168 {
		return true
	}
	if a == 169 && b == 254 {
		return true
	}
	if a == 255 {
		all := true
		for _, n := range parts {
			all = all && n == 255
		}
		if all {
			return true
		}
	}
	return false
}

// IsKeptIPv6 is isKeptIpv6.
func IsKeptIPv6(value string) bool {
	lower := clientkit.JSToLowerCase(value)
	if lower == "::" || lower == "::1" {
		return true
	}
	head, _, _ := strings.Cut(lower, ":")
	if head == "" {
		return false
	}
	group := clientkit.JSParseInt(head, 16)
	if math.IsNaN(group) {
		return false
	}
	if group >= 0xfe80 && group <= 0xfebf {
		return true
	}
	if group >= 0xfc00 && group <= 0xfdff {
		return true
	}
	return false
}

var (
	hasLower = clientkit.MustCompileJS(`[a-z]`, "")
	hasUpper = clientkit.MustCompileJS(`[A-Z]`, "")
	hasDigit = clientkit.MustCompileJS(`\d`, "")
)

func isLikelyKey(run string) bool {
	n := clientkit.JSLength(run)
	if strings.HasSuffix(run, "=") {
		return n >= 24
	}
	mixed := hasLower.Test(run) && hasUpper.Test(run) && hasDigit.Test(run)
	if n >= 43 {
		return mixed
	}
	return n >= 32 && mixed
}

// Six or more groups of four in any case, split by what the hub strips, line
// breaks aside so a marker never joins two lines.
var accountGroups = clientkit.MustCompileJS(`(?<![0-9A-Za-z])[0-9A-Za-z]{4}(?:[\t\v\f \u00a0\u1680\u2000-\u200a\u202f\u205f\u3000\ufeff-]{0,3}[0-9A-Za-z]{4}){5,}(?![0-9A-Za-z])`, "g")

const accountNumberLength = 24

var accountGroup = clientkit.MustCompileJS(`[0-9A-Za-z]{4}`, "")

// isAccountRun spares prose, often six four-letter words: only the dashed
// form the app shows counts on shape alone, while a spaced or unbroken run
// needs a digit.
func isAccountRun(run string) bool {
	split := accountGroup.Split(run, -1)
	var gaps []string
	if len(split) > 2 {
		gaps = split[1 : len(split)-1]
	}
	digit := hasDigit.Test(run)
	allEmpty := true
	for _, gap := range gaps {
		allEmpty = allEmpty && gap == ""
	}
	if allEmpty {
		return clientkit.JSLength(run) == accountNumberLength && digit
	}
	allDashed := true
	for _, gap := range gaps {
		allDashed = allDashed && strings.Contains(gap, "-")
	}
	return allDashed || digit
}

// redactRule is one [pattern, replacement] pair: a replacement string with
// $-patterns, or a function of the match.
type redactRule struct {
	pattern *clientkit.JSRegExp
	text    string
	fn      func(match string) string
}

func (r redactRule) apply(s string) string {
	if r.fn != nil {
		return r.pattern.ReplaceFunc(s, func(m *clientkit.JSMatch) string { return r.fn(m.Groups[0]) })
	}
	return r.pattern.Replace(s, r.text)
}

// The separators also take the JSON-escaped (\\) and C:/Users spellings.
var windowsHome = clientkit.MustCompileJS(`((?:[A-Za-z]:|\\{1,2}Device\\{1,2}[^\\\s"]+)?(?:\\{1,2}|\/)(?:Users|Documents and Settings)(?:\\{1,2}|\/))[^\\/\r\n"':]+`, "gi")

func keepIf(kept func(string) bool, marker string) func(string) string {
	return func(match string) string {
		if kept(match) {
			return match
		}
		return marker
	}
}

// Order matters: the widest shapes run first so a narrower rule cannot bite a
// piece out of one and leave the rest readable.
var redactRules = []redactRule{
	// A browser sign-in's own credential; first, before the base64 rule can split it.
	{pattern: clientkit.MustCompileJS(`(?<![A-Za-z0-9])pgt1_[A-Za-z0-9_-]{43}(?![A-Za-z0-9_-])`, "g"), text: "[redacted:appToken]"},
	{pattern: windowsHome, text: "$1[redacted:user]"},
	{pattern: clientkit.MustCompileJS(`(\/home\/)[^/\s"':]+`, "g"), text: "$1[redacted:user]"},
	{pattern: clientkit.MustCompileJS(`(?<![\w.-])\/root(?=[/\s"':,;)\]}]|$)`, "gm"), text: "/[redacted:user]"},
	{pattern: clientkit.MustCompileJS(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`, "g"), text: "[redacted:email]"},
	{pattern: clientkit.MustCompileJS(`\bBearer\s+[A-Za-z0-9\-_.=+/]+`, "gi"), text: "Bearer [redacted:token]"},
	{pattern: clientkit.MustCompileJS(`((?:x-)?license[-_ ]?key["']?\s*[:=]\s*["']?)[^\s"',}]+`, "gi"), text: "$1[redacted:licenseKey]"},
	{
		pattern: clientkit.MustCompileJS(`("(?:password|secret|token|api[_-]?key|license[_-]?key|private[_-]?key|preshared[_-]?key|public[_-]?key|account[_-]?number)"\s*:\s*")[^"]*(")`, "gi"),
		text:    "$1[redacted:secret]$2",
	},
	{pattern: clientkit.MustCompileJS(`\b((?:Private|Preshared|Public)Key\s*=\s*)\S+`, "g"), text: "$1[redacted:key]"},
	{pattern: clientkit.MustCompileJS(`\b[0-9a-f]{64}\b`, "gi"), text: "[redacted:token]"},
	// Transport passwords: 32 hex digits, or whatever follows password= or uid=.
	{pattern: clientkit.MustCompileJS(`\b[0-9a-f]{32}\b`, "gi"), text: "[redacted:token]"},
	{pattern: clientkit.MustCompileJS(`\b((?:password|passwd|secret|uid)=)[^\s"'&,\[]{8,}`, "gi"), text: "$1[redacted:secret]"},
	// A key written into a URL, its padding (and + or /) percent-encoded.
	{pattern: clientkit.MustCompileJS(`(?<![A-Za-z0-9+/])(?:[A-Za-z0-9+/]|%2[BF]){22,}(?:%3D){1,2}`, "gi"), text: "[redacted:key]"},
	{pattern: clientkit.MustCompileJS(`\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`, "gi"), text: "[redacted:uuid]"},
	{
		pattern: clientkit.MustCompileJS(`(?<![A-Za-z0-9+/=])[A-Za-z0-9+/]{22,}={0,2}(?![A-Za-z0-9+/=])`, "g"),
		fn: func(match string) string {
			if isLikelyKey(match) {
				return "[redacted:key]"
			}
			return match
		},
	},
	{
		pattern: accountGroups,
		fn: func(match string) string {
			if isAccountRun(match) {
				return "[redacted:accountNumber]"
			}
			return match
		},
	},
	// Desktop's own two rules, so a run spared as prose is never one they redact.
	{pattern: clientkit.MustCompileJS(`(?<![A-Za-z0-9-])[0-9A-Z]{4}(?:-[0-9A-Z]{4}){5}(?![A-Za-z0-9-])`, "g"), text: "[redacted:accountNumber]"},
	{pattern: clientkit.MustCompileJS(`(?<![A-Za-z0-9])[0-9A-HJKMNP-TV-Z]{24}(?![A-Za-z0-9])`, "g"), text: "[redacted:accountNumber]"},
	{pattern: clientkit.MustCompileJS(`(?<![A-Za-z0-9])\d{16}(?![A-Za-z0-9])`, "g"), text: "[redacted:accountNumber]"},
	{pattern: clientkit.MustCompileJS(`(?<![0-9A-Fa-f:-])(?:[0-9A-Fa-f]{1,2}[:-]){5}[0-9A-Fa-f]{1,2}(?![0-9A-Fa-f:-])`, "g"), text: "[redacted:mac]"},
	{pattern: redactIPv4Mapped, fn: mappedIPv4},
	// A label glued to an address ("remote:2001:db8::7") hides it from the rules below.
	{pattern: clientkit.MustCompileJS(`(?<![A-Za-z0-9_])([A-Za-z_]*[G-Zg-z_][A-Za-z_]*):(?=[0-9A-Fa-f]{1,4}:[0-9A-Fa-f]{0,4}:)`, "g"), text: "$1: "},
	{pattern: redactIPv6Full, fn: keepIf(IsKeptIPv6, "[redacted:ipv6]")},
	{pattern: redactIPv6Compact, fn: keepIf(IsKeptIPv6, "[redacted:ipv6]")},
	{pattern: redactIPv4, fn: keepIf(IsKeptIPv4, "[redacted:ipv4]")},
	{pattern: redactIPv4Prefix, fn: keepIf(isKeptPrefix, "[redacted:ipv4]")},
}

// currentHome is os.homedir(): the profile directory from the environment,
// falling back to the account database as Node does on POSIX.
func currentHome() string {
	if home, err := os.UserHomeDir(); err == nil {
		return home
	}
	if u, err := user.Current(); err == nil {
		return u.HomeDir
	}
	return ""
}

var (
	homeTrailingSeparators = clientkit.MustCompileJS(`[\\/]+$`, "")
	homeDriveOnly          = clientkit.MustCompileJS(`^[A-Za-z]:$`, "")
	homeBackslash          = clientkit.MustCompileJS(`\\`, "g")
	homeRegExpSpecial      = clientkit.MustCompileJS(`[.*+?^${}()|[\]\\]`, "g")
	homeWindowsish         = clientkit.MustCompileJS(`^[A-Za-z]:|\\`, "")
)

// homeDirRule catches profiles redirected outside Users/home, in raw,
// JSON-escaped and forward-slash spellings. Never the bare username: a short
// one would mangle prose.
func homeDirRule(homeDir string) *redactRule {
	home := homeTrailingSeparators.Replace(clientkit.JSTrim(homeDir), "")
	if clientkit.JSLength(home) < 4 || homeDriveOnly.Test(home) {
		return nil
	}
	var forms []string
	for _, form := range []string{homeBackslash.Replace(home, `\\`), home, homeBackslash.Replace(home, "/")} {
		dup := false
		for _, f := range forms {
			dup = dup || f == form
		}
		if !dup {
			forms = append(forms, form)
		}
	}
	escaped := make([]string, len(forms))
	for i, form := range forms {
		escaped[i] = homeRegExpSpecial.Replace(form, `\$&`)
	}
	flags := "g"
	if homeWindowsish.Test(home) {
		flags = "gi"
	}
	re, err := clientkit.CompileJS(`(?:`+strings.Join(escaped, "|")+`)(?=[\\/\s"':,;)\]}]|$)`, flags)
	if err != nil {
		// Every special character is escaped, so this cannot happen; the TS
		// would throw here.
		panic(err)
	}
	return &redactRule{pattern: re, text: "[redacted:user]"}
}

// RedactDiagnostics is redactDiagnostics with the current user's home
// directory, as the TS default argument has it.
func RedactDiagnostics(text string) string {
	return RedactDiagnosticsWithHome(text, currentHome())
}

// RedactDiagnosticsWithHome is redactDiagnostics(text, homeDir).
func RedactDiagnosticsWithHome(text, homeDir string) string {
	rules := redactRules
	if home := homeDirRule(homeDir); home != nil {
		rules = append([]redactRule{*home}, redactRules...)
	}
	for _, rule := range rules {
		text = rule.apply(text)
	}
	return text
}
