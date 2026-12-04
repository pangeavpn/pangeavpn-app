package appcatalog

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Expectations below were taken from the TS module (node on
// appCatalogParse.ts), mostly on the JavaScript edges the old test does not
// reach: Unicode whitespace, line terminators, ASCII-only /i, key order.

var testEnv = WinEnvFrom(func(key string) string {
	return map[string]string{
		"SystemDrive":       "C:",
		"SystemRoot":        `C:\Windows`,
		"ProgramFiles":      `C:\Program Files`,
		"ProgramFiles(x86)": `C:\Program Files (x86)`,
		"ProgramData":       `C:\ProgramData`,
		"USERPROFILE":       `C:\Users\dana`,
		"APPDATA":           `C:\Users\dana\AppData\Roaming`,
		"LOCALAPPDATA":      `C:\Users\dana\AppData\Local`,
		"TEMP":              `D:\Temp`,
	}[key]
})

func noEnv(string) string { return "" }

func TestWinNormalize(t *testing.T) {
	for in, want := range map[string]string{
		`\\\server\\share//x`: `\\server\share\x`,
		`\\server`:            `\\server`,
		`a\\\b`:               `a\b`,
		"  /x//y/  ":          `\x\y\`,
	} {
		if got := WinNormalize(in); got != want {
			t.Errorf("WinNormalize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseRegSteamPath(t *testing.T) {
	for _, c := range []struct {
		in, want string
		ok       bool
	}{
		{"\r\nHKEY_CURRENT_USER\\Software\\Valve\\Steam\r\n    SteamPath    REG_SZ    c:/program files (x86)/steam\r\n\r\n", `c:\program files (x86)\steam`, true},
		{"  SteamPath    REG_SZ    a\rb\n", "a", true}, // . stops at \r, and $ matches before it
		{"x\n  steampath\n reg_expand_sz \n c:/s  \n", `c:\s`, true},
		{"SteamPath REG_SZ \t", "", true},
		{"SteamPath\u00a0REG_SZ\u3000C:/x", `C:\x`, true}, // \s is Unicode whitespace
		{"ERROR: The system was unable to find the specified registry key or value.", "", false},
	} {
		got, ok := ParseRegSteamPath(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("ParseRegSteamPath(%q) = %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestSquirrelProcessStart(t *testing.T) {
	for _, c := range []struct {
		in, want string
		ok       bool
	}{
		{"--processStartAndWait Slack.exe --process-start-args --startup", "Slack.exe", true},
		{"--processStart=Teams.exe", "Teams.exe", true},
		{`--processStart ..\evil\x.exe`, "", false},
		{"--processStart=", "", false},
		{"--processstart=a.exe", "a.exe", true},
		{"--PROCESSSTARTANDWAIT", "", false},
		{"--processStart \"x\ny.exe\"", "x\ny.exe", true},
		{"--processStart=\u017f.exe", "\u017f.exe", true},
		{"--proce\u017f\u017fStart a.exe", "", false}, // /i does not fold the long s
	} {
		got, ok := SquirrelProcessStart(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("SquirrelProcessStart(%q) = %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestSquirrelAppDirsNewestFirst(t *testing.T) {
	huge := strings.Repeat("9", 400) // Infinity: ties with its sibling, order kept
	got := SquirrelAppDirs([]string{"app-1.0", "app-1.0.0", "app-1.2", "APP-1.10", "app-" + huge + ".1", "app-" + huge + ".0", "app-x"})
	want := []string{"app-" + huge + ".1", "app-" + huge + ".0", "APP-1.10", "app-1.2", "app-1.0", "app-1.0.0"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("SquirrelAppDirs = %q, want %q", got, want)
	}
}

type mapProbe map[string][]string

func (p mapProbe) Exists(path string) (bool, error) {
	_, ok := p[strings.ToLower(path)]
	return ok, nil
}

func (p mapProbe) List(dir string) ([]string, error) { return p[strings.ToLower(dir)+`\`], nil }

func TestDeriveWinRuleSquirrel(t *testing.T) {
	local := `C:\Users\dana\AppData\Local`
	probe := mapProbe{
		strings.ToLower(local + `\Discord\Update.exe`):               nil,
		strings.ToLower(local + `\Discord\app-1.0.9030\Discord.exe`): nil,
		strings.ToLower(local + `\Discord\`):                         {"Update.exe", "app-1.0.9029", "app-1.0.9030"},
	}
	got, err := DeriveWinRule(local+`\Discord\Update.exe`, `--processStart "Discord.exe"`, testEnv, probe)
	want := DerivedRule{Rule: local + `\Discord\`, Kind: "dir", Exe: local + `\Discord\app-1.0.9030\Discord.exe`}
	if err != nil || got != want {
		t.Errorf("DeriveWinRule = %+v, %v; want %+v", got, err, want)
	}

	boom := errors.New("EIO")
	if _, err := DeriveWinRule(local+`\Foo\foo.exe`, "", testEnv, failingProbe{boom}); !errors.Is(err, boom) {
		t.Errorf("a probe error must surface, got %v", err)
	}
}

type failingProbe struct{ err error }

func (p failingProbe) Exists(string) (bool, error) { return false, p.err }
func (p failingProbe) List(string) ([]string, error) {
	return nil, p.err
}

func TestShortcutSkipReasonCaseFolding(t *testing.T) {
	// "Inſtall" is no installer: /install/i does not fold the long s.
	if got := WinShortcutSkipReason(WinShortcut{Name: "In\u017ftall", Target: `C:\x\a.exe`}, WinEnvFrom(noEnv), nil); got != "" {
		t.Errorf("got %q", got)
	}
	// toLowerCase maps U+0130 to "i" plus a combining dot; the target is still under C:\Windows.
	if got := WinShortcutSkipReason(WinShortcut{Name: "x", Target: "C:\\Windows\\\u0130.exe"}, WinEnvFrom(noEnv), nil); got != "system" {
		t.Errorf("got %q", got)
	}
	if id := WinCandidate("x", DerivedRule{Rule: "D:\\\u039f\u03a3", Kind: "file"}, "").ID; id != "win:d:\\\u03bf\u03c2" {
		t.Errorf("id %q: a word-final sigma lowercases to the final form", id)
	}
}

func TestParseVdfKeepsJavaScriptKeyOrder(t *testing.T) {
	o := ParseVdf(`"b" "1" "10" "x" "2" "y" "a" "z" "B" "w"`)
	if got, want := o.Keys(), []string{"2", "10", "b", "a"}; !reflect.DeepEqual(got, want) {
		t.Errorf("keys %q, want %q", got, want)
	}
	b, _ := json.Marshal(o)
	if got := string(b); got != `{"2":"y","10":"x","b":"w","a":"z"}` {
		t.Errorf("json %s", got)
	}
	b, _ = json.Marshal(ParseVdf("a\u3000b c\u00a0d"))
	if got := string(b); got != `{"a":"b","c":"d"}` {
		t.Errorf("Unicode whitespace separates tokens: %s", got)
	}
	b, _ = json.Marshal(ParseVdf(`// header` + "\n" + `"a" { "b" "1" [$WIN32] "c" { "d" "x\"y" } } "trunc" { "e" "`))
	if got := string(b); got != `{"a":{"b":"1","c":{"d":"x\"y"}},"trunc":{"e":""}}` {
		t.Errorf("json %s", got)
	}
}

func TestAppManifestStateFlags(t *testing.T) {
	for in, want := range map[string]float64{" -4x": -4, "99999999999999999999999": 1e23, "-0": 0, "x": 0} {
		m := ParseAppManifest(`"AppState" { "appid" "1" "StateFlags" "` + in + `" }`)
		if m == nil || m.StateFlags != want {
			t.Errorf("StateFlags %q: got %+v, want %v", in, m, want)
		}
	}
	// 4294967300 & 4 is 4 after ToInt32.
	if SteamGameCandidate(`C:\S`, SteamManifest{AppID: "1", InstallDir: "g", StateFlags: 4294967300}, "") == nil {
		t.Error("ToInt32 wraps the flags before the &")
	}
}

func TestEpicManifestJSON(t *testing.T) {
	env := WinEnvFrom(noEnv)
	if c := EpicGameCandidate(`{"DisplayName":"G","InstallLocation":"D:\\G","n":1e400}`, env); c == nil || c.Rule != `D:\G\` {
		t.Errorf("1e400 is Infinity to JSON.parse, not an error: %+v", c)
	}
	for _, text := range []string{"[1]", `{"DisplayName":"G","InstallLocation":"D:\\G"} x`, "{not json", "null"} {
		if c := EpicGameCandidate(text, env); c != nil {
			t.Errorf("%q: got %+v", text, c)
		}
	}
}

func TestTokenizeExecAndEnv(t *testing.T) {
	for in, want := range map[string][]string{
		"a %%% b":                            {"a", "%%", "b"},
		"a%\nb":                              {"a%", "b"},
		`"x\y" \"z`:                          {`x\y`, `"z`},
		"%f%%":                               {"%"},
		`app ""`:                             {"app", ""},
		"app --rate=50%% --file=%f %i %c %k": {"app", "--rate=50%", "--file="},
	} {
		if got, ok := TokenizeExec(in); !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("TokenizeExec(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	if _, ok := TokenizeExec(`app "unterminated`); ok {
		t.Error("an unbalanced quote fails")
	}
	for _, c := range []struct{ in, want []string }{
		{[]string{"env", "-S\nx", "y"}, []string{"y"}},
		{[]string{"env", "--split-string=", "y"}, []string{"y"}},
		{[]string{"env", "-Sa b", "c"}, []string{"a", "b", "c"}},
		{[]string{"env", "-u"}, []string{}},
		{[]string{"env"}, []string{}},
		{[]string{"/usr/bin/env", "-u", "GTK_THEME", "-i", "GDK_BACKEND=x11", "--", "foo", "A=1"}, []string{"foo", "A=1"}},
	} {
		if got := StripEnvPrefix(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("StripEnvPrefix(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestDesktopEntries(t *testing.T) {
	keys := ParseDesktopEntry("[Desktop Entry]\nName=x\n2=a\nName=y\n1=b\nType=t\n")
	if got, want := keys.Keys(), []string{"1", "2", "Name", "Type"}; !reflect.DeepEqual(got, want) {
		t.Errorf("keys %q, want %q", got, want)
	}
	if name, _ := keys.Get("Name"); name != "x" {
		t.Errorf("the first Name wins, got %q", name)
	}
	// slice() counts UTF-16 code units, not bytes.
	if got := DesktopFileID("/\u00fc/", "/\u00fc/a/b.desktop"); got != "a-b.desktop" {
		t.Errorf("got %q", got)
	}
	if got := DesktopFileID("/ab/", "/\u00fc/a/b.desktop"); got != "-b.desktop" {
		t.Errorf("got %q", got)
	}
	if _, err := LinuxCandidate("x.desktop", NewDesktopEntry(), LinuxClassification{Exe: "/x"}); !errors.Is(err, ErrNoName) {
		t.Errorf("no Name= throws in TS, got %v", err)
	}
}

func TestMacBundleRoot(t *testing.T) {
	for in, want := range map[string]string{"/A.APP/x": "/A.APP", "/a\n.app/b.app/c": "/a\n.app", "/usr/local/bin/tool": "", "/Applications/.app/x": ""} {
		if got, _ := MacBundleRoot(in); got != want {
			t.Errorf("MacBundleRoot(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLinuxIconCandidatesKeepCase(t *testing.T) {
	got := LinuxIconCandidates("A.SVG", noEnv, "/h")[:3]
	want := []string{"/h/.icons/hicolor/256x256/apps/A.SVG", "/h/.local/share/icons/hicolor/256x256/apps/A.SVG", "/usr/local/share/icons/hicolor/256x256/apps/A.SVG"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q (an upper-case .SVG is not scalable)", got, want)
	}
}

func TestSettleWithin(t *testing.T) {
	pending := make(chan struct{})
	close(pending)
	start := time.Now()
	SettleWithin(pending, time.Hour)
	if time.Since(start) > time.Second {
		t.Error("a settled wait returns at once")
	}
	start = time.Now()
	SettleWithin(make(chan struct{}), 50*time.Millisecond)
	if time.Since(start) < 45*time.Millisecond {
		t.Error("an unsettled wait lasts its limit")
	}
}
