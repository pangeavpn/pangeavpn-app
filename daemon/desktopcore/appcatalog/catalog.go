// Package appcatalog is a port of apps/desktop/src/main/appCatalogParse.ts:
// the pure half of the split-tunnel installed-app list. It turns Start-menu
// shortcuts, Steam and Epic manifests, macOS bundles and Linux .desktop
// entries into rules the daemon accepts. Behaviour must stay identical: the
// old appCatalogParse.test.ts runs against this through apps/desktop/conformance.
//
// Platform arguments use Node's names: "win32", "darwin", "linux".
package appcatalog

import (
	"encoding/json"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// AppKind is a rule's form: "file", "dir" or "bundle".
type AppKind = string

// AppEntry is SplitTunnelAppEntry, one row of the split-tunnel app list.
type AppEntry struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Rule        string  `json:"rule"`
	Exe         string  `json:"exe"`
	Kind        AppKind `json:"kind"`
	Missing     bool    `json:"missing,omitempty"`
	Warning     string  `json:"warning,omitempty"`     // "inherits" | "mayNotWork"
	Unsupported string  `json:"unsupported,omitempty"` // "flatpak" | "appimage" | "script"
}

// IconSource is where an entry's icon comes from; the UI side resolves it lazily.
// Kind is "exe", "image" or "dirExe" (with Path) or "theme" (with Name).
type IconSource struct {
	Kind string
	Path string
	Name string
}

// MarshalJSON gives the TS shape: {kind, name} for a theme icon, else {kind, path}.
func (s IconSource) MarshalJSON() ([]byte, error) {
	if s.Kind == "theme" {
		return json.Marshal(struct {
			Kind string `json:"kind"`
			Name string `json:"name"`
		}{s.Kind, s.Name})
	}
	return json.Marshal(struct {
		Kind string `json:"kind"`
		Path string `json:"path"`
	}{s.Kind, s.Path})
}

