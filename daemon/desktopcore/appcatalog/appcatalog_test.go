package appcatalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// rootFS is a machine laid out under a temp dir: "/x" lives at
// <root>/posix/x and "C:\x" at <root>/C/x, so every platform's scan runs on
// any test machine.
type rootFS struct {
	root string
	exec map[string]bool // virtual paths that get execute bits
}

func newRootFS(t *testing.T) *rootFS {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &rootFS{root: root, exec: map[string]bool{}}
}

func isDrivePath(name string) bool {
	return len(name) >= 3 && isASCIILetter(name[0]) && name[1] == ':' && (name[2] == '\\' || name[2] == '/')
}

func (r *rootFS) real(name string) string {
	if isDrivePath(name) {
		// Windows paths ignore case, as NTFS does: each part matches an
		// existing entry whatever its case, so the fixture behaves the same
		// on a case-sensitive host (Linux CI) as on Windows and macOS.
		p := filepath.Join(r.root, strings.ToUpper(name[:1]))
		for _, part := range strings.Split(strings.ReplaceAll(name[3:], `\`, "/"), "/") {
			if part != "" {
				p = matchCase(p, part)
			}
		}
		return p
	}
	if strings.HasPrefix(name, "/") {
		return filepath.Join(r.root, "posix", filepath.FromSlash(name))
	}
	return filepath.Join(r.root, "relative", filepath.FromSlash(name))
}

// matchCase is dir/name, using an existing entry's spelling when one
// matches name ignoring case.
func matchCase(dir, name string) string {
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if strings.EqualFold(e.Name(), name) {
				return filepath.Join(dir, e.Name())
			}
		}
	}
	return filepath.Join(dir, name)
}

type execInfo struct{ fs.FileInfo }

func (e execInfo) Mode() fs.FileMode { return e.FileInfo.Mode() | 0o755 }

func (r *rootFS) Stat(name string) (fs.FileInfo, error) {
	info, err := os.Stat(r.real(name))
	if err == nil && r.exec[name] {
		return execInfo{info}, nil
	}
	return info, err
}

func (r *rootFS) ReadDir(name string) ([]fs.DirEntry, error) { return os.ReadDir(r.real(name)) }

func (r *rootFS) Open(name string, _ bool) (fs.File, error) { return os.Open(r.real(name)) }

func (r *rootFS) Realpath(name string) (string, error) {
	res, err := filepath.EvalSymlinks(r.real(name))
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(r.root, res)
	if err != nil {
		return "", err
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if parts[0] == "posix" {
		return "/" + strings.Join(parts[1:], "/"), nil
	}
	if len(parts[0]) == 1 {
		return parts[0] + `:\` + strings.Join(parts[1:], `\`), nil
	}
	return "", errors.New("outside the fake machine")
}

func (r *rootFS) file(t *testing.T, name, content string) {
	t.Helper()
	full := r.real(name)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (r *rootFS) exe(t *testing.T, name, content string) {
	t.Helper()
	r.file(t, name, content)
	r.exec[name] = true
}

func (r *rootFS) dir(t *testing.T, name string) {
	t.Helper()
	if err := os.MkdirAll(r.real(name), 0o755); err != nil {
		t.Fatal(err)
	}
}

func envOf(vars map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		v, ok := vars[name]
		return v, ok
	}
}

type logSink struct {
	mu    sync.Mutex
	lines []string
}

func (l *logSink) logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
}

func (l *logSink) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string{}, l.lines...)
}

type fakeRenderer struct {
	mu    sync.Mutex
	calls []string
	fail  bool
}

func (f *fakeRenderer) record(call string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
}

func (f *fakeRenderer) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeRenderer) ImageFromPath(path string, width, height int) string {
	f.record(fmt.Sprintf("image %s %dx%d", path, width, height))
	return fmt.Sprintf("data:image %s %dx%d", path, width, height)
}

func (f *fakeRenderer) ThumbnailFromPath(path string, width, height int) (string, error) {
	f.record(fmt.Sprintf("thumb %s %dx%d", path, width, height))
	return "data:thumb " + path, nil
}

func (f *fakeRenderer) FileIcon(path string) (string, error) {
	f.record("file " + path)
	if f.fail {
		return "", errors.New("no icon")
	}
	return "data:file " + path, nil
}

func names(entries []AppEntry) []string {
	out := []string{}
	for _, e := range entries {
		out = append(out, e.Name)
	}
	return out
}

func byID(entries []AppEntry, id string) (AppEntry, bool) {
	for _, e := range entries {
		if e.ID == id {
			return e, true
		}
	}
	return AppEntry{}, false
}

const elfHead = "\x7fELF\x02\x01\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00"

// ---------------------------------------------------------------- Linux

func linuxMachine(t *testing.T) (*rootFS, *logSink, *fakeRenderer, *AppCatalog) {
	t.Helper()
	r := newRootFS(t)
	apps := "/usr/share/applications/"
	r.file(t, apps+"zed.desktop", "[Desktop Entry]\nType=Application\nName=zed editor\nExec=zed %F\nIcon=zed\n")
	r.exe(t, "/usr/bin/zed", elfHead)
	r.file(t, "/usr/share/icons/hicolor/scalable/apps/zed.svg", "<svg/>")
	r.file(t, apps+"alpha.desktop", "[Desktop Entry]\nType=Application\nName=Alpha\nExec=/opt/alpha/alpha.sh\n")
	r.exe(t, "/opt/alpha/alpha.sh", "#!/bin/sh\nexec ./alpha\n")
	r.file(t, apps+"emile.desktop", "[Desktop Entry]\nType=Application\nName=Émile\nExec=env FOO=1 emile\n")
	r.exe(t, "/usr/bin/emile", elfHead)
	r.file(t, apps+"hidden.desktop", "[Desktop Entry]\nType=Application\nName=Hidden\nExec=zed\nNoDisplay=true\n")
	r.file(t, apps+"pangeavpn.desktop", "[Desktop Entry]\nType=Application\nName=PangeaVPN\nExec=zed\n")
	r.file(t, apps+"tryexec.desktop", "[Desktop Entry]\nType=Application\nName=Needs Tool\nExec=zed\nTryExec=missing-tool\n")
	r.file(t, apps+"shadow.desktop", "[Desktop Entry]\nType=Application\nName=Shadowed\nExec=emile\n")
	r.file(t, "/home/u/.local/share/applications/shadow.desktop", "[Desktop Entry]\nType=Application\nName=Shadowed\nExec=emile\nHidden=true\n")
	r.exe(t, "/opt/PangeaVPN/pangeavpn", elfHead)
	r.file(t, "/home/u/notes.txt", "just text")
	r.exe(t, "/snap/bin/firefox", "#!/bin/sh\n")
	logs := &logSink{}
	icons := &fakeRenderer{}
	c := CreateAppCatalog("linux", Deps{
		ExecPath: "/opt/PangeaVPN/pangeavpn",
		Home:     "/home/u",
		Getenv:   envOf(map[string]string{"PATH": "/usr/bin:relative/bin", "XDG_CURRENT_DESKTOP": "ubuntu:GNOME"}),
		FS:       r,
		Icons:    icons,
		Logf:     logs.logf,
	})
	return r, logs, icons, c
}

func TestLinuxScan(t *testing.T) {
	_, logs, _, c := linuxMachine(t)
	entries, err := c.List(false)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := names(entries), []string{"Alpha", "Émile", "zed editor"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("names = %q, want %q (sorted with base sensitivity)", got, want)
	}
	want := []AppEntry{
		{ID: "desktop:alpha.desktop", Name: "Alpha", Rule: "/opt/alpha/", Exe: "/opt/alpha/alpha.sh", Kind: "dir"},
		{ID: "desktop:emile.desktop", Name: "Émile", Rule: "/usr/bin/emile", Exe: "/usr/bin/emile", Kind: "file"},
		{ID: "desktop:zed.desktop", Name: "zed editor", Rule: "/usr/bin/zed", Exe: "/usr/bin/zed", Kind: "file"},
	}
	if !reflect.DeepEqual(entries, want) {
		t.Fatalf("entries = %+v\nwant %+v", entries, want)
	}
	if got := logs.all(); !reflect.DeepEqual(got, []string{"split tunnel catalog: 8 desktop files, 3 listed"}) {
		t.Fatalf("log = %q", got)
	}
	icons := c.Icons([]string{"desktop:zed.desktop", "desktop:alpha.desktop"})
	wantIcons := []AppIcon{{Key: "desktop:zed.desktop", Icon: "data:image/svg+xml;base64,PHN2Zy8+"}, {Key: "desktop:alpha.desktop", Icon: ""}}
	if !reflect.DeepEqual(icons, wantIcons) {
		t.Fatalf("icons = %+v", icons)
	}
}

func TestLinuxPick(t *testing.T) {
	r, _, _, c := linuxMachine(t)
	check := func(picked string, want BrowseResult) {
		t.Helper()
		got, err := c.DescribePick(picked)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			gj, _ := json.Marshal(got)
			wj, _ := json.Marshal(want)
			t.Fatalf("DescribePick(%q) = %s, want %s", picked, gj, wj)
		}
	}
	entry := func(e AppEntry) BrowseResult { return BrowseResult{OK: true, Entry: &e} }

	check("/usr/bin/zed", entry(AppEntry{ID: "desktop:pick:/usr/bin/zed", Name: "zed", Rule: "/usr/bin/zed", Exe: "/usr/bin/zed", Kind: "file"}))
	check("/home/u/notes.txt", notAnApp())
	check("/nowhere", notAnApp())
	check("/opt/PangeaVPN/pangeavpn", ownImageResult())
	check("/snap/bin/firefox", entry(AppEntry{ID: "rule:/snap/firefox/", Name: "firefox", Rule: "/snap/firefox/", Kind: "dir", Missing: true}))
	check("/usr/share/applications/hidden.desktop", entry(AppEntry{ID: "desktop:hidden.desktop", Name: "Hidden", Rule: "/usr/bin/zed", Exe: "/usr/bin/zed", Kind: "file"}))
	check("/usr/share/applications/pangeavpn.desktop", notAnApp())
	r.file(t, "/home/u/broken.desktop", "[Desktop Entry]\nName=No Exec\n")
	check("/home/u/broken.desktop", notAnApp())

	// Once listed, a pick of a cataloged binary hands out the catalog's row.
	if _, err := c.List(false); err != nil {
		t.Fatal(err)
	}
	check("/usr/bin/zed", entry(AppEntry{ID: "desktop:zed.desktop", Name: "zed editor", Rule: "/usr/bin/zed", Exe: "/usr/bin/zed", Kind: "file"}))
}

// ---------------------------------------------------------------- macOS

func macMachine(t *testing.T) (*rootFS, *logSink, *fakeRenderer, *AppCatalog) {
	t.Helper()
	r := newRootFS(t)
	for _, dir := range []string{
		"/Applications/Safari.app/Contents",
		"/Applications/Zoom.app/Contents/MacOS",
		"/Applications/PangeaVPN.app/Contents/MacOS",
		"/Applications/Tools/Inner.app",
		"/Applications/.hidden/Ghost.app",
		"/Applications/Utilities/Terminal.app",
		"/Users/u/Applications/Mine.app",
	} {
		r.dir(t, dir)
	}
	r.exe(t, "/Applications/Zoom.app/Contents/MacOS/zoom.us", "\xcf\xfa\xed\xfe")
	r.exe(t, "/usr/local/bin/tool", "\xcf\xfa\xed\xfe")
	logs := &logSink{}
	icons := &fakeRenderer{}
	c := CreateAppCatalog("darwin", Deps{
		ExecPath: "/Applications/PangeaVPN.app/Contents/MacOS/PangeaVPN",
		Home:     "/Users/u",
		Getenv:   envOf(nil),
		FS:       r,
		Icons:    icons,
		Logf:     logs.logf,
	})
	return r, logs, icons, c
}

func TestMacScan(t *testing.T) {
	_, logs, icons, c := macMachine(t)
	entries, err := c.List(false)
	if err != nil {
		t.Fatal(err)
	}
	want := []AppEntry{
		{ID: "mac:/applications/tools/inner.app", Name: "Inner", Rule: "/Applications/Tools/Inner.app", Exe: "/Applications/Tools/Inner.app", Kind: "bundle"},
		{ID: "mac:/users/u/applications/mine.app", Name: "Mine", Rule: "/Users/u/Applications/Mine.app", Exe: "/Users/u/Applications/Mine.app", Kind: "bundle"},
		{ID: "mac:/applications/safari.app", Name: "Safari", Rule: "/Applications/Safari.app", Exe: "/Applications/Safari.app", Kind: "bundle", Warning: "mayNotWork"},
		{ID: "mac:/applications/utilities/terminal.app", Name: "Terminal", Rule: "/Applications/Utilities/Terminal.app", Exe: "/Applications/Utilities/Terminal.app", Kind: "bundle", Warning: "inherits"},
		{ID: "mac:/applications/zoom.app", Name: "Zoom", Rule: "/Applications/Zoom.app", Exe: "/Applications/Zoom.app", Kind: "bundle"},
	}
	if !reflect.DeepEqual(entries, want) {
		t.Fatalf("entries = %+v\nwant %+v", entries, want)
	}
	if got := logs.all(); !reflect.DeepEqual(got, []string{"split tunnel catalog: 6 bundles, 5 listed"}) {
		t.Fatalf("log = %q", got)
	}
	got := c.Icons([]string{"mac:/applications/zoom.app"})
	if got[0].Icon != "data:thumb /Applications/Zoom.app" || icons.calls[0] != "thumb /Applications/Zoom.app 64x64" {
		t.Fatalf("icon = %+v, calls %q", got, icons.calls)
	}
}

func TestMacPick(t *testing.T) {
	_, _, _, c := macMachine(t)
	for picked, want := range map[string]string{
		"/Applications/Zoom.app/Contents/MacOS/zoom.us":     `{"ok":true,"entry":{"id":"mac:/applications/zoom.app","name":"Zoom","rule":"/Applications/Zoom.app","exe":"/Applications/Zoom.app","kind":"bundle"}}`,
		"/Applications/PangeaVPN.app/Contents/Frameworks/x": `{"ok":false,"reason":"ownImage"}`,
		"/applications/pangeavpn.app":                       `{"ok":false,"reason":"ownImage"}`,
		"/usr/local/bin/tool":                               `{"ok":true,"entry":{"id":"rule:/usr/local/bin/tool","name":"tool","rule":"/usr/local/bin/tool","exe":"/usr/local/bin/tool","kind":"file"}}`,
		"/Users/u":                                          `{"ok":false,"reason":"notAnApp"}`,
		"/Users/u/missing":                                  `{"ok":false,"reason":"notAnApp"}`,
	} {
		got, err := c.DescribePick(picked)
		if err != nil {
			t.Fatal(err)
		}
		if b, _ := json.Marshal(got); string(b) != want {
			t.Errorf("DescribePick(%q) = %s, want %s", picked, b, want)
		}
	}
}

// ---------------------------------------------------------------- Windows

const (
	startMenu     = `C:\ProgramData\Microsoft\Windows\Start Menu\Programs\`
	userStartMenu = `C:\Users\dana\AppData\Roaming\Microsoft\Windows\Start Menu\Programs\`
	editorExe     = `C:\Program Files\Editor\editor.exe`
	editorKey     = `win:c:\program files\editor\editor.exe`
	selfExe       = `C:\Program Files\PangeaVPN\PangeaVPN.exe`
)

var winVars = map[string]string{
	"SystemDrive":       "C:",
	"SystemRoot":        `C:\Windows`,
	"ProgramFiles":      `C:\Program Files`,
	"ProgramFiles(x86)": `C:\Program Files (x86)`,
	"ProgramData":       `C:\ProgramData`,
	"USERPROFILE":       `C:\Users\dana`,
	"APPDATA":           `C:\Users\dana\AppData\Roaming`,
	"LOCALAPPDATA":      `C:\Users\dana\AppData\Local`,
}

// fakeShortcuts reads .lnk files from a table; gate, when set, holds every
// read until it is closed.
type fakeShortcuts struct {
	links   map[string]ShortcutDetails
	reads   atomic.Int32
	entered chan struct{}
	gate    chan struct{}
	once    sync.Once
}

func (f *fakeShortcuts) ReadShortcutLink(path string) (ShortcutDetails, error) {
	f.reads.Add(1)
	if f.gate != nil {
		f.once.Do(func() { close(f.entered) })
		<-f.gate
	}
	link, ok := f.links[path]
	if !ok {
		return ShortcutDetails{}, errors.New("Failed to read shortcut link")
	}
	return link, nil
}

type execCall struct {
	file      string
	args      []string
	timeout   time.Duration
	maxBuffer int
}

type winFixture struct {
	fs        *rootFS
	logs      *logSink
	icons     *fakeRenderer
	shortcuts *fakeShortcuts
	execs     []execCall
	regOut    string
	catalog   *AppCatalog
}

func windowsMachine(t *testing.T, withSteamURL bool) *winFixture {
	t.Helper()
	r := newRootFS(t)
	f := &winFixture{fs: r, logs: &logSink{}, icons: &fakeRenderer{}}
	f.shortcuts = &fakeShortcuts{links: map[string]ShortcutDetails{
		startMenu + "Editor.lnk":           {Target: editorExe},
		startMenu + "Uninstall Editor.lnk": {Target: `C:\Program Files\Editor\unins000.exe`},
		startMenu + "Self.lnk":             {Target: selfExe},
		startMenu + `Games\TF2.lnk`:        {Target: `C:\Steam\steamapps\common\Team Fortress 2\hl2.exe`},
		userStartMenu + "Chat.lnk":         {Target: `C:\Users\dana\AppData\Local\Chat\Update.exe`, Args: "--processStart Chat.exe"},
	}}
	for link := range f.shortcuts.links {
		r.file(t, link, "lnk")
	}
	r.file(t, startMenu+"Broken.lnk", "not a link")
	if withSteamURL {
		r.file(t, startMenu+`Games\Team Fortress 2.url`, "[InternetShortcut]\r\nURL=steam://rungameid/440\r\nIconFile=C:\\Steam\\steam\\games\\tf2.ico\r\n")
	}
	r.file(t, editorExe, "MZ")
	r.file(t, `C:\Program Files\Editor\unins000.exe`, "MZ")
	r.file(t, `C:\Program Files\Editor\readme.txt`, "hi")
	r.file(t, selfExe, "MZ")
	r.file(t, `C:\Steam\steamapps\common\Team Fortress 2\hl2.exe`, "MZ")
	r.file(t, `C:\Steam\steamapps\appmanifest_440.acf`, "\"AppState\"\n{\n\t\"appid\"\t\t\"440\"\n\t\"name\"\t\t\"Team Fortress 2\"\n\t\"StateFlags\"\t\t\"4\"\n\t\"installdir\"\t\t\"Team Fortress 2\"\n}\n")
	r.file(t, `C:\Steam\steamapps\appmanifest_228980.acf`, "\"AppState\" { \"appid\" \"228980\" \"name\" \"Redist\" \"StateFlags\" \"4\" \"installdir\" \"Redist\" }")
	r.file(t, `C:\Users\dana\AppData\Local\Chat\Update.exe`, "MZ")
	r.file(t, `C:\Users\dana\AppData\Local\Chat\app-1.2.3\Chat.exe`, "MZ")
	r.file(t, `C:\Users\dana\AppData\Local\Chat\app-1.10.0\Chat.exe`, "MZ")
	r.file(t, `C:\ProgramData\Epic\EpicGamesLauncher\Data\Manifests\A1.item`, `{"DisplayName":"Fortnite","InstallLocation":"D:\\Games\\Fortnite","AppName":"Fortnite","LaunchExecutable":"FortniteGame\\Binaries\\Win64\\FortniteLauncher.exe"}`)
	r.dir(t, `D:\Games\Fortnite`)
	f.catalog = CreateAppCatalog("win32", Deps{
		ExecPath:  selfExe,
		Home:      `C:\Users\dana`,
		Getenv:    envOf(winVars),
		FS:        r,
		Shortcuts: f.shortcuts,
		Icons:     f.icons,
		Logf:      f.logs.logf,
		ExecFile: func(file string, args []string, timeout time.Duration, maxBuffer int) (string, error) {
			f.execs = append(f.execs, execCall{file, args, timeout, maxBuffer})
			if f.regOut == "" {
				return "", errors.New("exit status 1")
			}
			return f.regOut, nil
		},
	})
	return f
}

func TestWindowsScan(t *testing.T) {
	f := windowsMachine(t, true)
	entries, err := f.catalog.List(false)
	if err != nil {
		t.Fatal(err)
	}
	want := []AppEntry{
		{ID: `win:c:\users\dana\appdata\local\chat\`, Name: "Chat", Rule: `C:\Users\dana\AppData\Local\Chat\`, Exe: `C:\Users\dana\AppData\Local\Chat\app-1.10.0\Chat.exe`, Kind: "dir"},
		{ID: editorKey, Name: "Editor", Rule: editorExe, Exe: editorExe, Kind: "file"},
		{ID: "epic:Fortnite", Name: "Fortnite", Rule: `D:\Games\Fortnite\`, Kind: "dir"},
		{ID: "steam:440", Name: "Team Fortress 2", Rule: `C:\Steam\steamapps\common\Team Fortress 2\`, Kind: "dir"},
	}
	if !reflect.DeepEqual(entries, want) {
		t.Fatalf("entries = %+v\nwant %+v", entries, want)
	}
	if got := f.logs.all(); !reflect.DeepEqual(got, []string{"split tunnel catalog: 7 shortcuts, 1 unreadable, 2 skipped, 2 games"}) {
		t.Fatalf("log = %q", got)
	}
	if len(f.execs) != 0 {
		t.Fatalf("reg.exe was asked although a shortcut located Steam: %+v", f.execs)
	}

	// Shortcuts are cached by mtime: a second scan reads only the one that
	// failed again.
	reads := f.shortcuts.reads.Load()
	if _, err := f.catalog.List(true); err != nil {
		t.Fatal(err)
	}
	if again := f.shortcuts.reads.Load(); again != reads+1 {
		t.Fatalf("shortcut reads went from %d to %d on a rescan", reads, again)
	}
	// List without refresh answers from the catalog.
	if _, err := f.catalog.List(false); err != nil {
		t.Fatal(err)
	}
	if n := len(f.logs.all()); n != 2 {
		t.Fatalf("%d scans, want 2", n)
	}
}

func TestWindowsSteamFromRegistry(t *testing.T) {
	f := windowsMachine(t, false)
	f.regOut = "\r\nHKEY_CURRENT_USER\\Software\\Valve\\Steam\r\n    SteamPath    REG_SZ    C:/Steam\r\n\r\n"
	entries, err := f.catalog.List(false)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := byID(entries, "steam:440"); !ok {
		t.Fatalf("no Steam game found through the registry: %+v", entries)
	}
	wantCall := execCall{`C:\Windows\System32\reg.exe`, []string{"query", `HKCU\Software\Valve\Steam`, "/v", "SteamPath"}, 3 * time.Second, 64 * 1024}
	if len(f.execs) != 1 || !reflect.DeepEqual(f.execs[0], wantCall) {
		t.Fatalf("execFile calls = %+v", f.execs)
	}
	// With no shortcut and no registry answer, Steam is looked for in Program Files (x86).
	g := windowsMachine(t, false)
	entries, err = g.catalog.List(false)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := byID(entries, "steam:440"); ok {
		t.Fatalf("found a Steam game nobody pointed at")
	}
}

func TestWindowsPick(t *testing.T) {
	f := windowsMachine(t, true)
	c := f.catalog
	check := func(picked, want string) {
		t.Helper()
		got, err := c.DescribePick(picked)
		if err != nil {
			t.Fatal(err)
		}
		if b, _ := json.Marshal(got); string(b) != want {
			t.Fatalf("DescribePick(%q) = %s\nwant %s", picked, b, want)
		}
	}
	check(editorExe, `{"ok":true,"entry":{"id":"win:c:\\program files\\editor\\editor.exe","name":"editor","rule":"C:\\Program Files\\Editor\\editor.exe","exe":"C:\\Program Files\\Editor\\editor.exe","kind":"file"}}`)
	check(startMenu+"Self.lnk", `{"ok":false,"reason":"ownImage"}`)
	check(startMenu+"Broken.lnk", `{"ok":false,"reason":"notAnApp"}`)
	check(`C:\Program Files\Editor\readme.txt`, `{"ok":false,"reason":"notAnApp"}`)
	check(`C:\Program Files\Editor\gone.exe`, `{"ok":false,"reason":"notAnApp"}`)
	check(userStartMenu+"Chat.lnk", `{"ok":true,"entry":{"id":"win:c:\\users\\dana\\appdata\\local\\chat\\","name":"Chat","rule":"C:\\Users\\dana\\AppData\\Local\\Chat\\","exe":"C:\\Users\\dana\\AppData\\Local\\Chat\\app-1.10.0\\Chat.exe","kind":"dir"}}`)
	// A Steam .url hands out the cataloged game (scanning if need be).
	check(startMenu+`Games\Team Fortress 2.url`, `{"ok":true,"entry":{"id":"steam:440","name":"Team Fortress 2","rule":"C:\\Steam\\steamapps\\common\\Team Fortress 2\\","exe":"","kind":"dir"}}`)
	// Now the catalog is loaded, the exe gets the shortcut's name.
	check(editorExe, `{"ok":true,"entry":{"id":"win:c:\\program files\\editor\\editor.exe","name":"Editor","rule":"C:\\Program Files\\Editor\\editor.exe","exe":"C:\\Program Files\\Editor\\editor.exe","kind":"file"}}`)
	r := f.fs
	r.file(t, startMenu+"Other.url", "[InternetShortcut]\nURL=steam://rungameid/999\n")
	check(startMenu+"Other.url", `{"ok":false,"reason":"notAnApp"}`)
}

func TestDescribe(t *testing.T) {
	f := windowsMachine(t, true)
	c := f.catalog
	rules := []string{editorExe, `c:/program files/editor/editor.exe`, `C:\Gone\cmd.exe`, `C:\Steam\steamapps\common\Team Fortress 2\`}
	got, err := c.Describe(rules)
	if err != nil {
		t.Fatal(err)
	}
	want := []AppEntry{
		{ID: `rule:c:\program files\editor\editor.exe`, Name: "editor", Rule: editorExe, Exe: editorExe, Kind: "file"},
		{ID: `rule:c:\program files\editor\editor.exe#1`, Name: "editor", Rule: rules[1], Exe: rules[1], Kind: "file"},
		{ID: `rule:c:\gone\cmd.exe`, Name: "cmd", Rule: `C:\Gone\cmd.exe`, Exe: `C:\Gone\cmd.exe`, Kind: "file", Missing: true, Warning: "inherits"},
		{ID: `rule:c:\steam\steamapps\common\team fortress 2\`, Name: "Team Fortress 2", Rule: rules[3], Kind: "dir"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("describe before a scan = %+v\nwant %+v", got, want)
	}
	if _, err := c.List(false); err != nil {
		t.Fatal(err)
	}
	got, err = c.Describe(rules)
	if err != nil {
		t.Fatal(err)
	}
	want[0] = AppEntry{ID: editorKey, Name: "Editor", Rule: editorExe, Exe: editorExe, Kind: "file"}
	want[1] = AppEntry{ID: editorKey + "#1", Name: "Editor", Rule: rules[1], Exe: editorExe, Kind: "file"}
	want[3] = AppEntry{ID: "steam:440", Name: "Team Fortress 2", Rule: rules[3], Kind: "dir"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("describe after a scan = %+v\nwant %+v", got, want)
	}
}

func TestDescribeWaitsForTheScanAndScansAreShared(t *testing.T) {
	f := windowsMachine(t, true)
	f.shortcuts.entered = make(chan struct{})
	f.shortcuts.gate = make(chan struct{})
	c := f.catalog
	lists := make(chan []AppEntry, 2)
	for range 2 {
		go func() {
			entries, _ := c.List(false)
			lists <- entries
		}()
	}
	<-f.shortcuts.entered
	described := make(chan []AppEntry, 1)
	go func() {
		entries, _ := c.Describe([]string{editorExe})
		described <- entries
	}()
	select {
	case <-described:
		t.Fatal("describe answered while the first scan was running")
	case <-time.After(50 * time.Millisecond):
	}
	close(f.shortcuts.gate)
	if got := <-described; got[0].Name != "Editor" || got[0].ID != editorKey {
		t.Fatalf("describe = %+v, want the cataloged row", got)
	}
	a, b := <-lists, <-lists
	if len(a) != 4 || !reflect.DeepEqual(a, b) {
		t.Fatalf("lists = %+v / %+v", a, b)
	}
	if n := len(f.logs.all()); n != 1 {
		t.Fatalf("%d scans ran, want one shared scan", n)
	}
}

func TestDescribeGivesUpWaitingAfterThreeSeconds(t *testing.T) {
	if testing.Short() {
		t.Skip("waits three seconds")
	}
	f := windowsMachine(t, true)
	f.shortcuts.entered = make(chan struct{})
	f.shortcuts.gate = make(chan struct{})
	c := f.catalog
	listed := make(chan struct{})
	go func() {
		defer close(listed)
		c.List(false)
	}()
	defer func() {
		close(f.shortcuts.gate)
		<-listed
	}()
	<-f.shortcuts.entered
	start := time.Now()
	got, err := c.Describe([]string{editorExe})
	if err != nil {
		t.Fatal(err)
	}
	if waited := time.Since(start); waited < 2900*time.Millisecond || waited > 5*time.Second {
		t.Fatalf("describe waited %v", waited)
	}
	if got[0].Name != "editor" {
		t.Fatalf("describe = %+v", got)
	}
}

func TestIcons(t *testing.T) {
	f := windowsMachine(t, true)
	c := f.catalog
	r := f.fs
	if got := c.Icons([]string{"never-handed-out"}); !reflect.DeepEqual(got, []AppIcon{{Key: "never-handed-out", Icon: ""}}) {
		t.Fatalf("unknown key = %+v", got)
	}
	if _, err := c.List(false); err != nil {
		t.Fatal(err)
	}
	got := c.Icons([]string{editorKey, "steam:440", "epic:Fortnite", editorKey})
	want := []AppIcon{
		{Key: editorKey, Icon: "data:file " + editorExe},
		{Key: "steam:440", Icon: `data:image C:\Steam\steam\games\tf2.ico 32x32`},
		{Key: "epic:Fortnite", Icon: `data:file D:\Games\Fortnite\FortniteGame\Binaries\Win64\FortniteLauncher.exe`},
		{Key: editorKey, Icon: "data:file " + editorExe},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("icons = %+v", got)
	}
	if n := f.icons.count(); n != 3 {
		t.Fatalf("renderer called %d times, want 3 (the repeat comes from the cache)", n)
	}
	c.Icons([]string{editorKey})
	if n := f.icons.count(); n != 3 {
		t.Fatalf("cached icon rendered again")
	}
	// A folder rule shows the icon of its largest exe.
	r.file(t, `D:\Tools\small.exe`, "MZ")
	r.file(t, `D:\Tools\big.exe`, "MZ big big big")
	r.file(t, `D:\Tools\notes.txt`, "a much longer text file than either exe")
	if _, err := c.Describe([]string{`D:\Tools\`}); err != nil {
		t.Fatal(err)
	}
	if got := c.Icons([]string{`rule:d:\tools\`}); got[0].Icon != `data:file D:\Tools\big.exe` {
		t.Fatalf("folder icon = %+v", got)
	}
	// A missing rule has no icon source: "" and cached.
	if _, err := c.Describe([]string{`C:\Gone\x.exe`}); err != nil {
		t.Fatal(err)
	}
	before := f.icons.count()
	if got := c.Icons([]string{`rule:c:\gone\x.exe`}); got[0].Icon != "" || f.icons.count() != before {
		t.Fatalf("missing rule icon = %+v", got)
	}
	// A refresh drops the cache.
	if _, err := c.List(true); err != nil {
		t.Fatal(err)
	}
	c.Icons([]string{editorKey})
	if n := f.icons.count(); n != before+1 {
		t.Fatalf("refresh kept the icon cache (%d renders)", n)
	}
	// A renderer failure is a blank icon, cached like any other.
	if _, err := c.List(true); err != nil {
		t.Fatal(err)
	}
	f.icons.fail = true
	if got := c.Icons([]string{editorKey}); got[0].Icon != "" {
		t.Fatalf("failed icon = %+v", got)
	}
	f.icons.fail = false
	if got := c.Icons([]string{editorKey}); got[0].Icon != "" {
		t.Fatalf("a failed icon was not cached: %+v", got)
	}
	// At most 64 keys are answered.
	many := make([]string, 70)
	for i := range many {
		many[i] = fmt.Sprintf("k%d", i)
	}
	if got := c.Icons(many); len(got) != 64 || got[63].Key != "k63" {
		t.Fatalf("icons for 70 keys = %d", len(got))
	}
}

func TestIconsNeedALocalPath(t *testing.T) {
	r := newRootFS(t)
	icons := &fakeRenderer{}
	c := CreateAppCatalog("win32", Deps{ExecPath: selfExe, Getenv: envOf(winVars), FS: r, Icons: icons, Logf: func(string, ...any) {}})
	if _, err := c.Describe([]string{`\\server\share\x.exe`}); err != nil {
		t.Fatal(err)
	}
	c.iconSources["unc"] = &IconSource{Kind: "exe", Path: `\\server\share\x.exe`}
	if got := c.Icons([]string{"unc"}); got[0].Icon != "" || icons.count() != 0 {
		t.Fatalf("a UNC icon was rendered: %+v %q", got, icons.calls)
	}
}

// ---------------------------------------------------------------- dialog

func TestDialogOptions(t *testing.T) {
	translate := func(key string) string { return "[" + strings.TrimPrefix(key, "dialog.splitTunnel.") + "]" }
	for platform, want := range map[string]string{
		"win32":  `{"title":"[title]","buttonLabel":"[button]","properties":["openFile"],"filters":[{"name":"[apps]","extensions":["exe","lnk","url"]},{"name":"[allFiles]","extensions":["*"]}]}`,
		"darwin": `{"title":"[title]","buttonLabel":"[button]","properties":["openFile"],"defaultPath":"/Applications","filters":[{"name":"[apps]","extensions":["app"]},{"name":"[allFiles]","extensions":["*"]}]}`,
		"linux":  `{"title":"[title]","buttonLabel":"[button]","properties":["openFile"]}`,
	} {
		c := CreateAppCatalog(platform, Deps{Translate: translate})
		if b, _ := json.Marshal(c.DialogOptions()); string(b) != want {
			t.Errorf("%s: %s\nwant %s", platform, b, want)
		}
	}
	english := CreateAppCatalog("linux", Deps{}).DialogOptions()
	if english.Title != "Choose an app to exclude from the VPN" || english.ButtonLabel != "Exclude" {
		t.Fatalf("default strings = %+v", english)
	}
}

func TestExecFileFailsForAMissingProgram(t *testing.T) {
	if _, err := execFile(filepath.Join(t.TempDir(), "no-such-program.exe"), nil, time.Second, 1024); err == nil {
		t.Fatal("no error")
	}
}

func TestCappedBuffer(t *testing.T) {
	over := 0
	b := &cappedBuffer{max: 4, over: func() { over++ }}
	if _, err := b.Write([]byte("abcd")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Write([]byte("e")); !errors.Is(err, errMaxBuffer) || !b.exceeded || over != 1 {
		t.Fatalf("err %v exceeded %v over %d", err, b.exceeded, over)
	}
}
