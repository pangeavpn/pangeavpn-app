package appcatalog

import (
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/splittunnel"
)

// WinEnv is the Windows folders the rules are checked against.
type WinEnv struct {
	SystemRoot            string `json:"systemRoot"`
	ProgramFiles          string `json:"programFiles"`
	ProgramFilesX86       string `json:"programFilesX86"`
	ProgramData           string `json:"programData"`
	UsersRoot             string `json:"usersRoot"`
	UserProfile           string `json:"userProfile"`
	AppData               string `json:"appData"`
	LocalAppData          string `json:"localAppData"`
	Temp                  string `json:"temp"`
	CommonProgramFiles    string `json:"commonProgramFiles"`
	CommonProgramFilesX86 string `json:"commonProgramFilesX86"`
}

// WinNormalize trims, turns / into \ and collapses runs of \ except one
// at the very start (so a UNC prefix survives as \\).
func WinNormalize(path string) string {
	s := strings.ReplaceAll(clientkit.JSTrim(path), "/", "\\")
	// .replace(/(?<!^)\\{2,}/g, "\\")
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			i++
			continue
		}
		j := i
		for j < len(s) && s[j] == '\\' {
			j++
		}
		start := i
		if start == 0 {
			// A match may not start at 0, but the run's tail from 1 still can.
			b.WriteByte('\\')
			start = 1
		}
		if j > start {
			b.WriteByte('\\') // one backslash, or a run of them collapsed to one
		}
		i = j
	}
	return b.String()
}

func winKey(path string) string {
	return clientkit.JSToLower(strings.TrimRight(WinNormalize(path), "\\"))
}

// WinDirname is the folder holding path, or path itself at a root.
func WinDirname(path string) string {
	normalized := strings.TrimRight(WinNormalize(path), "\\")
	at := strings.LastIndex(normalized, "\\")
	if at <= 0 {
		return normalized
	}
	return normalized[:at]
}

// WinBasename is the last segment of path.
func WinBasename(path string) string {
	return lastSegment(WinNormalize(path), "win32")
}

// WinEnvFrom reads the folders from the environment. getenv is os.Getenv in
// the app, which on Windows is case-insensitive as process.env is; an unset
// and an empty variable both take the default.
func WinEnvFrom(getenv func(string) string) WinEnv {
	or := func(values ...string) string {
		for _, v := range values {
			if v != "" {
				return v
			}
		}
		return ""
	}
	drive := or(getenv("SystemDrive"), "C:")
	userProfile := getenv("USERPROFILE")
	usersRoot := drive + "\\Users"
	if userProfile != "" {
		usersRoot = WinDirname(userProfile)
	}
	return WinEnv{
		SystemRoot:            or(getenv("SystemRoot"), getenv("windir"), drive+"\\Windows"),
		ProgramFiles:          or(getenv("ProgramFiles"), drive+"\\Program Files"),
		ProgramFilesX86:       or(getenv("ProgramFiles(x86)"), drive+"\\Program Files (x86)"),
		ProgramData:           or(getenv("ProgramData"), drive+"\\ProgramData"),
		UsersRoot:             usersRoot,
		UserProfile:           userProfile,
		AppData:               getenv("APPDATA"),
		LocalAppData:          getenv("LOCALAPPDATA"),
		Temp:                  or(getenv("TEMP"), getenv("TMP")),
		CommonProgramFiles:    getenv("CommonProgramFiles"),
		CommonProgramFilesX86: getenv("CommonProgramFiles(x86)"),
	}
}

func isInsideOrEqual(path, root string) bool {
	return path == root || strings.HasPrefix(path, root+"\\")
}

var (
	reUsersOrProfile = regexp.MustCompile(`^[a-z]:\\users(\\[^\\]+)?$`)
	reProfileAppData = regexp.MustCompile(`^[a-z]:\\users\\[^\\]+\\appdata(\\(local|roaming|locallow)(\\programs)?)?$`)
	reProfilePrefix  = regexp.MustCompile(`^[a-z]:\\users\\[^\\]+\\`)
	reSharedProfile  = regexp.MustCompile(`^(desktop|downloads|documents|music|pictures|videos|onedrive[^\\]*(\\[^\\]+)?|appdata\\(local|roaming)\\(temp|microsoft))$`)
	rePublic         = regexp.MustCompile(`^[a-z]:\\users\\public(\\[^\\]+)?$`)
	reCommonFiles    = regexp.MustCompile(`^[a-z]:\\program files( \(x86\))?\\common files$`)
)

