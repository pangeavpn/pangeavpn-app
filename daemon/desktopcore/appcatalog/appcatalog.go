package appcatalog

// The I/O half: a port of apps/desktop/src/main/appCatalog.ts. It scans the
// machine for apps (Start-menu shortcuts and Steam/Epic games on Windows,
// bundles on macOS, .desktop entries on Linux), describes stored rules,
// hands out icons and turns a file picked in the open dialog into a rule.
// What Electron did (reading .lnk files, rendering icons, translating the
// dialog) is asked of the native shell through ShortcutReader, IconRenderer
// and Deps.Translate.

import (
	"encoding/base64"
	"errors"
	"log"
	"os"
	"os/user"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/i18n"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/splittunnel"
)

// ShortcutDetails is Electron's ShortcutDetails, the fields the catalog reads.
type ShortcutDetails struct {
	Target string
	Args   string
}

// ShortcutReader reads Windows .lnk files.
type ShortcutReader interface {
	// ReadShortcutLink is shell.readShortcutLink(path). An error is its throw
	// (not a shortcut, unreadable).
	ReadShortcutLink(path string) (ShortcutDetails, error)
}

// IconRenderer draws icons as data URLs; "" stands for an empty image
// (Electron's NativeImage.isEmpty()).
type IconRenderer interface {
	// ImageFromPath is nativeImage.createFromPath(path) resized and as a
	// data URL: .resize({width, height}).toDataURL(), or with height 0
	// .resize({width}) (aspect ratio kept). "" when the image is empty
	// (missing or not an image), which createFromPath never throws for.
	ImageFromPath(path string, width, height int) string
	// ThumbnailFromPath is (await nativeImage.createThumbnailFromPath(path,
	// {width, height})).toDataURL() on macOS; "" when empty. An error is its
	// rejection.
	ThumbnailFromPath(path string, width, height int) (string, error)
	// FileIcon is (await app.getFileIcon(path, {size: "large"})).toDataURL();
	// "" when empty. An error is its rejection.
	FileIcon(path string) (string, error)
}

// Deps is what the TS took from Node, Electron and the main process. Every
// field may be left zero for the running process's own value.
type Deps struct {
	// ExecPath is process.execPath, the app's own executable, which is never
	// offered and never accepted. Empty: os.Executable().
	ExecPath string
	// Home is os.homedir(). Empty: this user's home.
	Home string
	// Getenv is process.env[name]; ok is false when unset. Nil: os.LookupEnv.
	Getenv func(name string) (value string, ok bool)
	// FS is node:fs. Nil: OSFS.
	FS FS
	// Shortcuts reads .lnk files (Windows). Nil: every shortcut is unreadable.
	Shortcuts ShortcutReader
	// Icons renders icons. Nil: every icon but a Linux SVG is "".
	Icons IconRenderer
	// Translate is mt(key) for the dialog.splitTunnel.* strings, in the
	// current main-process locale. Nil: English.
	Translate func(key string) string
	// Locale is the default locale localeCompare sorted the catalog in (the
	// Electron main process's ICU locale). Empty: the CLDR root order.
	Locale string
	// ExecFile is child_process.execFile with windowsHide, used for reg.exe.
	// Nil: os/exec.
	ExecFile func(file string, args []string, timeout time.Duration, maxBuffer int) (stdout string, err error)
	// Logf is console.log for the scan summaries. Nil: log.Printf.
	Logf func(format string, args ...any)
}

// AppIcon is SplitTunnelIcon: an entry's icon as a data URL, "" for none.
type AppIcon struct {
	Key  string `json:"key"`
	Icon string `json:"icon"`
}

// BrowseResult is SplitTunnelBrowseResult: {ok: true, entry} or
// {ok: false, reason} with reason "ownImage" or "notAnApp".
type BrowseResult struct {
	OK     bool      `json:"ok"`
	Entry  *AppEntry `json:"entry,omitempty"`
	Reason string    `json:"reason,omitempty"`
}

func notAnApp() BrowseResult       { return BrowseResult{OK: false, Reason: "notAnApp"} }
func ownImageResult() BrowseResult { return BrowseResult{OK: false, Reason: "ownImage"} }

