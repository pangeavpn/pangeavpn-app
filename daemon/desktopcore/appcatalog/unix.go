package appcatalog

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/splittunnel"
)

// MacAppDirs is where macOS keeps applications, the user's own last.
func MacAppDirs(home string) []string {
	dirs := []string{"/Applications", "/Applications/Utilities", "/System/Applications", "/System/Applications/Utilities"}
	if home != "" {
		dirs = append(dirs, strings.TrimRight(home, "/")+"/Applications")
	}
	return dirs
}

var ownBundle = regexp.MustCompile(`(^|/)pangeavpn\.app$`)

// MacBundleCandidate is a bundle's row, or nil for a non-bundle or our own.
func MacBundleCandidate(bundlePath string, ownRules []string) *CatalogCandidate {
	rule := strings.TrimRight(bundlePath, "/")
	if !hasSuffixFold(rule, ".app") || ownBundle.MatchString(lowerASCII(rule)) {
		return nil
	}
	key := splittunnel.SplitRuleKey(rule, "darwin")
	if slices.ContainsFunc(ownRules, func(own string) bool { return splittunnel.SplitRuleKey(own, "darwin") == key }) {
		return nil
	}
	return &CatalogCandidate{
		AppEntry: AppEntry{
			ID:      "mac:" + key,
			Name:    DisplayNameForRule(rule, "darwin"),
			Rule:    rule,
			Exe:     rule,
			Kind:    "bundle",
			Warning: WarningFor(rule, "darwin"),
		},
		IconSource: &IconSource{Kind: "exe", Path: rule},
	}
}

var macBundleRoot = regexp.MustCompile(`^(/` + reNT + `*?[^/]\.app)(?:/|$)`)

// MacBundleRoot is the outermost bundle a picked path sits in, so a helper
// app nested inside never becomes the rule.
func MacBundleRoot(path string) (string, bool) {
	return submatch(macBundleRoot, path)
}

// DesktopEntry is the [Desktop Entry] group of a .desktop file. Like the TS
// record it lists its keys in JavaScript's property order.
type DesktopEntry struct {
	keys   []string
	values map[string]string
}

// NewDesktopEntry builds an entry from key/value pairs, in order; a repeated
// key keeps its first value.
func NewDesktopEntry(pairs ...[2]string) *DesktopEntry {
	e := &DesktopEntry{values: map[string]string{}}
	for _, p := range pairs {
		e.setFirst(p[0], p[1])
	}
	return e
}

func (e *DesktopEntry) setFirst(key, value string) {
	if _, ok := e.values[key]; ok {
		return
	}
	e.keys = append(e.keys, key)
	e.values[key] = value
}

// Get returns a key's value, and whether the key is there at all.
func (e *DesktopEntry) Get(key string) (string, bool) {
	if e == nil {
		return "", false
	}
	v, ok := e.values[key]
	return v, ok
}

func (e *DesktopEntry) get(key string) string {
	v, _ := e.Get(key)
	return v
}

// Keys lists the keys in Object.keys order.
func (e *DesktopEntry) Keys() []string { return clientkit.JSPropertyOrder(e.keys) }

// MarshalJSON writes the keys in Object.keys order.
func (e *DesktopEntry) MarshalJSON() ([]byte, error) {
	return marshalOrdered(e.keys, func(k string) any { return e.values[k] })
}

// UnmarshalJSON reads a JSON object; its key order is lost, which no lookup
// depends on.
func (e *DesktopEntry) UnmarshalJSON(b []byte) error {
	var m map[string]string
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	*e = DesktopEntry{values: map[string]string{}}
	for k, v := range m {
		e.setFirst(k, v)
	}
	return nil
}

// unescapeDesktopValue undoes \s \n \t \r \\ left to right.
func unescapeDesktopValue(value string) string {
	var b strings.Builder
	for i := 0; i < len(value); i++ {
		if value[i] == '\\' && i+1 < len(value) {
			switch value[i+1] {
			case 's':
				b.WriteByte(' ')
				i++
				continue
			case 'n':
				b.WriteByte('\n')
				i++
				continue
			case 't':
				b.WriteByte('\t')
				i++
				continue
			case 'r':
				b.WriteByte('\r')
				i++
				continue
			case '\\':
				b.WriteByte('\\')
				i++
				continue
			}
		}
		b.WriteByte(value[i])
	}
	return b.String()
}