func isLowerDriveLetter(c byte) bool { return 'a' <= c && c <= 'z' }

// IsWinProtectedDir: folders a rule must never be (or contain): drive roots,
// system and shared install roots, profile and AppData roots, and anything
// under %SystemRoot%.
func IsWinProtectedDir(dir string, env WinEnv) bool {
	d := winKey(dir)
	// !/^[a-z]:(\\|$)/.test(d) || /^[a-z]:$/.test(d)
	if len(d) < 2 || !isLowerDriveLetter(d[0]) || d[1] != ':' || len(d) == 2 || d[2] != '\\' {
		return true
	}
	var roots []string
	add := func(root string) {
		if root != "" {
			roots = append(roots, winKey(root))
		}
	}
	add(env.SystemRoot)
	add(env.ProgramFiles)
	add(env.ProgramFilesX86)
	add(env.ProgramData)
	add(env.UsersRoot)
	add(env.UserProfile)
	add(env.AppData)
	add(env.LocalAppData)
	if env.LocalAppData != "" {
		add(env.LocalAppData + "\\Programs")
	}
	if env.ProgramFiles != "" {
		add(env.ProgramFiles + "\\WindowsApps")
	}
	if env.UserProfile != "" {
		add(env.UserProfile + "\\AppData")
	}
	for _, root := range roots {
		if isInsideOrEqual(root, d) {
			return true
		}
	}
	if env.SystemRoot != "" && isInsideOrEqual(d, winKey(env.SystemRoot)) {
		return true
	}
	if reUsersOrProfile.MatchString(d) {
		return true
	}
	return reProfileAppData.MatchString(d)
}

// IsWinSharedDir: folders unrelated programs share (Downloads, Desktop, Temp,
// Common Files): fine to hold an app, but a folder rule for one would let
// everything else in it bypass the VPN too.
func IsWinSharedDir(dir string, env WinEnv) bool {
	d := winKey(dir)
	profiles := []string{reProfilePrefix.FindString(d)}
	if env.UserProfile != "" {
		profiles = append(profiles, winKey(env.UserProfile)+"\\")
	}
	for _, profile := range profiles {
		if profile != "" && strings.HasPrefix(d, profile) && reSharedProfile.MatchString(d[len(profile):]) {
			return true
		}
	}
	if rePublic.MatchString(d) || reCommonFiles.MatchString(d) {
		return true
	}
	for _, root := range []string{env.Temp, env.CommonProgramFiles, env.CommonProgramFilesX86} {
		if root != "" && winKey(root) == d {
			return true
		}
	}
	return false
}

func refusesFolderRule(dir string, env WinEnv) bool {
	return IsWinProtectedDir(dir, env) || IsWinSharedDir(dir, env)
}

// SplitWinArgs splits a shortcut's argument string like CommandLineToArgvW,
// minus its backslash rules.
func SplitWinArgs(args string) []string {
	out := []string{}
	var current strings.Builder
	inToken := false
	quoted := false
	for _, char := range args {
		switch {
		case char == '"':
			quoted = !quoted
			inToken = true
		case !quoted && clientkit.IsJSWhitespace(char):
			if inToken {
				out = append(out, current.String())
			}
			current.Reset()
			inToken = false
		default:
			current.WriteRune(char)
			inToken = true
		}
	}
	if inToken {
		out = append(out, current.String())
	}
	return out
}

// SquirrelProcessStart is the app a Squirrel `Update.exe --processStart X.exe`
// shortcut launches; ok is false for none.
func SquirrelProcessStart(args string) (string, bool) {
	argv := SplitWinArgs(args)
	for i, token := range argv {
		// /^--processStart(?:AndWait)?(?:=(.*))?$/i
		lower := lowerASCII(token)
		if !strings.HasPrefix(lower, "--processstart") {
			continue
		}
		rest := token[len("--processstart"):]
		if strings.HasPrefix(lowerASCII(rest), "andwait") {
			rest = rest[len("andwait"):]
		}
		var value string
		defined := false
		switch {
		case rest == "":
			if i+1 < len(argv) {
				value, defined = argv[i+1], true
			}
		case rest[0] == '=' && strings.IndexFunc(rest[1:], isLineTerminator) < 0:
			value, defined = rest[1:], true
		default:
			continue
		}
		if defined && isPlainExeName(value) {
			return value, true
		}
		return "", false
	}
	return "", false
}