// FileFilter is Electron's FileFilter.
type FileFilter struct {
	Name       string   `json:"name"`
	Extensions []string `json:"extensions"`
}

// OpenDialogOptions is the part of Electron's OpenDialogOptions the picker
// sets; its JSON is the object the TS built, keys in the same order.
type OpenDialogOptions struct {
	Title       string       `json:"title"`
	ButtonLabel string       `json:"buttonLabel"`
	Properties  []string     `json:"properties"`
	DefaultPath string       `json:"defaultPath,omitempty"`
	Filters     []FileFilter `json:"filters,omitempty"`
}

type shortcutEntry struct {
	mtimeMs float64
	target  string
	args    string
}

// scanPromise is the one scan in flight, shared by every caller.
type scanPromise struct {
	done chan struct{}
	rows []CatalogCandidate
	err  error
}

// AppCatalog is createAppCatalog's object. Its methods are safe to call from
// several goroutines.
type AppCatalog struct {
	platform string
	deps     Deps
	fs       FS

	mu            sync.Mutex
	iconSources   map[string]*IconSource // a key set to nil is TS null
	iconCache     map[string]string
	shortcutCache map[string]shortcutEntry
	catalog       []CatalogCandidate
	loaded        bool // catalog !== null
	byRule        map[string]CatalogCandidate
	scanning      *scanPromise
}

// hostPlatform is process.platform for this process.
func hostPlatform() string {
	if runtime.GOOS == "windows" {
		return "win32"
	}
	return runtime.GOOS
}

func detectHome() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return home
	}
	if u, err := user.Current(); err == nil {
		return u.HomeDir
	}
	return ""
}

// CreateAppCatalog is createAppCatalog. platform is process.platform in
// Node's spelling ("win32", "darwin", "linux"); empty means this process's.
func CreateAppCatalog(platform string, deps Deps) *AppCatalog {
	if platform == "" {
		platform = hostPlatform()
	}
	if deps.ExecPath == "" {
		deps.ExecPath, _ = os.Executable()
	}
	if deps.Home == "" {
		deps.Home = detectHome()
	}
	if deps.Getenv == nil {
		deps.Getenv = os.LookupEnv
	}
	if deps.FS == nil {
		deps.FS = OSFS{}
	}
	if deps.Translate == nil {
		deps.Translate = func(key string) string { return i18n.MT(i18n.DefaultLocale, key, nil) }
	}
	if deps.ExecFile == nil {
		deps.ExecFile = execFile
	}
	if deps.Logf == nil {
		deps.Logf = log.Printf
	}
	return &AppCatalog{
		platform:      platform,
		deps:          deps,
		fs:            deps.FS,
		iconSources:   map[string]*IconSource{},
		iconCache:     map[string]string{},
		shortcutCache: map[string]shortcutEntry{},
		byRule:        map[string]CatalogCandidate{},
	}
}

// getenv is process.env[name] ?? "".
func (c *AppCatalog) getenv(name string) string {
	value, _ := c.deps.Getenv(name)
	return value
}

func (c *AppCatalog) ownImages() []string {
	return splittunnel.ProtectRulesFor(c.deps.ExecPath, c.platform)
}

// remember records where the entry under id gets its icon; c.mu must be held.
func (c *AppCatalog) remember(candidate CatalogCandidate, id string) {
	c.iconSources[id] = candidate.IconSource
}

func (c *AppCatalog) rememberLocked(candidate CatalogCandidate, id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.remember(candidate, id)
}

// knownRule is byRule.get(splitRuleKey(rule, platform)).
func (c *AppCatalog) knownRule(rule string) (CatalogCandidate, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	known, ok := c.byRule[splittunnel.SplitRuleKey(rule, c.platform)]
	return known, ok
}

// mtimeMs is Node's Stats.mtimeMs: milliseconds as a double.
func mtimeMs(t time.Time) float64 {
	return float64(t.Unix())*1e3 + float64(t.Nanosecond())/1e6
}