// ParseDesktopEntry reads the [Desktop Entry] group of a .desktop file,
// string escapes undone; nil if the group is absent.
func ParseDesktopEntry(text string) *DesktopEntry {
	keys := NewDesktopEntry()
	inMain := false
	seenMain := false
	for _, raw := range splitLines(text) {
		line := clientkit.JSTrim(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			inMain = line == "[Desktop Entry]"
			seenMain = seenMain || inMain
			continue
		}
		if !inMain {
			continue
		}
		eq := strings.Index(line, "=")
		if eq <= 0 {
			continue
		}
		keys.setFirst(clientkit.JSTrim(line[:eq]), unescapeDesktopValue(clientkit.JSTrim(line[eq+1:])))
	}
	if !seenMain {
		return nil
	}
	return keys
}

// DesktopFileID is the desktop-file ID of file under baseDir: its relative
// path with / turned into -.
func DesktopFileID(baseDir, file string) string {
	base := strings.TrimRight(baseDir, "/")
	// file.slice(base.length + 1), where length counts UTF-16 code units.
	return strings.ReplaceAll(sliceUTF16(file, clientkit.JSLength(base)+1), "/", "-")
}

func isTrue(value string) bool {
	return clientkit.JSToLower(clientkit.JSTrim(value)) == "true"
}

func desktopList(value string) []string {
	var out []string
	for _, item := range strings.Split(value, ";") {
		if item = clientkit.JSToLower(clientkit.JSTrim(item)); item != "" {
			out = append(out, item)
		}
	}
	return out
}

// IsDesktopEntryShown is whether a menu would list the entry on these desktops.
func IsDesktopEntryShown(keys *DesktopEntry, currentDesktops []string) bool {
	if keys.get("Type") != "Application" || keys.get("Name") == "" || keys.get("Exec") == "" {
		return false
	}
	if isTrue(keys.get("NoDisplay")) || isTrue(keys.get("Hidden")) || isTrue(keys.get("Terminal")) {
		return false
	}
	current := make([]string, len(currentDesktops))
	for i, desktop := range currentDesktops {
		current[i] = clientkit.JSToLower(desktop)
	}
	only := desktopList(keys.get("OnlyShowIn"))
	if len(only) > 0 && !slices.ContainsFunc(only, func(d string) bool { return slices.Contains(current, d) }) {
		return false
	}
	return !slices.ContainsFunc(desktopList(keys.get("NotShowIn")), func(d string) bool { return slices.Contains(current, d) })
}

// SelectDesktopEntries has desktop-file-ID semantics: the first file with an
// ID wins even when it hides the app, so a user's Hidden=true copy shadows
// the system one. keys may return nil for a file that did not parse.
func SelectDesktopEntries[T any](found []T, id func(T) string, keys func(T) *DesktopEntry, currentDesktops []string) []T {
	seen := map[string]bool{}
	shown := []T{}
	for _, item := range found {
		if seen[id(item)] {
			continue
		}
		seen[id(item)] = true
		if k := keys(item); k != nil && IsDesktopEntryShown(k, currentDesktops) {
			shown = append(shown, item)
		}
	}
	return shown
}

func isFieldCode(token string) bool {
	return len(token) == 2 && token[0] == '%' && strings.IndexByte("fFuUickdDnNvm", token[1]) >= 0
}

// dropPercentCodes is .replace(/%(.)/g, ...): %% becomes %, any other % and
// the code unit after it go. JavaScript would cut an astral character in
// half there, leaving a lone surrogate no Go string can hold; U+FFFD stands
// in for it, which is also what that string becomes on its way to Go.
func dropPercentCodes(token string) string {
	var b strings.Builder
	for i := 0; i < len(token); {
		r, size := utf8.DecodeRuneInString(token[i:])
		if r == '%' && i+1 < len(token) {
			next, nsize := utf8.DecodeRuneInString(token[i+1:])
			if !isLineTerminator(next) {
				switch {
				case next == '%':
					b.WriteByte('%')
				case next > 0xffff:
					b.WriteRune(utf8.RuneError)
				}
				i += 1 + nsize
				continue
			}
		}
		b.WriteString(token[i : i+size])
		i += size
	}
	return b.String()
}

