package appcatalog

import (
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// VdfObject is one level of Valve KeyValues. A value is a string or a
// *VdfObject. Keys keep JavaScript's property order (array-index keys first,
// in numeric order, then the rest as first set), which steamLibraryPaths
// walks in.
type VdfObject struct {
	keys   []string
	values map[string]any
}

func newVdfObject() *VdfObject { return &VdfObject{values: map[string]any{}} }

// Get returns a key's value: a string or a *VdfObject.
func (o *VdfObject) Get(key string) (any, bool) {
	v, ok := o.values[key]
	return v, ok
}

func (o *VdfObject) set(key string, value any) {
	if _, ok := o.values[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.values[key] = value
}

// Keys lists the keys in Object.keys order.
func (o *VdfObject) Keys() []string { return clientkit.JSPropertyOrder(o.keys) }

// MarshalJSON writes the keys in Object.keys order.
func (o *VdfObject) MarshalJSON() ([]byte, error) {
	return marshalOrdered(o.keys, func(k string) any { return o.values[k] })
}

// ParseVdf reads Valve KeyValues text (libraryfolders.vdf,
// appmanifest_*.acf). Keys are lower-cased: Steam treats them
// case-insensitively.
func ParseVdf(text string) *VdfObject {
	i := 0
	n := len(text)
	at := func(j int) byte { // text[j], or 0 past the end (never a byte we look for)
		if j < n {
			return text[j]
		}
		return 0
	}

	skip := func() {
		for i < n {
			if text[i] == '/' && at(i+1) == '/' {
				for i < n && text[i] != '\n' {
					i++
				}
			} else if r, size, _ := runeAt(text, i); clientkit.IsJSWhitespace(r) {
				i += size
			} else {
				return
			}
		}
	}

	readString := func() (string, bool) {
		if at(i) == '"' {
			i++
			var out strings.Builder
			for i < n && text[i] != '"' {
				if text[i] == '\\' && i+1 < n {
					switch next := text[i+1]; next {
					case 'n':
						out.WriteByte('\n')
					case 't':
						out.WriteByte('\t')
					default:
						out.WriteByte(next)
					}
					i += 2
				} else {
					out.WriteByte(text[i])
					i++
				}
			}
			i++
			return out.String(), true
		}
		start := i
		for i < n {
			r, size, _ := runeAt(text, i)
			if clientkit.IsJSWhitespace(r) || r == '{' || r == '}' || r == '"' {
				break
			}
			i += size
		}
		if i > start {
			return text[start:i], true
		}
		return "", false
	}

	var parseObject func(depth int) *VdfObject
	parseObject = func(depth int) *VdfObject {
		object := newVdfObject()
		for {
			skip()
			if i >= n {
				return object
			}
			if text[i] == '}' {
				i++
				return object
			}
			if text[i] == '{' {
				i++
				if depth < 32 {
					parseObject(depth + 1)
				}
				continue
			}
			key, ok := readString()
			if !ok {
				i++
				continue
			}
			skip()
			if at(i) == '{' {
				i++
				if depth < 32 {
					object.set(clientkit.JSToLower(key), parseObject(depth+1))
				} else {
					object.set(clientkit.JSToLower(key), newVdfObject())
				}
			} else {
				value, ok := readString()
				if !ok {
					continue
				}
				object.set(clientkit.JSToLower(key), value)
			}
			skip()
			if at(i) == '[' {
				for i < n && text[i] != ']' {
					i++
				}
				i++
			}
		}
	}

	return parseObject(0)
}

// SteamLibraryPaths is every Steam library folder: the root itself, then each
// `path` (new format) or numbered value (pre-2021 format) in libraryfolders.vdf.
func SteamLibraryPaths(libraryFoldersVdf, steamRoot string) []string {
	paths := []string{WinNormalize(steamRoot)}
	if folders, ok := ParseVdf(libraryFoldersVdf).values["libraryfolders"].(*VdfObject); ok {
		for _, key := range folders.Keys() {
			if !isDigits(key) {
				continue
			}
			var path string
			switch value := folders.values[key].(type) {
			case string:
				path = value
			case *VdfObject:
				path, _ = value.values["path"].(string)
			}
			if path != "" {
				paths = append(paths, WinNormalize(path))
			}
		}
	}
	seen := map[string]bool{}
	out := []string{}
	for _, path := range paths {
		key := winKey(path)
		if path == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, path)
	}
	return out
}

// SteamManifest is what an appmanifest_*.acf says about one app.
type SteamManifest struct {
	AppID      string  `json:"appId"`
	Name       string  `json:"name"`
	InstallDir string  `json:"installDir"`
	StateFlags float64 `json:"stateFlags"` // a JS number: parseInt of the field, 0 when unreadable
}

// ParseAppManifest reads an appmanifest; nil when it names no numeric app id.
func ParseAppManifest(text string) *SteamManifest {
	state, ok := ParseVdf(text).values["appstate"].(*VdfObject)
	if !ok {
		return nil
	}
	field := func(key string) string {
		s, _ := state.values[key].(string)
		return s
	}
	appID := field("appid")
	if !isDigits(appID) {
		return nil
	}
	flags := parseIntBase10(field("stateflags"))
	if flags != flags || flags == 0 { // NaN || 0, and -0 becomes 0
		flags = 0
	}
	return &SteamManifest{
		AppID:      appID,
		Name:       field("name"),
		InstallDir: field("installdir"),
		StateFlags: flags,
	}
}

const steamRedistAppID = "228980"

// SteamGameCandidate is a fully installed game as a folder rule, or nil for
// redistributables, partial installs and odd install dirs. iconFile "" means
// none.
func SteamGameCandidate(library string, manifest SteamManifest, iconFile string) *CatalogCandidate {
	if toInt32(manifest.StateFlags)&4 == 0 || manifest.AppID == steamRedistAppID {
		return nil
	}
	installDir := clientkit.JSTrim(manifest.InstallDir)
	if installDir == "" || strings.ContainsAny(installDir, "\\/:") || installDir == "." || installDir == ".." {
		return nil
	}
	dir := strings.TrimRight(WinNormalize(library), "\\") + "\\steamapps\\common\\" + installDir
	name := clientkit.JSTrim(manifest.Name)
	if name == "" {
		name = installDir
	}
	icon := &IconSource{Kind: "dirExe", Path: dir}
	if iconFile != "" {
		icon = &IconSource{Kind: "image", Path: iconFile}
	}
	return &CatalogCandidate{
		AppEntry:   AppEntry{ID: "steam:" + manifest.AppID, Name: name, Rule: dir + "\\", Exe: "", Kind: "dir"},
		IconSource: icon,
	}
}

// InternetShortcut is the [InternetShortcut] fields of a .url file.
type InternetShortcut struct {
	URL      string `json:"url"`
	IconFile string `json:"iconFile"`
}

// ParseInternetShortcut reads a .url file.
func ParseInternetShortcut(text string) InternetShortcut {
	inSection := false
	var out InternetShortcut
	for _, raw := range splitLines(text) {
		line := clientkit.JSTrim(raw)
		if strings.HasPrefix(line, "[") {
			inSection = clientkit.JSToLower(line) == "[internetshortcut]"
			continue
		}
		if !inSection {
			continue
		}
		eq := strings.Index(line, "=")
		if eq <= 0 {
			continue
		}
		key := clientkit.JSToLower(clientkit.JSTrim(line[:eq]))
		value := clientkit.JSTrim(line[eq+1:])
		if key == "url" {
			out.URL = value
		}
		if key == "iconfile" {
			out.IconFile = value
		}
	}
	return out
}

var (
	steamRunGameID = regexp.MustCompile(`^steam://rungameid/(\d+)\b`)
	steamGamesIcon = regexp.MustCompile(`^([a-z]:\\` + reNT + `*?)\\steam\\games\\[^\\]+$`)
	// /^\s*SteamPath\s+REG_(?:EXPAND_)?SZ\s+(.+?)\s*$/im, with the m flag's ^
	// and $ spelled out: ^ may also follow, and $ precede, any line terminator.
	regSteamPath = regexp.MustCompile(`(?:^|` + reTerm + `)` + reWS + `*steampath` + reWS + `+reg_(?:expand_)?sz` + reWS + `+(` + reNT + `+?)` + reWS + `*(?:` + reTerm + `|$)`)
)

// submatch runs re over lowerASCII(s) and slices capture group 1 from s.
func submatch(re *regexp.Regexp, s string) (string, bool) {
	m := re.FindStringSubmatchIndex(lowerASCII(s))
	if m == nil {
		return "", false
	}
	return s[m[2]:m[3]], true
}

// SteamAppIDFromURL is the game id in a steam://rungameid/ URL.
func SteamAppIDFromURL(url string) (string, bool) {
	return submatch(steamRunGameID, clientkit.JSTrim(url))
}

// SteamRootFromIconFile: Steam keeps game icons in <root>\steam\games, so a
// shortcut's icon locates Steam.
func SteamRootFromIconFile(iconFile string) (string, bool) {
	return submatch(steamGamesIcon, WinNormalize(iconFile))
}

// ParseRegSteamPath reads `reg query HKCU\Software\Valve\Steam /v SteamPath` output.
func ParseRegSteamPath(stdout string) (string, bool) {
	path, ok := submatch(regSteamPath, stdout)
	if !ok {
		return "", false
	}
	return WinNormalize(path), true
}

// parseJSONObject is JSON.parse for a text that must hold an object: nil when
// it does not parse or is not an object. Numbers stay unparsed, so one out of
// float64's range (which JSON.parse reads as Infinity) is no error.
func parseJSONObject(text string) map[string]any {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil // trailing data
	}
	object, _ := v.(map[string]any)
	return object
}