// readShortcut reads a .lnk, cached while its mtime stays put; ok is false
// when it cannot be read.
func (c *AppCatalog) readShortcut(file string) (ShortcutDetails, bool) {
	info, err := c.fs.Stat(file)
	if err != nil {
		return ShortcutDetails{}, false
	}
	mtime := mtimeMs(info.ModTime())
	c.mu.Lock()
	cached, ok := c.shortcutCache[file]
	c.mu.Unlock()
	if ok && cached.mtimeMs == mtime {
		return ShortcutDetails{Target: cached.target, Args: cached.args}, true
	}
	if c.deps.Shortcuts == nil {
		return ShortcutDetails{}, false
	}
	link, err := c.deps.Shortcuts.ReadShortcutLink(file)
	if err != nil {
		return ShortcutDetails{}, false
	}
	c.mu.Lock()
	c.shortcutCache[file] = shortcutEntry{mtimeMs: mtime, target: link.Target, args: link.Args}
	c.mu.Unlock()
	return link, true
}

// isAppManifestName is /^appmanifest_\d+\.acf$/i.
func isAppManifestName(name string) bool {
	lower := lowerASCII(name)
	if !strings.HasPrefix(lower, "appmanifest_") || !strings.HasSuffix(lower, ".acf") {
		return false
	}
	return isDigits(lower[len("appmanifest_") : len(lower)-len(".acf")])
}