// TokenizeExec splits Exec= per the Desktop Entry spec: double quotes with
// \" \` \$ \\ escapes, field codes dropped, %% kept as %. ok is false on an
// unbalanced quote.
func TokenizeExec(exec string) ([]string, bool) {
	var out []string
	var current strings.Builder
	inToken := false
	quoted := false
	for i := 0; i < len(exec); i++ {
		char := exec[i]
		if quoted {
			if char == '\\' && i+1 < len(exec) && strings.IndexByte("\"`$\\", exec[i+1]) >= 0 {
				i++
				current.WriteByte(exec[i])
			} else if char == '"' {
				quoted = false
			} else {
				current.WriteByte(char)
			}
			continue
		}
		switch {
		case char == '"':
			quoted = true
			inToken = true
		case char == ' ' || char == '\t' || char == '\n':
			if inToken {
				out = append(out, current.String())
			}
			current.Reset()
			inToken = false
		case char == '\\' && i+1 < len(exec):
			i++
			current.WriteByte(exec[i])
			inToken = true
		default:
			current.WriteByte(char)
			inToken = true
		}
	}
	if quoted {
		return nil, false
	}
	if inToken {
		out = append(out, current.String())
	}
	tokens := []string{}
	for _, token := range out {
		if !isFieldCode(token) {
			tokens = append(tokens, dropPercentCodes(token))
		}
	}
	return tokens, true
}

func posixBasename(path string) string { return lastSegment(path, "linux") }

func posixDirname(path string) string {
	trimmed := strings.TrimRight(path, "/")
	at := strings.LastIndex(trimmed, "/")
	if at <= 0 {
		return "/"
	}
	return trimmed[:at]
}

var envAssignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// splitStringArg reports whether token is -S<x> or --split-string=<x>, with
// <x> starting with anything but a line terminator, and returns <x>.
func splitStringArg(token string) (string, bool) {
	for _, prefix := range []string{"-S", "--split-string="} {
		if rest, ok := strings.CutPrefix(token, prefix); ok {
			if r, _, ok := runeAt(rest, 0); ok && !isLineTerminator(r) {
				return rest, true
			}
			return "", false
		}
	}
	return "", false
}

// StripEnvPrefix drops a leading `env` with its options and VAR=value assignments.
func StripEnvPrefix(argv []string) []string {
	if len(argv) == 0 || posixBasename(argv[0]) != "env" {
		return append([]string{}, argv...)
	}
	rest := argv[1:]
	tokenize := func(s string) []string {
		tokens, _ := TokenizeExec(s)
		return tokens
	}
loop:
	for {
		if len(rest) == 0 {
			return []string{}
		}
		token := rest[0]
		switch {
		case token == "--":
			rest = rest[1:]
			break loop
		case token == "-S" || token == "--split-string":
			next := ""
			if len(rest) > 1 {
				next = rest[1]
			}
			tail := rest[min(2, len(rest)):]
			rest = append(tokenize(next), tail...)
			continue
		}
		if inner, ok := splitStringArg(token); ok {
			rest = append(tokenize(inner), rest[1:]...)
			continue
		}
		if token == "-u" || token == "--unset" || token == "-C" || token == "--chdir" {
			rest = rest[min(2, len(rest)):]
			continue
		}
		if strings.HasPrefix(token, "-") || envAssignment.MatchString(token) {
			rest = rest[1:]
			continue
		}
		break
	}
	for len(rest) > 0 && envAssignment.MatchString(rest[0]) {
		rest = rest[1:]
	}
	return append([]string{}, rest...)
}

var interpreter = regexp.MustCompile(`^(sh|bash|dash|zsh|fish|ksh|mksh|csh|tcsh|env|python[\d.]*|pypy[\d.]*|perl[\d.]*|ruby[\d.]*|node|nodejs|java|mono|php[\d.]*|lua[\d.]*|gjs|electron\d*|wine\w*|flatpak|bwrap|snap|snap-confine|xdg-open|gtk-launch|gio|kioclient\d*|systemd` + reNT + `*|sudo|pkexec|nice|ionice|firejail|sg|setsid|nohup)$`)

// IsLinuxInterpreter is whether path names a shell, interpreter or launcher,
// which would run something else under its own name.
func IsLinuxInterpreter(path string) bool {
	return interpreter.MatchString(posixBasename(path))
}

// ExecutableHead is what a file's first bytes say it is: "elf", "appimage",
// "script" or "other".
type ExecutableHead = string