// isPlainExeName is /^[^\\/:*?"<>|]+\.exe$/i.
func isPlainExeName(value string) bool {
	return len(value) > len(".exe") && hasSuffixFold(value, ".exe") && !strings.ContainsAny(value, "\\/:*?\"<>|")
}

var (
	squirrelAppDir   = regexp.MustCompile(`^app-(\d+(?:\.\d+)+)$`)
	versionHashDir   = regexp.MustCompile(`^version-[0-9a-f]{16}$`)
	dottedVersionDir = regexp.MustCompile(`^\d+(?:\.\d+){1,3}$`)
)

func isSquirrelAppDir(name string) bool { return squirrelAppDir.MatchString(lowerASCII(name)) }

// SquirrelAppDirs is the `app-<version>` folders, newest first.
func SquirrelAppDirs(names []string) []string {
	version := func(name string) []float64 {
		m := squirrelAppDir.FindStringSubmatchIndex(lowerASCII(name))
		capture := ""
		if m != nil {
			capture = name[m[2]:m[3]]
		}
		var out []float64
		for _, part := range strings.Split(capture, ".") {
			out = append(out, clientkit.JSNumber(part))
		}
		return out
	}
	out := []string{}
	for _, name := range names {
		if isSquirrelAppDir(name) {
			out = append(out, name)
		}
	}
	slices.SortStableFunc(out, func(a, b string) int {
		va, vb := version(a), version(b)
		at := func(v []float64, i int) float64 {
			if i < len(v) {
				return v[i]
			}
			return 0
		}
		for i := 0; i < max(len(va), len(vb)); i++ {
			diff := at(vb, i) - at(va, i)
			if diff != 0 {
				// A NaN diff (Infinity - Infinity) ends the comparison as a tie,
				// as Array.prototype.sort reads NaN as 0.
				if math.IsNaN(diff) {
					return 0
				}
				if diff < 0 {
					return -1
				}
				return 1
			}
		}
		return 0
	})
	return out
}

// WinProbe is the filesystem as deriveWinRule sees it.
type WinProbe interface {
	Exists(path string) (bool, error)
	List(dir string) ([]string, error)
}

// DerivedRule is a shortcut target turned into a rule.
type DerivedRule struct {
	Rule string  `json:"rule"`
	Kind AppKind `json:"kind"` // "file" | "dir"
	Exe  string  `json:"exe"`
}

func newestSquirrelExe(root, app string, probe WinProbe) (string, bool, error) {
	names, err := probe.List(root)
	if err != nil {
		return "", false, err
	}
	for _, dir := range SquirrelAppDirs(names) {
		candidate := root + "\\" + dir + "\\" + app
		ok, err := probe.Exists(candidate)
		if err != nil {
			return "", false, err
		}
		if ok {
			return candidate, true, nil
		}
	}
	return "", false, nil
}

func isSquirrelRoot(dir string, probe WinProbe) (bool, error) {
	ok, err := probe.Exists(dir + "\\Update.exe")
	if err != nil || !ok {
		return false, err
	}
	names, err := probe.List(dir)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(names, isSquirrelAppDir), nil
}

func generalisedVersionDir(exe string, env WinEnv, probe WinProbe) (string, bool, error) {
	parts := strings.Split(WinDirname(exe), "\\")
	for i := len(parts) - 1; i >= 1; i-- {
		segment := parts[i]
		parent := strings.Join(parts[:i], "\\")
		var versioned bool
		if isSquirrelAppDir(segment) {
			ok, err := probe.Exists(parent + "\\Update.exe")
			if err != nil {
				return "", false, err
			}
			versioned = ok
		} else {
			lower := lowerASCII(segment)
			versioned = versionHashDir.MatchString(lower) || dottedVersionDir.MatchString(segment)
		}
		if !versioned {
			continue
		}
		if refusesFolderRule(parent, env) {
			return "", false, nil
		}
		return parent + "\\", true, nil
	}
	return "", false, nil
}