// EpicGameCandidate is an Epic Games Launcher .item manifest as a folder rule.
func EpicGameCandidate(text string, env WinEnv) *CatalogCandidate {
	manifest := parseJSONObject(text)
	if manifest == nil || manifest["bIsIncompleteInstall"] == true {
		return nil
	}
	location := ""
	if s, ok := manifest["InstallLocation"].(string); ok {
		location = strings.TrimRight(WinNormalize(s), "\\")
	}
	name := ""
	if s, ok := manifest["DisplayName"].(string); ok {
		name = clientkit.JSTrim(s)
	}
	appName := name
	if s, ok := manifest["AppName"].(string); ok {
		appName = s
	}
	if location == "" || name == "" || !winLocalTarget(location) || IsWinProtectedDir(location, env) {
		return nil
	}
	launch := ""
	if s, ok := manifest["LaunchExecutable"].(string); ok {
		launch = WinNormalize(s)
	}
	icon := &IconSource{Kind: "dirExe", Path: location}
	if launch != "" && !strings.Contains(launch, "..") {
		icon = &IconSource{Kind: "exe", Path: location + "\\" + launch}
	}
	return &CatalogCandidate{
		AppEntry:   AppEntry{ID: "epic:" + appName, Name: name, Rule: location + "\\", Exe: "", Kind: "dir"},
		IconSource: icon,
	}
}