// ClassifyExecutableHead reads a file's first bytes.
func ClassifyExecutableHead(head []byte) ExecutableHead {
	if len(head) >= 4 && head[0] == 0x7f && head[1] == 0x45 && head[2] == 0x4c && head[3] == 0x46 {
		if len(head) >= 11 && head[8] == 0x41 && head[9] == 0x49 && head[10] == 0x02 {
			return "appimage"
		}
		return "elf"
	}
	if len(head) >= 2 && head[0] == 0x23 && head[1] == 0x21 {
		return "script"
	}
	return "other"
}

func nonEmptyParts(path string) []string {
	var parts []string
	for _, p := range strings.Split(path, "/") {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return parts
}

// ScriptRuleDir is a wrapper script's app-private folder (stepping out of a
// trailing bin), or false when that folder is shared: /usr/bin/byobu must
// never become /usr/.
func ScriptRuleDir(scriptPath, home string) (string, bool) {
	dir := posixDirname(scriptPath)
	if posixBasename(dir) == "bin" {
		dir = posixDirname(dir)
	}
	parts := nonEmptyParts(dir)
	part := func(i int) string {
		if i < len(parts) {
			return parts[i]
		}
		return ""
	}
	a, b, c := part(0), part(1), part(2)
	keep := 0
	switch {
	case a == "opt" && len(parts) >= 2:
		keep = len(parts)
	case a == "usr" && (b == "lib" || b == "lib64" || b == "libexec" || b == "share") && len(parts) >= 3:
		if !(strings.Contains(c, "-linux-gnu") && len(parts) < 4) {
			keep = len(parts)
		}
	case a == "usr" && b == "local" && (c == "lib" || c == "share") && len(parts) >= 4:
		keep = len(parts)
	case a == "nix" && b == "store" && len(parts) >= 3:
		keep = 3
	case home != "":
		homeParts := nonEmptyParts(home)
		underHome := len(homeParts) > 0
		for i, p := range homeParts {
			if i >= len(parts) || parts[i] != p {
				underHome = false
				break
			}
		}
		if underHome && len(parts)-len(homeParts) >= 2 {
			keep = len(parts)
		}
	}
	if keep == 0 {
		return "", false
	}
	return "/" + strings.Join(parts[:keep], "/") + "/", true
}

var (
	flatpakID   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*(\.[A-Za-z0-9_-]+){2,}$`)
	snapName    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*(_[a-z0-9]+)?$`)
	snapBinPath = regexp.MustCompile(`^/snap/bin/([^/]+)$`)
	snapPath    = regexp.MustCompile(`^/snap/([^/]+)/` + reNT)
	flatpakPath = regexp.MustCompile(`^(/` + reNT + `*/flatpak)/app/([^/]+)/` + reNT)
)

func flatpakAppID(keys *DesktopEntry, argv []string) (string, bool) {
	if declared := clientkit.JSTrim(keys.get("X-Flatpak")); declared != "" {
		return declared, flatpakID.MatchString(declared)
	}
	run := slices.Index(argv, "run")
	if run < 0 {
		return "", false
	}
	for _, token := range argv[run+1:] {
		if !strings.HasPrefix(token, "-") {
			return token, flatpakID.MatchString(token)
		}
	}
	return "", false
}

func flatpakInstallation(desktopFile string, argv []string, home string) string {
	if at := strings.Index(desktopFile, "/exports/share/applications/"); at > 0 {
		return desktopFile[:at]
	}
	if slices.Contains(argv, "--user") && home != "" {
		return home + "/.local/share/flatpak"
	}
	return "/var/lib/flatpak"
}

// LinuxPackagedDir gives a picked file inside a snap or flatpak tree the
// folder rule the catalog would give it, which survives updates.
func LinuxPackagedDir(path string) (string, bool) {
	if m := snapBinPath.FindStringSubmatch(path); m != nil {
		name := strings.Split(m[1], ".")[0]
		if snapName.MatchString(name) {
			return "/snap/" + name + "/", true
		}
		return "", false
	}
	if m := snapPath.FindStringSubmatch(path); m != nil {
		if m[1] != "bin" && snapName.MatchString(m[1]) {
			return "/snap/" + m[1] + "/", true
		}
		return "", false
	}
	if m := flatpakPath.FindStringSubmatch(path); m != nil && flatpakID.MatchString(m[2]) {
		return m[1] + "/app/" + m[2] + "/", true
	}
	return "", false
}

// LinuxAppFacts is what the catalog found out about a .desktop entry.
type LinuxAppFacts struct {
	Keys        *DesktopEntry
	DesktopFile string
	Home        string
	// Argv is Exec after tokenising and stripping env.
	Argv []string
	// Resolved is argv[0] found on PATH, before symlinks are resolved; nil if not found.
	Resolved *string
	Real     *string
	// Head is "" for unknown (TS null).
	Head ExecutableHead
}

