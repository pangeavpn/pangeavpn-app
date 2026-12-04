package view

// Port of src/renderer/splitTunnelView.ts.

import (
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf16"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/splittunnel"
)

// SplitLoad is how far the split-tunnel settings have loaded: "loading",
// "unreachable", "unsupported" or "loaded".
type SplitLoad = string

// SplitLists is the part of a split-tunnel config the summaries read.
type SplitLists struct {
	Enabled bool     `json:"enabled"`
	Apps    []string `json:"apps"`
	Cidrs   []string `json:"cidrs"`
}

// SplitRuleKey mirrors splitRuleKey in shared/splitTunnel.ts: Windows and
// macOS paths compare case-insensitively.
func SplitRuleKey(rule string, platform string) string {
	return splittunnel.SplitRuleKey(rule, platform)
}

// SplitEntryKey is a row's key: its rule; unsupported rows have none, so
// their catalog id stands in.
func SplitEntryKey(id, rule string, platform string) string {
	if rule != "" {
		return "rule:" + SplitRuleKey(rule, platform)
	}
	return "id:" + id
}

// SplitEntryPath is the path a row shows.
func SplitEntryPath(entry splittunnel.AppEntry) string {
	if entry.Rule != "" {
		return entry.Rule
	}
	return entry.Exe
}

var (
	appBundleRule = regexp.MustCompile(`(?i)\.app/?$`)
	dirRule       = regexp.MustCompile(`[\\/]$`)
	exeOrAppName  = regexp.MustCompile(`(?i)\.(exe|app)$`)
)

// FallbackSplitEntry stands in for an entry the main process couldn't
// describe, so the rule can still be removed.
func FallbackSplitEntry(rule string, platform string) splittunnel.AppEntry {
	kind := splittunnel.KindFile
	if platform == "darwin" && appBundleRule.MatchString(rule) {
		kind = splittunnel.KindBundle
	} else if dirRule.MatchString(rule) {
		kind = splittunnel.KindDir
	}
	trimmed := strings.TrimRight(rule, `\/`)
	base := trimmed[strings.LastIndexAny(trimmed, `\/`)+1:]
	name := exeOrAppName.ReplaceAllString(base, "")
	if name == "" {
		name = rule
	}
	exe := rule
	if kind == splittunnel.KindDir {
		exe = ""
	}
	return splittunnel.AppEntry{
		ID:   "rule:" + SplitRuleKey(rule, platform),
		Name: name,
		Rule: rule,
		Exe:  exe,
		Kind: kind,
	}
}

const ellipsis = "…"

// MiddleEllipsis cuts a path from the middle, keeping its last two segments
// when they fit. Lengths count UTF-16 code units, as JavaScript's do; a cut
// through a surrogate pair leaves U+FFFD where JavaScript would leave a
// lone surrogate.
func MiddleEllipsis(path string, max float64) string {
	p := utf16.Encode([]rune(path))
	if float64(len(p)) <= max {
		return path
	}
	if max <= 1 {
		return ellipsis
	}
	trimmed := utf16.Encode([]rune(strings.TrimRight(path, `\/`)))
	trail := p[len(trimmed):]
	separators := []int{}
	for i, c := range trimmed {
		if c == '\\' || c == '/' {
			separators = append(separators, i)
		}
	}
	for _, keep := range []int{2, 1} {
		at := -1
		if len(separators) >= keep {
			at = separators[len(separators)-keep]
		}
		if at <= 0 {
			continue
		}
		tail := slices.Concat(trimmed[at:], trail)
		room := max - 1 - float64(len(tail))
		if room >= 1 {
			return string(utf16.Decode(p[:clientkit.JSSliceIndex(room, len(p))])) + ellipsis + string(utf16.Decode(tail))
		}
	}
	return ellipsis + string(utf16.Decode(p[clientkit.JSSliceIndex(float64(len(p))-(max-1), len(p)):]))
}

// FoldForSearch folds text for search: accents off, then lower case for
// locale ("" for the TypeScript's undefined; see clientkit.JSToLocaleLower).
func FoldForSearch(text, locale string) string {
	return clientkit.JSToLocaleLower(clientkit.JSStripMarks(text), locale)
}

// SplitEntryMatches reports whether a row matches an already folded query.
func SplitEntryMatches(entry splittunnel.AppEntry, foldedQuery, locale string) bool {
	if foldedQuery == "" {
		return true
	}
	return strings.Contains(FoldForSearch(entry.Name, locale), foldedQuery) ||
		strings.Contains(FoldForSearch(SplitEntryPath(entry), locale), foldedQuery)
}