// UnmarshalJSON reads either shape.
func (s *IconSource) UnmarshalJSON(b []byte) error {
	var raw struct {
		Kind string `json:"kind"`
		Path string `json:"path"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*s = IconSource{Kind: raw.Kind, Path: raw.Path, Name: raw.Name}
	return nil
}

// CatalogCandidate is an AppEntry before it reaches the UI: the shortcut's
// arguments (nil when there were none to read) and its icon.
type CatalogCandidate struct {
	AppEntry
	Args       *string     `json:"args,omitempty"`
	IconSource *IconSource `json:"iconSource,omitempty"`
}

func strPtr(s string) *string { return &s }

// ToAppEntry drops what only the catalog needs.
func ToAppEntry(candidate CatalogCandidate) AppEntry {
	entry := AppEntry{
		ID:   candidate.ID,
		Name: candidate.Name,
		Rule: candidate.Rule,
		Exe:  candidate.Exe,
		Kind: candidate.Kind,
	}
	if candidate.Missing {
		entry.Missing = true
	}
	if candidate.Warning != "" {
		entry.Warning = candidate.Warning
	}
	if candidate.Unsupported != "" {
		entry.Unsupported = candidate.Unsupported
	}
	return entry
}

// splitRuleKey is shared/splitTunnel.ts splitRuleKey: the form two rules are
// compared in.
func splitRuleKey(rule, platform string) string {
	switch platform {
	case "win32":
		return clientkit.JSToLower(strings.ReplaceAll(rule, "/", "\\"))
	case "darwin":
		// rule.replace(/\.app\/+$/i, ".app")
		trimmed := strings.TrimRight(rule, "/")
		if len(trimmed) < len(rule) && hasSuffixFold(trimmed, ".app") {
			rule = trimmed[:len(trimmed)-len(".app")] + ".app"
		}
		return clientkit.JSToLower(rule)
	}
	return rule
}

// IsLocalAbsolutePath: a path on a local disk, no UNC share or device namespace,
// whose very stat would reach out (on Windows, an SMB connection that hands
// over the user's NTLM hash).
func IsLocalAbsolutePath(p, platform string) bool {
	if platform == "win32" {
		return len(p) >= 3 && isASCIILetter(p[0]) && p[1] == ':' && (p[2] == '\\' || p[2] == '/')
	}
	return strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "//")
}

// RuleKind is the form a rule takes on platform.
func RuleKind(rule, platform string) AppKind {
	if platform == "win32" {
		if strings.HasSuffix(rule, "\\") || strings.HasSuffix(rule, "/") {
			return "dir"
		}
		return "file"
	}
	if platform == "darwin" && (hasSuffixFold(rule, ".app") || hasSuffixFold(rule, ".app/")) {
		return "bundle"
	}
	if strings.HasSuffix(rule, "/") {
		return "dir"
	}
	return "file"
}

// RuleMatchesPath uses the daemon's boundaries: a dir rule ends in a
// separator, so …\Discord\ never matches …\DiscordPTB\.
func RuleMatchesPath(rule, path, platform string) bool {
	r := splitRuleKey(rule, platform)
	p := splitRuleKey(path, platform)
	switch RuleKind(rule, platform) {
	case "dir":
		return strings.HasPrefix(p, r)
	case "bundle":
		return p == r || strings.HasPrefix(p, r+"/")
	}
	return p == r
}

func isSep(platform string) func(rune) bool {
	if platform == "win32" {
		return func(r rune) bool { return r == '\\' || r == '/' }
	}
	return func(r rune) bool { return r == '/' }
}

func lastSegment(path, platform string) string {
	sep := isSep(platform)
	trimmed := strings.TrimRightFunc(path, sep)
	// The last element of trimmed.split(sep): everything after the last separator.
	return trimmed[strings.LastIndexFunc(trimmed, sep)+1:]
}

// DisplayNameForRule is the name shown for a rule picked by hand.
func DisplayNameForRule(rule, platform string) string {
	base := lastSegment(rule, platform)
	switch platform {
	case "win32":
		base = trimSuffixFold(base, ".exe")
	case "darwin":
		base = trimSuffixFold(base, ".app")
	}
	if base == "" {
		return rule
	}
	return base
}

func trimSuffixFold(s, suffix string) string {
	if hasSuffixFold(s, suffix) {
		return s[:len(s)-len(suffix)]
	}
	return s
}

var inherits = setOf(
	"cmd",
	"powershell",
	"pwsh",
	"windowsterminal",
	"wt",
	"bash",
	"git-bash",
	"mintty",
	"conhost",
	"python",
	"pythonw",
	"py",
	"pyw",
	"node",
	"java",
	"javaw",
	"steam",
	"epicgameslauncher",
	"epic games launcher",
	"ubisoftconnect",
	"upc",
	"battle.net",
	"battle.net launcher",
	"eadesktop",
	"ea",
	"galaxyclient",
	"gog galaxy",
	"terminal",
	"iterm",
	"iterm2",
	"konsole",
	"xterm",
	"alacritty",
	"kitty",
	"wezterm",
	"tilix",
	"terminator",
	"lutris",
	"heroic",
)

var mayNotWork = setOf("safari", "safari technology preview", "app store", "gnome-terminal")

func setOf(items ...string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, s := range items {
		m[s] = true
	}
	return m
}

// WarningFor: launchers, shells and terminals pass the exclusion to
// everything they start; a few apps hand their networking to processes we
// can't attribute. "" means no warning.
func WarningFor(path, platform string) string {
	name := lastSegment(path, platform)
	if hasSuffixFold(name, ".exe") || hasSuffixFold(name, ".app") {
		name = name[:len(name)-4]
	}
	name = clientkit.JSToLower(name)
	if mayNotWork[name] {
		return "mayNotWork"
	}
	if inherits[name] {
		return "inherits"
	}
	return ""
}

// DedupeCandidates keeps one row per rule. Where shortcuts differ only by
// arguments, the one with none wins. Unsupported rows have no rule and are
// kept as they are.
func DedupeCandidates(candidates []CatalogCandidate, platform string) []CatalogCandidate {
	return pick(candidates, DedupeIndices(candidates, platform))
}

// DedupeIndices is DedupeCandidates as indices into candidates, for callers
// that must hand back their own objects.
func DedupeIndices(candidates []CatalogCandidate, platform string) []int {
	var order []string // a Map keeps a key where it was first set
	byRule := map[string]int{}
	var ruleless []int
	for i, candidate := range candidates {
		if candidate.Rule == "" {
			ruleless = append(ruleless, i)
			continue
		}
		key := splitRuleKey(candidate.Rule, platform)
		previous, ok := byRule[key]
		if !ok {
			order = append(order, key)
		}
		if !ok || (clientkit.JSTrim(argsOf(candidates[previous])) != "" && clientkit.JSTrim(argsOf(candidate)) == "") {
			byRule[key] = i
		}
	}
	all := make([]int, 0, len(order)+len(ruleless))
	for _, key := range order {
		all = append(all, byRule[key])
	}
	all = append(all, ruleless...)
	seenIDs := map[string]bool{}
	out := []int{}
	for _, i := range all {
		if seenIDs[candidates[i].ID] {
			continue
		}
		seenIDs[candidates[i].ID] = true
		out = append(out, i)
	}
	return out
}

func argsOf(c CatalogCandidate) string {
	if c.Args == nil {
		return ""
	}
	return *c.Args
}

func pick(candidates []CatalogCandidate, indices []int) []CatalogCandidate {
	out := make([]CatalogCandidate, 0, len(indices))
	for _, i := range indices {
		out = append(out, candidates[i])
	}
	return out
}

// DropCoveredByDirs drops entries whose path a folder rule (a Steam or Epic
// game) already covers.
func DropCoveredByDirs(candidates []CatalogCandidate, dirRules []string, platform string) []CatalogCandidate {
	return pick(candidates, DropCoveredIndices(candidates, dirRules, platform))
}

// DropCoveredIndices is DropCoveredByDirs as indices into candidates.
func DropCoveredIndices(candidates []CatalogCandidate, dirRules []string, platform string) []int {
	out := []int{}
	for i, candidate := range candidates {
		path := candidate.Exe
		if path == "" {
			path = candidate.Rule
		}
		covered := false
		for _, dir := range dirRules {
			if RuleMatchesPath(dir, path, platform) && splitRuleKey(dir, platform) != splitRuleKey(candidate.Rule, platform) {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, i)
		}
	}
	return out
}