// LinuxClassification is one of three TS shapes, told apart by which
// pointer fields are set: {rule, kind, exe}, {unsupported, exe} or {skip}.
type LinuxClassification struct {
	Rule        *string
	Kind        AppKind
	Exe         string
	Unsupported *string
	Skip        *string
}

func ruleResult(rule string, kind AppKind, exe string) LinuxClassification {
	return LinuxClassification{Rule: &rule, Kind: kind, Exe: exe}
}

func unsupportedResult(why, exe string) LinuxClassification {
	return LinuxClassification{Unsupported: &why, Exe: exe}
}

// MarshalJSON writes the TS shape.
func (c LinuxClassification) MarshalJSON() ([]byte, error) {
	switch {
	case c.Skip != nil:
		return json.Marshal(map[string]string{"skip": *c.Skip})
	case c.Rule != nil:
		return json.Marshal(struct {
			Rule string `json:"rule"`
			Kind string `json:"kind"`
			Exe  string `json:"exe"`
		}{*c.Rule, c.Kind, c.Exe})
	case c.Unsupported != nil:
		return json.Marshal(struct {
			Unsupported string `json:"unsupported"`
			Exe         string `json:"exe"`
		}{*c.Unsupported, c.Exe})
	}
	return []byte("{}"), nil
}

// ClassifyLinuxApp turns an entry's facts into a rule, or says why it gets none.
func ClassifyLinuxApp(facts LinuxAppFacts) LinuxClassification {
	command := ""
	if len(facts.Argv) > 0 {
		command = facts.Argv[0]
	}
	exe := command
	switch {
	case facts.Real != nil:
		exe = *facts.Real
	case facts.Resolved != nil:
		exe = *facts.Resolved
	}
	if facts.Keys.get("X-Flatpak") != "" || posixBasename(command) == "flatpak" {
		id, ok := flatpakAppID(facts.Keys, facts.Argv)
		if !ok {
			return unsupportedResult("flatpak", exe)
		}
		return ruleResult(flatpakInstallation(facts.DesktopFile, facts.Argv, facts.Home)+"/app/"+id+"/", "dir", "")
	}
	resolved := ""
	if facts.Resolved != nil {
		resolved = *facts.Resolved
	}
	for _, path := range []string{command, resolved} {
		if !strings.HasPrefix(path, "/snap/bin/") {
			continue
		}
		instance := clientkit.JSTrim(facts.Keys.get("X-SnapInstanceName"))
		if instance == "" {
			instance = strings.Split(posixBasename(path), ".")[0]
		}
		if snapName.MatchString(instance) {
			return ruleResult("/snap/"+instance+"/", "dir", path)
		}
		break // only the first /snap/bin/ path counts
	}
	if facts.Resolved == nil || *facts.Resolved == "" || facts.Real == nil || *facts.Real == "" {
		missing := "missing"
		return LinuxClassification{Skip: &missing}
	}
	real := *facts.Real
	if hasSuffixFold(resolved, ".appimage") || hasSuffixFold(real, ".appimage") || facts.Head == "appimage" {
		return unsupportedResult("appimage", exe)
	}
	if IsLinuxInterpreter(command) || IsLinuxInterpreter(real) {
		return unsupportedResult("script", exe)
	}
	if facts.Head == "script" {
		if dir, ok := ScriptRuleDir(real, facts.Home); ok {
			return ruleResult(dir, "dir", real)
		}
		return unsupportedResult("script", exe)
	}
	return ruleResult(real, "file", real)
}

// errNoName is the TypeError linuxCandidate throws reading keys.Name.trim()
// when the entry has no Name.
type errNoName struct{}

func (errNoName) Error() string { return "Cannot read properties of undefined (reading 'trim')" }

// ErrNoName is returned by LinuxCandidate for an entry without Name=, where
// the TS code throws.
var ErrNoName error = errNoName{}