// SplitGroupInput is what the app list is grouped from. Excluded is the
// TypeScript's Set, in its insertion order.
type SplitGroupInput struct {
	Entries map[string]splittunnel.AppEntry
	// Picked with Browse during this visit, newest first; they head the Excluded group.
	Pinned []string
	// Everything else that belongs in the Excluded group.
	Excluded []string
	Catalog  []string
	Query    string
	Locale   string
}

// splitCollator is new Intl.Collator(locale, {sensitivity: "base", numeric:
// true}): case, accents and width ignored, digit runs compared as numbers.
// It uses the CLDR root order of golang.org/x/text, older than ICU's, and
// reads an invalid tag (a RangeError in JavaScript) as the root locale.
func splitCollator(locale string) *collate.Collator {
	tag, err := language.Parse(locale)
	if err != nil {
		tag = language.Und
	}
	return collate.New(tag, collate.Loose, collate.Numeric)
}

// GroupSplitRows lists the excluded rows first, then the rest of the
// catalog, both filtered by the search.
func GroupSplitRows(input SplitGroupInput) (excluded []string, catalog []string) {
	entries, pinned, locale := input.Entries, input.Pinned, input.Locale
	collator := splitCollator(locale)
	query := FoldForSearch(clientkit.JSTrim(input.Query), locale)
	byName := func(a, b string) bool {
		x := entries[a]
		y := entries[b]
		c := collator.CompareString(x.Name, y.Name)
		if c == 0 {
			c = collator.CompareString(SplitEntryPath(x), SplitEntryPath(y))
		}
		return c < 0
	}
	shown := func(key string) bool {
		entry, ok := entries[key]
		return ok && SplitEntryMatches(entry, query, locale)
	}
	has := func(key string) bool {
		_, ok := entries[key]
		return ok
	}
	top := []string{}
	for _, key := range pinned {
		if has(key) {
			top = append(top, key)
		}
	}
	rest := []string{}
	for _, key := range input.Excluded {
		if !slices.Contains(top, key) && has(key) {
			rest = append(rest, key)
		}
	}
	sort.SliceStable(rest, func(i, j int) bool { return byName(rest[i], rest[j]) })
	taken := slices.Concat(top, rest)
	excluded = []string{}
	for _, key := range taken {
		if shown(key) {
			excluded = append(excluded, key)
		}
	}
	others := []string{}
	for _, key := range input.Catalog {
		if !slices.Contains(taken, key) && has(key) {
			others = append(others, key)
		}
	}
	sort.SliceStable(others, func(i, j int) bool { return byName(others[i], others[j]) })
	catalog = []string{}
	for _, key := range others {
		if shown(key) {
			catalog = append(catalog, key)
		}
	}
	return excluded, catalog
}

// SplitRailSummary is the settings rail's line for split tunnelling.
// config nil is the TypeScript's null.
func SplitRailSummary(load SplitLoad, config *SplitLists, t Translate) string {
	if load == "unsupported" {
		return t("settings.splitTunnel.summary.unavailable", nil)
	}
	if load != "loaded" || config == nil {
		return ""
	}
	if !config.Enabled {
		return t("settings.summary.off", nil)
	}
	parts := []string{}
	if len(config.Apps) > 0 {
		parts = append(parts, t("settings.splitTunnel.summary.apps", []Param{{"count", len(config.Apps)}}))
	}
	if len(config.Cidrs) > 0 {
		parts = append(parts, t("settings.splitTunnel.summary.ranges", []Param{{"count", len(config.Cidrs)}}))
	}
	if len(parts) > 0 {
		return strings.Join(parts, " · ")
	}
	return t("settings.splitTunnel.summary.empty", nil)
}

// SplitPickerSummary is the app picker's line: how many apps bypass.
func SplitPickerSummary(config *SplitLists, t Translate) string {
	count := 0
	if config != nil {
		count = len(config.Apps)
	}
	if count > 0 {
		return t("settings.splitTunnel.summary.apps", []Param{{"count", count}})
	}
	return t("settings.splitTunnel.apps.none", nil)
}

