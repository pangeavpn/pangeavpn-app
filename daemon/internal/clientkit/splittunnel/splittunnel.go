// Package splittunnel is the client side of the daemon's split tunnelling:
// reading its config and rejections, parsing the ranges field, comparing
// app rules per OS, and the one writer that posts changes back. Port of
// apps/desktop/src/shared/splitTunnel.ts; the Electron tests run against it
// unchanged (apps/desktop/conformance).
package splittunnel

import (
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// Error codes the daemon gives for an app rule.
const (
	CodeNotAbsolute     = "notAbsolute"
	CodeTooLong         = "tooLong"
	CodeNul             = "nul"
	CodeUnsupportedForm = "unsupportedForm"
	CodeSystemProcess   = "systemProcess"
	CodeTooBroad        = "tooBroad"
	CodeOwnImage        = "ownImage"
	CodeTooMany         = "tooMany"
	CodeDuplicate       = "duplicate"
)

// Error codes the daemon gives for a range (CodeTooMany too).
const (
	CodeNotIPv4        = "notIPv4"
	CodePrefixTooShort = "prefixTooShort"
	CodeTooManyRoutes  = "tooManyRoutes"
)

// CodeInvalid stands in for a code this build doesn't know (a newer daemon).
const CodeInvalid = "invalid"

// Config is GET /split-tunnel. Apps keep the case they were picked in.
type Config struct {
	Enabled       bool     `json:"enabled"`
	Apps          []string `json:"apps"`
	Cidrs         []string `json:"cidrs"`
	AppsSupported bool     `json:"appsSupported"`
	// UnavailableReason is "" or a daemon code: classifierFailed, egressFailed,
	// permitFailed, stackFailed, strictReversePath.
	UnavailableReason string `json:"unavailableReason"`
	Active            bool   `json:"active"`
	// Pending: saved, but not yet applied to the live tunnel.
	Pending bool `json:"pending"`
	// CidrsDropped: the ranges stay in the tunnel on this connection, as the
	// server's routes can't fit them.
	CidrsDropped bool `json:"cidrsDropped"`
}

// Invalid is one rejected entry. Index points into the list that was sent;
// Value is that entry (the token as typed, for ranges), nil when unknown.
type Invalid struct {
	Field string  `json:"field"`
	Index int     `json:"index"`
	Code  string  `json:"code"`
	Value *string `json:"value,omitempty"`
}

// Result is a write's outcome: the stored config, or what was rejected.
type Result struct {
	OK      bool
	Config  Config
	Invalid []Invalid
}

// MarshalJSON gives the TS union's shapes: {ok: true, config} or {ok: false, invalid}.
func (r Result) MarshalJSON() ([]byte, error) {
	if r.OK {
		return json.Marshal(struct {
			OK     bool   `json:"ok"`
			Config Config `json:"config"`
		}{true, r.Config})
	}
	invalid := r.Invalid
	if invalid == nil {
		invalid = []Invalid{}
	}
	return json.Marshal(struct {
		OK      bool      `json:"ok"`
		Invalid []Invalid `json:"invalid"`
	}{false, invalid})
}

// UnmarshalJSON reads either shape.
func (r *Result) UnmarshalJSON(data []byte) error {
	var wire struct {
		OK      bool      `json:"ok"`
		Config  Config    `json:"config"`
		Invalid []Invalid `json:"invalid"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	*r = Result{OK: wire.OK, Config: wire.Config, Invalid: wire.Invalid}
	return nil
}

// WriteBody is the POST /split-tunnel body; the daemon rejects any other field.
type WriteBody struct {
	Enabled bool     `json:"enabled"`
	Apps    []string `json:"apps"`
	Cidrs   []string `json:"cidrs"`
	Protect []string `json:"protect"`
}

// App kinds.
const (
	KindFile   = "file"
	KindDir    = "dir"
	KindBundle = "bundle"
)

// AppEntry describes an app for the picker. Rule is what the daemon stores
// ("" when unsupported); ID is unique per reply and is the icon key.
// Warning is "", "inherits" or "mayNotWork"; Unsupported is "", "flatpak",
// "appimage" or "script".
type AppEntry struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Rule        string `json:"rule"`
	Exe         string `json:"exe"`
	Kind        string `json:"kind"`
	Missing     bool   `json:"missing,omitempty"`
	Warning     string `json:"warning,omitempty"`
	Unsupported string `json:"unsupported,omitempty"`
}

var knownCodes = map[string]bool{
	CodeNotAbsolute:     true,
	CodeTooLong:         true,
	CodeNul:             true,
	CodeUnsupportedForm: true,
	CodeSystemProcess:   true,
	CodeTooBroad:        true,
	CodeOwnImage:        true,
	CodeTooMany:         true,
	CodeDuplicate:       true,
	CodeNotIPv4:         true,
	CodePrefixTooShort:  true,
	CodeTooManyRoutes:   true,
	CodeInvalid:         true,
}

// DefaultConfig is the config before the daemon has answered.
func DefaultConfig() Config {
	return Config{
		Enabled:           false,
		Apps:              []string{},
		Cidrs:             []string{},
		AppsSupported:     false,
		UnavailableReason: "",
		Active:            false,
		Pending:           false,
		CidrsDropped:      false,
	}
}

// stringList keeps the strings of a JS array; ok is false when value is not one.
func stringList(value any) (list []string, ok bool) {
	items, isArray := value.([]any)
	if !isArray {
		return nil, false
	}
	list = []string{}
	for _, item := range items {
		if s, isString := item.(string); isString {
			list = append(list, s)
		}
	}
	return list, true
}

// NormalizeConfig reads a daemon reply defensively (raw as encoding/json
// decodes it); fields it lacks come from fallback.
func NormalizeConfig(raw any, fallback Config) Config {
	value, _ := raw.(map[string]any)
	boolean := func(key string, fallback bool) bool {
		if b, ok := value[key].(bool); ok {
			return b
		}
		return fallback
	}
	apps, ok := stringList(value["apps"])
	if !ok {
		apps = append([]string{}, fallback.Apps...)
	}
	cidrs, ok := stringList(value["cidrs"])
	if !ok {
		cidrs = append([]string{}, fallback.Cidrs...)
	}
	unavailableReason, ok := value["unavailableReason"].(string)
	if !ok {
		unavailableReason = fallback.UnavailableReason
	}
	return Config{
		Enabled:           boolean("enabled", fallback.Enabled),
		Apps:              apps,
		Cidrs:             cidrs,
		AppsSupported:     boolean("appsSupported", fallback.AppsSupported),
		UnavailableReason: unavailableReason,
		Active:            boolean("active", fallback.Active),
		Pending:           boolean("pending", fallback.Pending),
		// The daemon omits it when false, so a reply without it must not inherit a stale true.
		CidrsDropped: value["cidrsDropped"] == true,
	}
}

// parseJSON is JSON.parse: numbers out of float64's range become ±Inf or 0
// rather than failing, as in JavaScript.
func parseJSON(body string) (any, error) {
	dec := json.NewDecoder(strings.NewReader(body))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("unexpected data after JSON value")
	}
	return jsNumbers(v), nil
}

func jsNumbers(v any) any {
	switch t := v.(type) {
	case json.Number:
		f, _ := strconv.ParseFloat(string(t), 64)
		return f
	case map[string]any:
		for k, e := range t {
			t[k] = jsNumbers(e)
		}
	case []any:
		for i, e := range t {
			t[i] = jsNumbers(e)
		}
	}
	return v
}

// maxIndex bounds a daemon index to what an int holds exactly. The TS kept
// any non-negative integer; an index past this one names no entry anyway.
const maxIndex = 1 << 53

// ParseInvalid reads the invalid list of a 400 invalid_split_tunnel body;
// ok is false for any other body (TS: null).
func ParseInvalid(body string) (invalid []Invalid, ok bool) {
	payload, err := parseJSON(body)
	if err != nil {
		return nil, false
	}
	object, isObject := payload.(map[string]any)
	if !isObject {
		return nil, false
	}
	items, isArray := object["invalid"].([]any)
	if object["error"] != "invalid_split_tunnel" || !isArray {
		return nil, false
	}
	out := []Invalid{}
	for _, item := range items {
		entry, isObject := item.(map[string]any)
		if !isObject {
			continue
		}
		field, _ := entry["field"].(string)
		if field != "apps" && field != "cidrs" {
			continue
		}
		index, isNumber := entry["index"].(float64)
		if !isNumber || !clientkit.IsJSInteger(index) || index < 0 || index > maxIndex {
			continue
		}
		code, _ := entry["code"].(string)
		if !knownCodes[code] {
			code = CodeInvalid
		}
		out = append(out, Invalid{Field: field, Index: int(index), Code: code})
	}
	return out, true
}

// ParsedCidrs is the ranges field split into tokens.
type ParsedCidrs struct {
	// Cidrs are the valid tokens in order, bare addresses as /32. Not
	// deduplicated, so a daemon index lines up with Tokens.
	Cidrs   []string  `json:"cidrs"`
	Tokens  []string  `json:"tokens"`
	Invalid []Invalid `json:"invalid"`
}

var cidrToken = regexp.MustCompile(`^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})(?:/(\d{1,2}))?$`)

// cidrOf normalizes one token, ok false when it is not an IPv4 range.
// Leading zeros are refused because Go's netip parser refuses them too.
func cidrOf(token string) (string, bool) {
	match := cidrToken.FindStringSubmatch(token)
	if match == nil {
		return "", false
	}
	octets := match[1:5]
	for _, octet := range octets {
		n, _ := strconv.Atoi(octet)
		if octet != "0" && (strings.HasPrefix(octet, "0") || n > 255) {
			return "", false
		}
	}
	// \d{1,2} never matches "", so "" means the prefix group did not take part.
	prefix := match[5]
	if prefix != "" {
		n, _ := strconv.Atoi(prefix)
		if (len(prefix) > 1 && strings.HasPrefix(prefix, "0")) || n > 32 {
			return "", false
		}
	} else {
		prefix = "32"
	}
	return strings.Join(octets, ".") + "/" + prefix, true
}

// ParseCidrText splits the ranges field on commas, semicolons and
// whitespace. Prefix policy, overlap and limits are the daemon's call.
func ParseCidrText(text string) ParsedCidrs {
	parsed := ParsedCidrs{Cidrs: []string{}, Tokens: []string{}, Invalid: []Invalid{}}
	for _, token := range clientkit.JSSplitRun(text, ",;") {
		if token != "" {
			parsed.Tokens = append(parsed.Tokens, token)
		}
	}
	for index, token := range parsed.Tokens {
		if cidr, ok := cidrOf(token); ok {
			parsed.Cidrs = append(parsed.Cidrs, cidr)
		} else {
			value := token
			parsed.Invalid = append(parsed.Invalid, Invalid{Field: "cidrs", Index: index, Code: CodeNotIPv4, Value: &value})
		}
	}
	return parsed
}

// appBundleTrail is /\.app\/+$/i. The pattern is ASCII, where the TS's
// non-Unicode /i matches exactly these cases.
var appBundleTrail = regexp.MustCompile(`\.[aA][pP][pP]/+$`)

// SplitRuleKey is the comparison key for a stored rule: Windows and macOS
// paths are case-insensitive. platform is Node's name for the OS.
func SplitRuleKey(rule string, platform string) string {
	if platform == "win32" {
		return clientkit.JSToLower(strings.ReplaceAll(rule, "/", `\`))
	}
	if platform == "darwin" {
		return clientkit.JSToLower(appBundleTrail.ReplaceAllString(rule, ".app"))
	}
	return rule
}

// SameSplitRule reports whether two rules name the same path on platform.
func SameSplitRule(a, b string, platform string) bool {
	return SplitRuleKey(a, platform) == SplitRuleKey(b, platform)
}

// WithAppChange adds rule to apps once (excluded) or removes every case
// variant of it. The result is a new list.
func WithAppChange(apps []string, rule string, excluded bool, platform string) []string {
	key := SplitRuleKey(rule, platform)
	if excluded {
		for _, app := range apps {
			if SplitRuleKey(app, platform) == key {
				return append([]string{}, apps...)
			}
		}
		return append(append([]string{}, apps...), rule)
	}
	out := []string{}
	for _, app := range apps {
		if SplitRuleKey(app, platform) != key {
			out = append(out, app)
		}
	}
	return out
}

// ProtectRulesFor is this app's image, whose process tree must never
// bypass; on macOS the bundle, so the helper processes are covered.
func ProtectRulesFor(execPath string, platform string) []string {
	if execPath == "" {
		return []string{}
	}
	if platform == "darwin" {
		if at := strings.Index(execPath, ".app/"); at >= 0 {
			return []string{execPath[:at+4]}
		}
		return []string{execPath}
	}
	return []string{execPath}
}