// LinuxCandidate is an entry's row, or nil for one to skip.
func LinuxCandidate(desktopID string, keys *DesktopEntry, result LinuxClassification) (*CatalogCandidate, error) {
	if result.Skip != nil {
		return nil, nil
	}
	name, ok := keys.Get("Name")
	if !ok {
		return nil, ErrNoName
	}
	candidate := &CatalogCandidate{
		AppEntry: AppEntry{
			ID:   "desktop:" + desktopID,
			Name: clientkit.JSTrim(name),
			Exe:  result.Exe,
			Kind: "file",
		},
	}
	if result.Rule != nil {
		candidate.Rule = *result.Rule
		candidate.Kind = result.Kind
	}
	if result.Unsupported != nil {
		candidate.Unsupported = *result.Unsupported
	}
	if icon := clientkit.JSTrim(keys.get("Icon")); icon != "" {
		candidate.IconSource = &IconSource{Kind: "theme", Name: icon}
	}
	warnPath := result.Exe
	if warnPath == "" {
		warnPath = strings.TrimSuffix(desktopID, ".desktop")
	}
	candidate.Warning = WarningFor(warnPath, "linux")
	return candidate, nil
}

func uniqueDirs(dirs []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, dir := range dirs {
		dir = strings.TrimRight(dir, "/")
		if !strings.HasPrefix(dir, "/") || seen[dir] {
			continue
		}
		seen[dir] = true
		out = append(out, dir)
	}
	return out
}

func xdgDataDirs(getenv func(string) string, home string) (string, []string) {
	dataHome := getenv("XDG_DATA_HOME")
	if dataHome == "" {
		dataHome = home + "/.local/share"
	}
	raw := getenv("XDG_DATA_DIRS")
	if raw == "" {
		raw = "/usr/local/share:/usr/share"
	}
	var dataDirs []string
	for _, dir := range strings.Split(raw, ":") {
		if dir != "" {
			dataDirs = append(dataDirs, dir)
		}
	}
	return dataHome, dataDirs
}

// LinuxDesktopDirs is the application dirs in priority order, plus the
// snap/flatpak exports a session started without their profile.d additions
// would miss. getenv is os.Getenv in the app; unset and empty are alike.
func LinuxDesktopDirs(getenv func(string) string, home string) []string {
	dataHome, dataDirs := xdgDataDirs(getenv, home)
	dirs := []string{dataHome + "/applications"}
	for _, dir := range dataDirs {
		dirs = append(dirs, strings.TrimRight(dir, "/")+"/applications")
	}
	dirs = append(dirs,
		"/var/lib/snapd/desktop/applications",
		"/var/lib/flatpak/exports/share/applications",
		home+"/.local/share/flatpak/exports/share/applications",
	)
	return uniqueDirs(dirs)
}

var iconSizes = []string{"scalable", "256x256", "128x128", "64x64", "48x48", "32x32"}

// LinuxIconCandidates is the files to try for an Icon= value, best first:
// hicolor by size, then pixmaps.
func LinuxIconCandidates(icon string, getenv func(string) string, home string) []string {
	name := clientkit.JSTrim(icon)
	hasImageExt := hasSuffixFold(name, ".png") || hasSuffixFold(name, ".svg")
	if strings.HasPrefix(name, "/") {
		if hasImageExt {
			return []string{name}
		}
		return []string{}
	}
	if name == "" || strings.Contains(name, "/") {
		return []string{}
	}
	dataHome, dataDirs := xdgDataDirs(getenv, home)
	files := []string{name + ".svg", name + ".png"}
	if hasImageExt {
		files = []string{name}
	}
	baseDirs := []string{home + "/.icons", dataHome + "/icons"}
	for _, dir := range dataDirs {
		baseDirs = append(baseDirs, strings.TrimRight(dir, "/")+"/icons")
	}
	baseDirs = append(baseDirs, "/var/lib/flatpak/exports/share/icons", home+"/.local/share/flatpak/exports/share/icons")
	bases := uniqueDirs(baseDirs)
	out := []string{}
	for _, size := range iconSizes {
		for _, base := range bases {
			for _, file := range files {
				if size == "scalable" && !strings.HasSuffix(file, ".svg") {
					continue
				}
				out = append(out, base+"/hicolor/"+size+"/apps/"+file)
			}
		}
	}
	var pixmaps []string
	for _, dir := range dataDirs {
		pixmaps = append(pixmaps, strings.TrimRight(dir, "/")+"/pixmaps")
	}
	for _, base := range uniqueDirs(append(pixmaps, "/usr/share/pixmaps")) {
		for _, file := range files {
			out = append(out, base+"/"+file)
		}
	}
	return out
}

// SettleWithin returns once pending is closed or d passes, whichever is first.
func SettleWithin(pending <-chan struct{}, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-pending:
	case <-timer.C:
	}
}