var appErrorKeys = map[string]string{
	splittunnel.CodeNotAbsolute:     "settings.splitTunnel.error.apps.notAbsolute",
	splittunnel.CodeTooLong:         "settings.splitTunnel.error.apps.tooLong",
	splittunnel.CodeNul:             "settings.splitTunnel.error.apps.nul",
	splittunnel.CodeUnsupportedForm: "settings.splitTunnel.error.apps.unsupportedForm",
	splittunnel.CodeSystemProcess:   "settings.splitTunnel.error.apps.systemProcess",
	splittunnel.CodeTooBroad:        "settings.splitTunnel.error.apps.tooBroad",
	splittunnel.CodeOwnImage:        "settings.splitTunnel.error.apps.ownImage",
	splittunnel.CodeTooMany:         "settings.splitTunnel.error.apps.tooMany",
	splittunnel.CodeDuplicate:       "settings.splitTunnel.error.apps.duplicate",
}

// SplitAppErrorText is the message for an app the service refused.
func SplitAppErrorText(code string, t Translate) string {
	key, ok := appErrorKeys[code]
	if !ok {
		key = "settings.splitTunnel.error.apps.invalid"
	}
	return t(key, nil)
}

var cidrTokenErrorKeys = map[string]string{
	splittunnel.CodeNotIPv4:        "settings.splitTunnel.error.cidrs.notIPv4",
	splittunnel.CodePrefixTooShort: "settings.splitTunnel.error.cidrs.prefixTooShort",
}

var cidrListErrorKeys = map[string]string{
	splittunnel.CodeTooMany:       "settings.splitTunnel.error.cidrs.tooMany",
	splittunnel.CodeTooManyRoutes: "settings.splitTunnel.error.cidrs.tooManyRoutes",
}

// IsolateLtr is a left-to-right isolate: keeps a path or address intact
// inside right-to-left text.
func IsolateLtr(text string) string {
	return "\u2066" + text + "\u2069"
}

// IsolateAuto is a first-strong isolate, for names that may be in either
// direction.
func IsolateAuto(text string) string {
	return "\u2068" + text + "\u2069"
}

// SplitCidrErrorText is one sentence per kind of problem in the ranges
// field, naming the entries it applies to.
func SplitCidrErrorText(invalid []splittunnel.Invalid, t Translate) string {
	// tokens and lists are the TypeScript's Map and Set, in insertion order.
	tokenKeys := []string{}
	tokens := map[string][]string{}
	lists := []string{}
	for _, item := range invalid {
		if item.Field != "cidrs" {
			continue
		}
		if listKey, ok := cidrListErrorKeys[item.Code]; ok {
			if !slices.Contains(lists, listKey) {
				lists = append(lists, listKey)
			}
			continue
		}
		key, ok := cidrTokenErrorKeys[item.Code]
		if !ok {
			key = "settings.splitTunnel.error.cidrs.invalid"
		}
		values, seen := tokens[key]
		if item.Value != nil && !slices.Contains(values, *item.Value) {
			values = append(values, *item.Value)
		}
		if !seen {
			tokenKeys = append(tokenKeys, key)
		}
		tokens[key] = values
	}
	sentences := []string{}
	for _, key := range tokenKeys {
		isolated := make([]string, len(tokens[key]))
		for i, value := range tokens[key] {
			isolated[i] = IsolateLtr(value)
		}
		entries := strings.Join(isolated, ", ")
		if entries == "" {
			entries = "—"
		}
		sentences = append(sentences, t(key, []Param{{"entries", entries}}))
	}
	for _, key := range lists {
		sentences = append(sentences, t(key, nil))
	}
	return strings.Join(sentences, " ")
}