// steamLibraryGames lists the games of the Steam install at root; ok is
// false when root holds no Steam at all.
func (c *AppCatalog) steamLibraryGames(root string, icons map[string]string) ([]CatalogCandidate, bool) {
	vdf, found := c.readText(root + `\steamapps\libraryfolders.vdf`)
	if !found {
		vdf, found = c.readText(root + `\config\libraryfolders.vdf`)
	}
	if !found && !c.exists(root+`\steamapps`) {
		return nil, false
	}
	games := []CatalogCandidate{}
	for _, library := range SteamLibraryPaths(vdf, root) {
		steamapps := library + `\steamapps`
		for _, name := range c.listNames(steamapps) {
			if !isAppManifestName(name) {
				continue
			}
			manifest := ParseAppManifest(c.readTextOr(steamapps + `\` + name))
			if manifest == nil {
				continue
			}
			game := SteamGameCandidate(library, *manifest, icons[manifest.AppID])
			if game != nil && c.exists(game.Rule) {
				games = append(games, *game)
			}
		}
	}
	return games, true
}

func (c *AppCatalog) steamGames(env WinEnv, roots []string, icons map[string]string) []CatalogCandidate {
	tried := map[string]bool{}
	attempt := func(root string) ([]CatalogCandidate, bool) {
		if root == "" || tried[clientkit.JSToLower(root)] {
			return nil, false
		}
		tried[clientkit.JSToLower(root)] = true
		return c.steamLibraryGames(root, icons)
	}
	for _, root := range roots {
		if games, ok := attempt(root); ok {
			return games
		}
	}
	regPath, _ := c.regSteamPath(env)
	if games, ok := attempt(regPath); ok {
		return games
	}
	x86 := ""
	if env.ProgramFilesX86 != "" {
		x86 = env.ProgramFilesX86 + `\Steam`
	}
	if games, ok := attempt(x86); ok {
		return games
	}
	return []CatalogCandidate{}
}

func (c *AppCatalog) epicGames(env WinEnv) []CatalogCandidate {
	games := []CatalogCandidate{}
	if env.ProgramData == "" {
		return games
	}
	dir := env.ProgramData + `\Epic\EpicGamesLauncher\Data\Manifests`
	for _, name := range c.listNames(dir) {
		if !strings.HasSuffix(clientkit.JSToLower(name), ".item") {
			continue
		}
		game := EpicGameCandidate(c.readTextOr(dir+`\`+name), env)
		if game != nil && c.exists(game.Rule) {
			games = append(games, *game)
		}
	}
	return games
}

func (c *AppCatalog) winEnv() WinEnv { return WinEnvFrom(c.getenv) }

func (c *AppCatalog) scanWindows() ([]CatalogCandidate, error) {
	env := c.winEnv()
	files := []string{}
	for _, base := range []string{env.ProgramData, env.AppData} {
		if base == "" {
			continue
		}
		var found []string
		c.walk(base+`\Microsoft\Windows\Start Menu\Programs`, []string{".lnk", ".url"}, 6, &found)
		files = append(files, found...)
	}
	self := c.ownImages()
	shortcuts := []CatalogCandidate{}
	steamIcons := map[string]string{}
	steamRoots := []string{}
	unreadable := 0
	skipped := 0
	// The TS yielded to the event loop every ten files; this runs on the
	// caller's goroutine and has no loop to yield to.
	for _, file := range files {
		if strings.HasSuffix(clientkit.JSToLower(file), ".url") {
			shortcut := ParseInternetShortcut(c.readTextOr(file))
			appID, ok := SteamAppIDFromURL(shortcut.URL)
			if !ok || appID == "" || shortcut.IconFile == "" {
				continue
			}
			steamIcons[appID] = WinNormalize(shortcut.IconFile)
			if root, ok := SteamRootFromIconFile(shortcut.IconFile); ok && root != "" {
				steamRoots = append(steamRoots, root)
			}
			continue
		}
		link, ok := c.readShortcut(file)
		if !ok {
			unreadable++
			continue
		}
		shortcut := WinShortcut{Name: trimSuffixFold(lastSegment(file, "win32"), ".lnk"), Target: link.Target, Args: link.Args}
		real, resolved := "", false
		if WinShortcutSkipReason(shortcut, env, self) == "" {
			real, resolved = c.realWinPath(link.Target)
		}
		if !resolved || real == "" || WinShortcutSkipReason(WinShortcut{Name: shortcut.Name, Target: real, Args: shortcut.Args}, env, self) != "" {
			skipped++
			continue
		}
		derived, err := DeriveWinRule(real, link.Args, env, winProbe{c})
		if err != nil {
			return nil, err
		}
		shortcuts = append(shortcuts, WinCandidate(shortcut.Name, derived, link.Args))
	}
	games := append(c.steamGames(env, steamRoots, steamIcons), c.epicGames(env)...)
	gameRules := make([]string, len(games))
	for i, game := range games {
		gameRules[i] = game.Rule
	}
	covered := DropCoveredByDirs(shortcuts, gameRules, "win32")
	c.deps.Logf("split tunnel catalog: %d shortcuts, %d unreadable, %d skipped, %d games", len(files), unreadable, skipped, len(games))
	return DedupeCandidates(append(games, covered...), "win32"), nil
}

// isAppName is /\.app$/i.
func isAppName(name string) bool { return hasSuffixFold(name, ".app") }

func (c *AppCatalog) scanMac() ([]CatalogCandidate, error) {
	home := c.deps.Home
	own := c.ownImages()
	ownReal := make([]string, len(own))
	for i, bundle := range own {
		ownReal[i] = c.realPosixPathOr(bundle)
	}
	bundles := []string{}
	for _, dir := range MacAppDirs(home) {
		nested := dir == "/Applications" || dir == home+"/Applications"
		for _, name := range c.listNames(dir) {
			full := dir + "/" + name
			if isAppName(name) {
				bundles = append(bundles, full)
			} else if nested && !strings.HasPrefix(name, ".") && name != "Utilities" {
				for _, inner := range c.listNames(full) {
					if isAppName(inner) {
						bundles = append(bundles, full+"/"+inner)
					}
				}
			}
		}
	}
	ownRules := append(append([]string{}, own...), ownReal...)
	rows := []CatalogCandidate{}
	for _, bundle := range bundles {
		candidate := MacBundleCandidate(c.realPosixPathOr(bundle), ownRules)
		if candidate != nil {
			row := *candidate
			row.Name = DisplayNameForRule(bundle, "darwin")
			rows = append(rows, row)
		}
	}
	c.deps.Logf("split tunnel catalog: %d bundles, %d listed", len(bundles), len(rows))
	return DedupeCandidates(rows, "darwin"), nil
}

// which finds command the way a shell would; ok is false when it is not there.
func (c *AppCatalog) which(command string) (string, bool) {
	if command == "" {
		return "", false
	}
	if strings.Contains(command, "/") {
		if strings.HasPrefix(command, "/") && c.exists(command) {
			return command, true
		}
		return "", false
	}
	dirs := append(strings.Split(c.getenv("PATH"), ":"), "/usr/local/bin", "/usr/bin", "/bin", "/snap/bin")
	seen := map[string]bool{}
	for _, dir := range dirs {
		if !strings.HasPrefix(dir, "/") || seen[dir] {
			continue
		}
		seen[dir] = true
		candidate := strings.TrimRight(dir, "/") + "/" + command
		info, err := c.fs.Stat(candidate)
		if err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return candidate, true
		}
	}
	return "", false
}

// containsPangeaVPN is /pangeavpn/i.
func containsPangeaVPN(id string) bool { return strings.Contains(lowerASCII(id), "pangeavpn") }

// classifyDesktop is a .desktop entry's row, or nil to leave it out.
// ownReal "" is TS null.
func (c *AppCatalog) classifyDesktop(id, file string, keys *DesktopEntry, ownReal string) (*CatalogCandidate, error) {
	if containsPangeaVPN(id) {
		return nil, nil
	}
	if tryExec := keys.get("TryExec"); tryExec != "" {
		if _, ok := c.which(clientkit.JSTrim(tryExec)); !ok {
			return nil, nil
		}
	}
	tokens, _ := TokenizeExec(keys.get("Exec"))
	argv := StripEnvPrefix(tokens)
	if len(argv) == 0 {
		return nil, nil
	}
	facts := LinuxAppFacts{Keys: keys, DesktopFile: file, Home: c.deps.Home, Argv: argv}
	if resolved, ok := c.which(argv[0]); ok {
		facts.Resolved = &resolved
		if real, ok := c.realPosixPath(resolved); ok {
			facts.Real = &real
		}
	}
	if facts.Real != nil && *facts.Real != "" && ownReal != "" && *facts.Real == ownReal {
		return nil, nil
	}
	if facts.Real != nil && *facts.Real != "" {
		facts.Head = c.readHead(*facts.Real)
	}
	return LinuxCandidate(id, keys, ClassifyLinuxApp(facts))
}

type desktopFound struct {
	id   string
	file string
	keys *DesktopEntry
}

func (c *AppCatalog) scanLinux() ([]CatalogCandidate, error) {
	home := c.deps.Home
	found := []desktopFound{}
	for _, base := range LinuxDesktopDirs(c.getenv, home) {
		var files []string
		c.walk(base, []string{".desktop"}, 4, &files)
		for _, file := range files {
			found = append(found, desktopFound{id: DesktopFileID(base, file), file: file, keys: ParseDesktopEntry(c.readTextOr(file))})
		}
	}
	desktops := []string{}
	for _, desktop := range strings.Split(c.getenv("XDG_CURRENT_DESKTOP"), ":") {
		if desktop != "" {
			desktops = append(desktops, desktop)
		}
	}
	shown := SelectDesktopEntries(found, func(f desktopFound) string { return f.id }, func(f desktopFound) *DesktopEntry { return f.keys }, desktops)
	ownReal, _ := c.realPosixPath(c.deps.ExecPath)
	rows := []CatalogCandidate{}
	for _, entry := range shown {
		if entry.keys == nil {
			continue
		}
		candidate, err := c.classifyDesktop(entry.id, entry.file, entry.keys, ownReal)
		if err != nil {
			return nil, err
		}
		if candidate != nil {
			rows = append(rows, *candidate)
		}
	}
	c.deps.Logf("split tunnel catalog: %d desktop files, %d listed", len(found), len(rows))
	return DedupeCandidates(rows, "linux"), nil
}

func (c *AppCatalog) scan() ([]CatalogCandidate, error) {
	switch c.platform {
	case "win32":
		return c.scanWindows()
	case "darwin":
		return c.scanMac()
	case "linux":
		return c.scanLinux()
	}
	return []CatalogCandidate{}, nil
}

// sortByName is rows.sort((a, b) => a.name.localeCompare(b.name, undefined,
// {sensitivity: "base"})): case and accents ignored, the sort stable.
func (c *AppCatalog) sortByName(rows []CatalogCandidate) {
	tag, err := language.Parse(c.deps.Locale)
	if err != nil {
		tag = language.Und
	}
	collator := collate.New(tag, collate.Loose)
	slices.SortStableFunc(rows, func(a, b CatalogCandidate) int {
		return collator.CompareString(a.Name, b.Name)
	})
}

// errScanFailed is what callers sharing a scan get when it panicked.
var errScanFailed = errors.New("split tunnel catalog: scan failed")

// loadCatalog is the catalog, scanned on first use or when refresh asks;
// callers that arrive during a scan share it.
func (c *AppCatalog) loadCatalog(refresh bool) ([]CatalogCandidate, error) {
	c.mu.Lock()
	if pending := c.scanning; pending != nil {
		c.mu.Unlock()
		<-pending.done
		return pending.rows, pending.err
	}
	if c.loaded && !refresh {
		rows := c.catalog
		c.mu.Unlock()
		return rows, nil
	}
	if refresh {
		clear(c.iconCache)
	}
	pending := &scanPromise{done: make(chan struct{})}
	c.scanning = pending
	c.mu.Unlock()

	settled := false
	defer func() {
		// .finally(() => { scanning = null }), also should the scan panic.
		if !settled {
			c.mu.Lock()
			c.scanning = nil
			c.mu.Unlock()
			pending.err = errScanFailed
		}
		close(pending.done)
	}()
	rows, err := c.scan()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.scanning = nil
	settled = true
	if err != nil {
		pending.err = err
		return nil, err
	}
	c.sortByName(rows)
	c.catalog = rows
	c.loaded = true
	c.byRule = map[string]CatalogCandidate{}
	for _, row := range rows {
		if row.Rule != "" {
			c.byRule[splittunnel.SplitRuleKey(row.Rule, c.platform)] = row
		}
	}
	for _, row := range rows {
		c.remember(row, row.ID)
	}
	pending.rows = rows
	return rows, nil
}

func (c *AppCatalog) sourceForRule(rule string) *IconSource {
	kind := RuleKind(rule, c.platform)
	if c.platform == "linux" {
		return nil
	}
	if kind == "dir" {
		return &IconSource{Kind: "dirExe", Path: strings.TrimRight(rule, `\/`)}
	}
	return &IconSource{Kind: "exe", Path: rule}
}

func (c *AppCatalog) describeRule(rule string) CatalogCandidate {
	known, isKnown := c.knownRule(rule)
	present := IsLocalAbsolutePath(rule, c.platform) && c.exists(rule)
	if isKnown && present {
		known.Rule = rule
		return known
	}
	kind := RuleKind(rule, c.platform)
	candidate := CatalogCandidate{AppEntry: AppEntry{
		ID:   "rule:" + splittunnel.SplitRuleKey(rule, c.platform),
		Name: DisplayNameForRule(rule, c.platform),
		Rule: rule,
		Kind: kind,
	}}
	if isKnown {
		candidate.Name = known.Name
	}
	if kind != "dir" {
		candidate.Exe = rule
	}
	if present {
		candidate.IconSource = c.sourceForRule(rule)
	} else {
		candidate.Missing = true
	}
	if kind != "dir" {
		candidate.Warning = WarningFor(rule, c.platform)
	}
	return candidate
}

func (c *AppCatalog) isOwnImage(real string) bool {
	target := splittunnel.SplitRuleKey(real, c.platform)
	for _, own := range c.ownImages() {
		key := splittunnel.SplitRuleKey(own, c.platform)
		if target == key || (c.platform == "darwin" && strings.HasPrefix(target, key+"/")) {
			return true
		}
	}
	return false
}

// handOut gives a picked app the catalog's row for its rule, if there is one.
func (c *AppCatalog) handOut(candidate CatalogCandidate) BrowseResult {
	chosen := candidate
	if candidate.Rule != "" {
		if known, ok := c.knownRule(candidate.Rule); ok {
			chosen = known
			chosen.Rule = candidate.Rule
		}
	}
	c.rememberLocked(chosen, chosen.ID)
	entry := ToAppEntry(chosen)
	return BrowseResult{OK: true, Entry: &entry}
}

func (c *AppCatalog) pickWindows(picked string) (BrowseResult, error) {
	env := c.winEnv()
	lower := clientkit.JSToLower(picked)
	if strings.HasSuffix(lower, ".url") {
		appID, ok := SteamAppIDFromURL(ParseInternetShortcut(c.readTextOr(picked)).URL)
		if !ok || appID == "" {
			return notAnApp(), nil
		}
		rows, err := c.loadCatalog(false)
		if err != nil {
			return BrowseResult{}, err
		}
		for _, row := range rows {
			if row.ID == "steam:"+appID {
				return c.handOut(row), nil
			}
		}
		return notAnApp(), nil
	}
	target := picked
	args := ""
	if strings.HasSuffix(lower, ".lnk") {
		link, ok := c.readShortcut(picked)
		if !ok {
			return notAnApp(), nil
		}
		target, args = link.Target, link.Args
	}
	real, ok := c.realWinPath(target)
	if !ok || real == "" || !strings.HasSuffix(clientkit.JSToLower(real), ".exe") {
		return notAnApp(), nil
	}
	if c.isOwnImage(real) {
		return ownImageResult(), nil
	}
	derived, err := DeriveWinRule(real, args, env, winProbe{c})
	if err != nil {
		return BrowseResult{}, err
	}
	named := real
	if derived.Kind == "dir" {
		named = derived.Rule
	}
	return c.handOut(WinCandidate(DisplayNameForRule(named, "win32"), derived, args)), nil
}

func (c *AppCatalog) pickMac(picked string) (BrowseResult, error) {
	real := c.realPosixPathOr(picked)
	if c.isOwnImage(real) || c.isOwnImage(picked) {
		return ownImageResult(), nil
	}
	if bundle, ok := MacBundleRoot(real); ok && bundle != "" {
		if candidate := MacBundleCandidate(bundle, []string{}); candidate != nil {
			return c.handOut(*candidate), nil
		}
		return notAnApp(), nil
	}
	info, err := c.fs.Stat(real)
	if err != nil || !info.Mode().IsRegular() {
		return notAnApp(), nil
	}
	return c.handOut(c.describeRule(real)), nil
}

func (c *AppCatalog) pickLinux(picked string) (BrowseResult, error) {
	ownReal, _ := c.realPosixPath(c.deps.ExecPath)
	if strings.HasSuffix(clientkit.JSToLower(picked), ".desktop") {
		keys := ParseDesktopEntry(c.readTextOr(picked))
		id := posixBasename(picked)
		if keys == nil || keys.get("Name") == "" || keys.get("Exec") == "" {
			return notAnApp(), nil
		}
		candidate, err := c.classifyDesktop(id, picked, keys, ownReal)
		if err != nil {
			return BrowseResult{}, err
		}
		if candidate == nil {
			return notAnApp(), nil
		}
		return c.handOut(*candidate), nil
	}
	real, ok := c.realPosixPath(picked)
	if !ok || real == "" {
		return notAnApp(), nil
	}
	if (ownReal != "" && real == ownReal) || c.isOwnImage(real) {
		return ownImageResult(), nil
	}
	packaged, ok := LinuxPackagedDir(picked)
	if !ok || packaged == "" {
		packaged, ok = LinuxPackagedDir(real)
	}
	if ok && packaged != "" {
		return c.handOut(c.describeRule(packaged)), nil
	}
	head := c.readHead(real)
	if head == "" || head == "other" {
		return notAnApp(), nil
	}
	name := posixBasename(picked)
	result := ClassifyLinuxApp(LinuxAppFacts{
		Keys:        NewDesktopEntry(),
		DesktopFile: "",
		Home:        c.deps.Home,
		Argv:        []string{picked},
		Resolved:    &picked,
		Real:        &real,
		Head:        head,
	})
	candidate, err := LinuxCandidate("pick:"+real, NewDesktopEntry([2]string{"Name", name}), result)
	if err != nil {
		return BrowseResult{}, err
	}
	if candidate == nil {
		return notAnApp(), nil
	}
	return c.handOut(*candidate), nil
}

// List is the installed apps, scanned once and kept until refresh.
func (c *AppCatalog) List(refresh bool) ([]AppEntry, error) {
	rows, err := c.loadCatalog(refresh)
	if err != nil {
		return nil, err
	}
	out := make([]AppEntry, len(rows))
	for i, row := range rows {
		out[i] = ToAppEntry(row)
	}
	return out, nil
}

// Describe is an entry for each stored rule, in order; an id repeated in
// the list gets "#<index>" so every id stays a unique icon key.
func (c *AppCatalog) Describe(rules []string) ([]AppEntry, error) {
	// Described before the first scan lands, a Steam or Squirrel rule would be named after its folder.
	c.mu.Lock()
	pending := c.scanning
	waiting := !c.loaded && pending != nil
	c.mu.Unlock()
	if waiting {
		SettleWithin(pending.done, describeScanWait)
	}
	used := map[string]bool{}
	out := []AppEntry{}
	for index, rule := range rules {
		candidate := c.describeRule(rule)
		id := candidate.ID
		if used[id] {
			id = candidate.ID + "#" + clientkit.JSNumberToString(float64(index))
		}
		used[id] = true
		c.rememberLocked(candidate, id)
		candidate.ID = id
		out = append(out, ToAppEntry(candidate))
	}
	return out, nil
}

// Icons is the icon for each key (the first 64), "" where there is none.
// A key no list, describe or pick handed out gets "" and is not cached.
func (c *AppCatalog) Icons(keys []string) []AppIcon {
	if len(keys) > maxIconKeys {
		keys = keys[:maxIconKeys]
	}
	out := []AppIcon{}
	for _, key := range keys {
		c.mu.Lock()
		icon, cached := c.iconCache[key]
		source, known := c.iconSources[key]
		c.mu.Unlock()
		if !cached {
			icon = ""
			if source != nil {
				icon = c.iconFor(*source)
			}
			if known {
				c.mu.Lock()
				c.iconCache[key] = icon
				c.mu.Unlock()
			}
		}
		out = append(out, AppIcon{Key: key, Icon: icon})
	}
	return out
}

// DialogOptions is the open dialog for picking an app by hand.
func (c *AppCatalog) DialogOptions() OpenDialogOptions {
	t := c.deps.Translate
	options := OpenDialogOptions{
		Title:       t("dialog.splitTunnel.title"),
		ButtonLabel: t("dialog.splitTunnel.button"),
		Properties:  []string{"openFile"},
	}
	apps := t("dialog.splitTunnel.apps")
	all := FileFilter{Name: t("dialog.splitTunnel.allFiles"), Extensions: []string{"*"}}
	if c.platform == "win32" {
		options.Filters = []FileFilter{{Name: apps, Extensions: []string{"exe", "lnk", "url"}}, all}
	}
	if c.platform == "darwin" {
		options.DefaultPath = "/Applications"
		options.Filters = []FileFilter{{Name: apps, Extensions: []string{"app"}}, all}
	}
	return options
}

// DescribePick turns the file picked in the dialog into an entry, or says
// why it cannot be one.
func (c *AppCatalog) DescribePick(picked string) (BrowseResult, error) {
	switch c.platform {
	case "win32":
		return c.pickWindows(picked)
	case "darwin":
		return c.pickMac(picked)
	}
	return c.pickLinux(picked)
}

// iconFor renders an icon source; "" for none. A renderer error is caught
// as "", as icons() did.
func (c *AppCatalog) iconFor(source IconSource) string {
	platform := c.platform
	if source.Kind != "theme" && !IsLocalAbsolutePath(source.Path, platform) {
		return ""
	}
	renderer := c.deps.Icons
	if source.Kind == "image" {
		if renderer == nil {
			return ""
		}
		return renderer.ImageFromPath(source.Path, 32, 32)
	}
	if platform == "linux" {
		if source.Kind == "theme" {
			return c.linuxIcon(source.Name)
		}
		return ""
	}
	if source.Kind == "theme" || renderer == nil {
		return ""
	}
	if platform == "darwin" {
		icon, err := renderer.ThumbnailFromPath(source.Path, 64, 64)
		if err != nil {
			return ""
		}
		return icon
	}
	target := source.Path
	if source.Kind == "dirExe" {
		if exe, ok := c.largestExeIn(source.Path); ok {
			target = exe
		}
	}
	icon, err := renderer.FileIcon(target)
	if err != nil {
		return ""
	}
	return icon
}

func (c *AppCatalog) linuxIcon(name string) string {
	for _, file := range LinuxIconCandidates(name, c.getenv, c.deps.Home) {
		if strings.HasSuffix(clientkit.JSToLower(file), ".svg") {
			if svg := c.readSmallFile(file, maxSVGBytes); svg != nil {
				return "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(svg)
			}
			continue
		}
		info, err := c.fs.Stat(file)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if c.deps.Icons == nil {
			continue
		}
		if icon := c.deps.Icons.ImageFromPath(file, 64, 0); icon != "" {
			return icon
		}
	}
	return ""
}