// DeriveWinRule turns a shortcut target into the rule that keeps matching
// across updates: Squirrel roots and versioned folders become folder rules,
// everything else the exe.
func DeriveWinRule(target, args string, env WinEnv, probe WinProbe) (DerivedRule, error) {
	exe := WinNormalize(target)
	dir := WinDirname(exe)
	exact := DerivedRule{Rule: exe, Kind: "file", Exe: exe}

	if clientkit.JSToLower(WinBasename(exe)) == "update.exe" {
		if app, ok := SquirrelProcessStart(args); ok {
			inner, found, err := newestSquirrelExe(dir, app, probe)
			if err != nil {
				return DerivedRule{}, err
			}
			if !refusesFolderRule(dir, env) {
				if !found {
					inner = exe
				}
				return DerivedRule{Rule: dir + "\\", Kind: "dir", Exe: inner}, nil
			}
			if found {
				return DerivedRule{Rule: inner, Kind: "file", Exe: inner}, nil
			}
			return exact, nil
		}
	}
	if !refusesFolderRule(dir, env) {
		root, err := isSquirrelRoot(dir, probe)
		if err != nil {
			return DerivedRule{}, err
		}
		if root {
			return DerivedRule{Rule: dir + "\\", Kind: "dir", Exe: exe}, nil
		}
	}
	generalised, ok, err := generalisedVersionDir(exe, env, probe)
	if err != nil {
		return DerivedRule{}, err
	}
	if ok {
		return DerivedRule{Rule: generalised, Kind: "dir", Exe: exe}, nil
	}
	return exact, nil
}

var (
	installerExe   = regexp.MustCompile(`^(unins\d*|uninst(all)?` + reNT + `*|` + reNT + `*uninstall` + reNT + `*|installer|setup)\.exe$`)
	uninstallArg   = regexp.MustCompile(`/(x|uninstall)\b`)
	windirAllowed  = setOf("mstsc.exe")
	genericHosts   = setOf("cmd.exe", "powershell.exe", "pwsh.exe", "wscript.exe", "cscript.exe", "mshta.exe", "rundll32.exe", "mmc.exe", "control.exe", "explorer.exe", "conhost.exe", "msiexec.exe", "python.exe", "pythonw.exe", "py.exe", "pyw.exe", "node.exe", "java.exe", "javaw.exe")
	winLocalTarget = func(t string) bool { return len(t) >= 3 && isASCIILetter(t[0]) && t[1] == ':' && t[2] == '\\' }
)

// WinShortcut is one Start-menu shortcut.
type WinShortcut struct {
	Name   string `json:"name"`
	Target string `json:"target"`
	Args   string `json:"args"`
}

// WinShortcutSkipReason is why a Start-menu shortcut is not offered, or ""
// to keep it.
func WinShortcutSkipReason(shortcut WinShortcut, env WinEnv, selfPaths []string) string {
	target := WinNormalize(shortcut.Target)
	if target == "" {
		return "noTarget"
	}
	if !winLocalTarget(target) {
		return "notLocal"
	}
	base := clientkit.JSToLower(WinBasename(target))
	if !strings.HasSuffix(base, ".exe") {
		return "notExe"
	}
	if base == "pangeavpn.exe" || slices.ContainsFunc(selfPaths, func(self string) bool { return winKey(self) == winKey(target) }) {
		return "self"
	}
	if strings.HasSuffix(base, "_proxy.exe") {
		return "proxy"
	}
	if base == "msiexec.exe" || installerExe.MatchString(lowerASCII(base)) || strings.Contains(base, "install") {
		return "installer"
	}
	if strings.Contains(lowerASCII(shortcut.Name), "install") || uninstallArg.MatchString(lowerASCII(shortcut.Args)) {
		return "installer"
	}
	if env.SystemRoot != "" && isInsideOrEqual(winKey(target), winKey(env.SystemRoot)) && !windirAllowed[base] {
		return "system"
	}
	if clientkit.JSTrim(shortcut.Args) != "" && genericHosts[base] {
		return "hostWithArgs"
	}
	return ""
}

// WinCandidate is the row for a derived shortcut.
func WinCandidate(name string, derived DerivedRule, args string) CatalogCandidate {
	candidate := CatalogCandidate{
		AppEntry: AppEntry{
			ID:   "win:" + splittunnel.SplitRuleKey(derived.Rule, "win32"),
			Name: name,
			Rule: derived.Rule,
			Exe:  derived.Exe,
			Kind: derived.Kind,
		},
		Args:       strPtr(args),
		IconSource: &IconSource{Kind: "exe", Path: derived.Exe},
	}
	if derived.Kind == "file" {
		candidate.Warning = WarningFor(derived.Exe, "win32")
	}
	return candidate
}