// SplitRangesSaveError is the ranges field's error after a refused save. A
// refusal over a stored app alone still says the ranges weren't saved, and
// which app to fix first.
func SplitRangesSaveError(invalid []splittunnel.Invalid, platform string, t Translate) string {
	ranges := SplitCidrErrorText(invalid, t)
	if ranges != "" || !slices.ContainsFunc(invalid, func(item splittunnel.Invalid) bool { return item.Field == "apps" }) {
		return ranges
	}
	names := []string{} // a Set in the TypeScript
	for _, item := range invalid {
		if item.Field == "apps" && item.Value != nil && *item.Value != "" {
			name := IsolateAuto(FallbackSplitEntry(*item.Value, platform).Name)
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	apps := strings.Join(names, ", ")
	if apps == "" {
		apps = "—"
	}
	return t("settings.splitTunnel.ranges.blockedByApps", []Param{{"apps", apps}})
}

// SplitInvalidRule is one entry of SplitInvalidByRule's map.
type SplitInvalidRule struct {
	Key  string
	Code string
}

// SplitInvalidByRule maps the apps half of a rejected write back to the
// rows it names. The result is the TypeScript's Map, in insertion order: a
// rule named again keeps its place and takes the later code.
func SplitInvalidByRule(invalid []splittunnel.Invalid, platform string) []SplitInvalidRule {
	out := []SplitInvalidRule{}
	for _, item := range invalid {
		if item.Field == "apps" && item.Value != nil && *item.Value != "" {
			key := "rule:" + SplitRuleKey(*item.Value, platform)
			if i := slices.IndexFunc(out, func(r SplitInvalidRule) bool { return r.Key == key }); i >= 0 {
				out[i].Code = item.Code
			} else {
				out = append(out, SplitInvalidRule{key, item.Code})
			}
		}
	}
	return out
}

var appsUnavailableKeys = map[string]string{
	"classifierFailed":  "settings.splitTunnel.appsUnavailable.classifierFailed",
	"egressFailed":      "settings.splitTunnel.appsUnavailable.egressFailed",
	"permitFailed":      "settings.splitTunnel.appsUnavailable.permitFailed",
	"stackFailed":       "settings.splitTunnel.appsUnavailable.stackFailed",
	"strictReversePath": "settings.splitTunnel.appsUnavailable.strictReversePath",
}

// SplitAppsNote says why excluded apps can't bypass; Blocking when the
// service can't exclude apps at all.
type SplitAppsNote struct {
	Text     string `json:"text"`
	Blocking bool   `json:"blocking"`
}

// SplitAppsUnavailable is why excluded apps can't bypass, or nil when they
// can.
func SplitAppsUnavailable(appsSupported bool, unavailableReason string, t Translate) *SplitAppsNote {
	reason := unavailableReason
	if !appsSupported {
		key, ok := appsUnavailableKeys[reason]
		if !ok {
			key = "settings.splitTunnel.appsUnavailable.unsupportedOS"
		}
		return &SplitAppsNote{Text: t(key, nil), Blocking: true}
	}
	if reason == "" {
		return nil
	}
	key, ok := appsUnavailableKeys[reason]
	if !ok {
		key = "settings.splitTunnel.appsUnavailable.unknown"
	}
	return &SplitAppsNote{Text: t(key, nil), Blocking: false}
}

// SplitNoteTone is how a note reads: "error", "warn" or "muted".
type SplitNoteTone = string

// SplitPaneNote is the picker's standing note.
type SplitPaneNote struct {
	Text   string        `json:"text"`
	Tone   SplitNoteTone `json:"tone"`
	TurnOn bool          `json:"turnOn"`
}

// SplitPaneNoteFor is the picker's standing note: why apps can't bypass, or
// else that the master switch is off. enabled nil is the TypeScript's null.
func SplitPaneNoteFor(apps *SplitAppsNote, enabled *bool, t Translate) *SplitPaneNote {
	if apps != nil {
		tone := "warn"
		if apps.Blocking {
			tone = "error"
		}
		return &SplitPaneNote{Text: apps.Text, Tone: tone, TurnOn: false}
	}
	if enabled != nil && !*enabled {
		return &SplitPaneNote{Text: t("settings.splitTunnel.paneOff", nil), Tone: "warn", TurnOn: true}
	}
	return nil
}

// ChildOpKind is a DOM call PlaceChildren asks for.
type ChildOpKind string

const (
	ChildRemove ChildOpKind = "remove" // parent.removeChild(node)
	ChildMove   ChildOpKind = "move"   // parent.moveBefore(node, before)
	ChildInsert ChildOpKind = "insert" // parent.insertBefore(node, before)
)

// ChildOp is one step of PlaceChildren: Before is the reference node, or
// none when AtEnd (the DOM's null).
type ChildOp[N comparable] struct {
	Kind   ChildOpKind
	Node   N
	Before N
	AtEnd  bool
}

// PlaceChildren puts nodes in a parent whose children are current, in
// order, moving rows that stay instead of detaching them: a detached row
// that had keyboard focus would drop it to <body>. It returns the DOM calls
// to make, in order.
func PlaceChildren[N comparable](current []N, nodes []N) []ChildOp[N] {
	ops := []ChildOp[N]{}
	children := []N{}
	for _, child := range current {
		if !slices.Contains(nodes, child) {
			ops = append(ops, ChildOp[N]{Kind: ChildRemove, Node: child})
		} else {
			children = append(children, child)
		}
	}
	// next is parent.firstChild, then the sibling after each node in place;
	// len(children) stands for null.
	next := 0
	for _, node := range nodes {
		if next < len(children) && node == children[next] {
			next++
			continue
		}
		var op ChildOp[N]
		if at := slices.Index(children, node); at >= 0 {
			op = ChildOp[N]{Kind: ChildMove, Node: node}
			children = slices.Delete(children, at, at+1)
			if at < next {
				next--
			}
		} else {
			op = ChildOp[N]{Kind: ChildInsert, Node: node}
		}
		if next < len(children) {
			op.Before = children[next]
		} else {
			op.AtEnd = true
		}
		children = slices.Insert(children, next, node)
		next++
		ops = append(ops, op)
	}
	return ops
}

var unsupportedKeys = map[string]string{
	"flatpak":  "settings.splitTunnel.apps.unsupported.flatpak",
	"appimage": "settings.splitTunnel.apps.unsupported.appimage",
	"script":   "settings.splitTunnel.apps.unsupported.script",
}

// SplitRowNote is the line under a row's path.
type SplitRowNote struct {
	Text string        `json:"text"`
	Tone SplitNoteTone `json:"tone"`
}

// SplitRowNoteFor is the line under a row's path: a rejection first, then
// what's wrong with the app, then caveats. invalid "" is the TypeScript's
// undefined.
func SplitRowNoteFor(entry splittunnel.AppEntry, invalid string, t Translate) *SplitRowNote {
	if invalid != "" {
		return &SplitRowNote{Text: SplitAppErrorText(invalid, t), Tone: "error"}
	}
	if entry.Missing {
		return &SplitRowNote{Text: t("settings.splitTunnel.apps.missing", nil), Tone: "error"}
	}
	if entry.Rule == "" {
		key := "settings.splitTunnel.apps.unsupported.script"
		if entry.Unsupported != "" {
			// An unknown kind finds no key: "" where the TypeScript passes undefined.
			key = unsupportedKeys[entry.Unsupported]
		}
		return &SplitRowNote{Text: t(key, nil), Tone: "muted"}
	}
	name := IsolateAuto(entry.Name)
	if entry.Warning == "inherits" {
		return &SplitRowNote{Text: t("settings.splitTunnel.apps.inherits", []Param{{"name", name}}), Tone: "warn"}
	}
	if entry.Warning == "mayNotWork" {
		return &SplitRowNote{Text: t("settings.splitTunnel.apps.mayNotWork", []Param{{"name", name}}), Tone: "warn"}
	}
	return nil
}

// SplitCidrsAdjusted reports whether the service stored a different set
// than was typed, e.g. 10.1.2.3/8 kept as 10.0.0.0/8.
func SplitCidrsAdjusted(typed string, stored []string) bool {
	asTyped := []string{} // a Set in the TypeScript
	for _, token := range clientkit.JSSplitRun(typed, ",;") {
		if len(token) == 0 {
			continue
		}
		if !strings.Contains(token, "/") {
			token += "/32"
		}
		if !slices.Contains(asTyped, token) {
			asTyped = append(asTyped, token)
		}
	}
	kept := map[string]bool{}
	for _, cidr := range stored {
		kept[cidr] = true
	}
	if len(asTyped) != len(kept) {
		return true
	}
	for _, token := range asTyped {
		if !kept[token] {
			return true
		}
	}
	return false
}

// SplitStatusSummary is the optional splitTunnel block of a /status reply.
type SplitStatusSummary struct {
	Enabled           bool
	Rules             float64
	Pending           bool
	UnavailableReason string
	CidrsDropped      bool
}

// SplitStatusOf reads the optional splitTunnel block of a /status reply
// (decoded JSON, as clientkit takes `unknown`); nil when an older service
// leaves it out.
func SplitStatusOf(status any) *SplitStatusSummary {
	object, ok := status.(map[string]any)
	if !ok {
		return nil
	}
	var value map[string]any
	switch block := object["splitTunnel"].(type) {
	case map[string]any:
		value = block
	case []any:
		value = map[string]any{} // an array is an object too, with none of these keys
	default:
		return nil
	}
	count := func(key string) float64 {
		if n, ok := value[key].(float64); ok && n > 0 {
			return n
		}
		return 0
	}
	reason, _ := value["unavailableReason"].(string)
	return &SplitStatusSummary{
		Enabled:           value["enabled"] == true,
		Rules:             count("appCount") + count("cidrCount"),
		Pending:           value["pending"] == true,
		UnavailableReason: reason,
		CidrsDropped:      value["cidrsDropped"] == true,
	}
}

// SplitChipVisible reports whether the hero chip shows: a connected
// tunnel, split tunnelling on, and something excluded.
func SplitChipVisible(connected bool, status any) bool {
	split := SplitStatusOf(status)
	return connected && split != nil && split.Enabled && split.Rules > 0
}
