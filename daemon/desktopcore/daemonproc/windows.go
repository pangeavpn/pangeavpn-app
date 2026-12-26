package daemonproc

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

const (
	win32AccessDenied          = 5
	win32ServiceAlreadyRunning = 1056
	win32ServiceDisabled       = 1058
	win32ServiceDoesNotExist   = 1060
)

func statusIs(r Result, code int) bool { return r.Status != nil && *r.Status == code }

func (m *Manager) startProcessElevatedWindows(ctx context.Context, filePath string, args []string) outcome {
	escapedPath := psSingleQuote(filePath)
	escapedWorkingDir := psSingleQuote(filepath.Dir(filePath))
	quotedArgs := make([]string, len(args))
	for i, arg := range args {
		quotedArgs[i] = "'" + psSingleQuote(arg) + "'"
	}
	appArgs := strings.Join(quotedArgs, ", ")
	launchDaemon := "Start-Process -FilePath '" + escapedPath + "' -WorkingDirectory '" + escapedWorkingDir + "' -WindowStyle Hidden"
	if len(appArgs) > 0 {
		launchDaemon = "Start-Process -FilePath '" + escapedPath + "' -WorkingDirectory '" + escapedWorkingDir + "' -ArgumentList @(" + appArgs + ") -WindowStyle Hidden"
	}
	innerCommand := strings.Join([]string{
		"$ErrorActionPreference = 'SilentlyContinue'",
		// Clear the inherited state-dir override — otherwise user-level code could
		// redirect the elevated daemon's token/config/kill-switch state to a dir it owns.
		"Remove-Item Env:PANGEA_APP_SUPPORT_DIR -ErrorAction SilentlyContinue",
		"$daemonPids = @()",
		"$daemonPids += (Get-Process -Name daemon,PangeaDaemon -ErrorAction SilentlyContinue | Select-Object -ExpandProperty Id)",
		"$daemonPids += (Get-NetTCPConnection -LocalAddress '127.0.0.1' -LocalPort 8787 -ErrorAction SilentlyContinue | Select-Object -ExpandProperty OwningProcess)",
		"$daemonPids = $daemonPids | Where-Object { $_ } | Select-Object -Unique",
		"foreach ($daemonPid in $daemonPids) { Stop-Process -Id $daemonPid -Force -ErrorAction SilentlyContinue }",
		// The daemon refuses a state dir the installing user owns; give it the
		// Administrators-owned, admin-only ACL the installer applies.
		`$stateDir = Join-Path $env:SystemDrive 'ProgramData\PangeaVPN'`,
		// A junction is left alone: takeown and icacls would rewrite its target.
		"if ((Test-Path -LiteralPath $stateDir) -and -not ((Get-Item -LiteralPath $stateDir -Force).Attributes -band [IO.FileAttributes]::ReparsePoint)) { takeown.exe /F $stateDir /A | Out-Null; icacls.exe $stateDir /inheritance:r /grant:r '*S-1-5-18:(OI)(CI)F' '*S-1-5-32-544:(OI)(CI)F' | Out-Null }",
		launchDaemon,
	}, "; ")
	encodedInner := psEncodedCommand(innerCommand)
	command := strings.Join([]string{
		"$ErrorActionPreference = 'Stop'",
		"try {",
		"  $process = Start-Process -FilePath 'powershell.exe' -Verb RunAs -WindowStyle Hidden -Wait -PassThru -ArgumentList @(",
		"    '-NoProfile',",
		"    '-ExecutionPolicy', 'Bypass',",
		"    '-EncodedCommand', '" + encodedInner + "'",
		"  )",
		"  exit $process.ExitCode",
		"} catch { exit 1 }",
	}, "\n")
	encodedOuter := psEncodedCommand(command)

	result := m.deps.Runner.Run(ctx, Command{
		Name:        "powershell.exe",
		Args:        []string{"-NoProfile", "-ExecutionPolicy", "Bypass", "-EncodedCommand", encodedOuter},
		WindowsHide: true,
	})

	if result.Err != nil {
		return outcome{message: "Failed to request daemon elevation: " + result.Err.Error()}
	}
	if !statusIs(result, 0) {
		return outcome{message: "Administrator approval was cancelled or the daemon could not be started."}
	}
	return okOutcome
}

func (m *Manager) restartWindowsDaemonServiceElevated(ctx context.Context) outcome {
	validation := m.validateWindowsDaemonServiceInstallation(ctx)
	if !validation.ok {
		return validation
	}

	innerCommand := strings.Join([]string{
		"$ErrorActionPreference = 'Stop'",
		"$service = Get-Service -Name 'PangeaDaemon'",
		"if ($service.Status -eq 'Stopped') { Start-Service -Name 'PangeaDaemon' } else { Restart-Service -Name 'PangeaDaemon' -Force }",
		"$service.WaitForStatus('Running', [TimeSpan]::FromSeconds(15))",
	}, "; ")
	encodedInner := psEncodedCommand(innerCommand)
	outerCommand := strings.Join([]string{
		"$ErrorActionPreference = 'Stop'",
		"try {",
		"  $process = Start-Process -FilePath 'powershell.exe' -Verb RunAs -WindowStyle Hidden -Wait -PassThru -ArgumentList @(",
		"    '-NoProfile',",
		"    '-ExecutionPolicy', 'Bypass',",
		"    '-EncodedCommand', '" + encodedInner + "'",
		"  )",
		"  exit $process.ExitCode",
		"} catch { exit 1 }",
	}, "\n")
	result := m.deps.Runner.Run(ctx, Command{
		Name:        "powershell.exe",
		Args:        []string{"-NoProfile", "-ExecutionPolicy", "Bypass", "-EncodedCommand", psEncodedCommand(outerCommand)},
		WindowsHide: true,
	})

	if result.Err != nil {
		return outcome{message: "Failed to request daemon elevation: " + result.Err.Error()}
	}
	if !statusIs(result, 0) {
		return outcome{message: "Administrator approval was cancelled or the daemon service could not be restarted."}
	}
	return okOutcome
}

func (m *Manager) ensureWindowsDaemonServiceRunning(ctx context.Context) outcome {
	validation := m.validateWindowsDaemonServiceInstallation(ctx)
	if !validation.ok {
		return validation
	}

	// sc.exe localizes its messages, but its exit status is the Win32 error code.
	query := m.deps.Runner.Run(ctx, Command{Name: "sc.exe", Args: []string{"query", "PangeaDaemon"}, WindowsHide: true})
	if statusIs(query, win32ServiceDoesNotExist) {
		return outcome{message: "PangeaDaemon service is not installed. Run the installer Repair option as administrator."}
	}
	if statusIs(query, win32AccessDenied) {
		return outcome{message: "Access denied while checking PangeaDaemon service. Run installer repair as administrator."}
	}
	// toUpperCase() and strings.ToUpper differ only in special-casing
	// expansions (ß -> SS, ...), none of which can form "RUNNING".
	if strings.Contains(strings.ToUpper(combineOutput(query)), "RUNNING") {
		return okOutcome
	}

	start := m.deps.Runner.Run(ctx, Command{Name: "sc.exe", Args: []string{"start", "PangeaDaemon"}, WindowsHide: true})

	if statusIs(start, 0) || statusIs(start, win32ServiceAlreadyRunning) {
		return okOutcome
	}
	if statusIs(start, win32ServiceDoesNotExist) {
		return outcome{message: "PangeaDaemon service is missing. Reinstall or run installer repair as administrator."}
	}
	if statusIs(start, win32AccessDenied) {
		return outcome{message: "PangeaDaemon exists but cannot be started without elevated repair permissions."}
	}
	if statusIs(start, win32ServiceDisabled) {
		return outcome{message: "PangeaDaemon service is disabled. Enable it in Services or run installer repair."}
	}

	return outcome{message: "Failed to start PangeaDaemon service. " + clientkit.JSTrim(combineOutput(start))}
}

func (m *Manager) validateWindowsDaemonServiceInstallation(ctx context.Context) outcome {
	expectedExecutable := m.expectedWindowsServiceDaemonPath()
	// The registry value, not `sc qc`, whose field labels are translated on non-English Windows.
	query := m.deps.Runner.Run(ctx, Command{
		Name:        "reg.exe",
		Args:        []string{"query", `HKLM\SYSTEM\CurrentControlSet\Services\PangeaDaemon`, "/v", "ImagePath"},
		WindowsHide: true,
	})
	if statusIs(query, 1) {
		return outcome{message: "PangeaDaemon service is not installed. Run the installer Repair option as administrator."}
	}
	if !statusIs(query, 0) {
		return outcome{message: "PangeaDaemon service configuration could not be verified. Run installer repair as administrator."}
	}
	configuredExecutable, ok := parseServiceExecutablePath(combineOutput(query))
	if !ok {
		return outcome{message: "PangeaDaemon service path could not be verified. Run installer repair as administrator."}
	}
	if !sameWindowsPath(configuredExecutable, expectedExecutable) {
		return outcome{message: fmt.Sprintf("PangeaDaemon service path is %s, expected %s. Run installer repair as administrator.", configuredExecutable, expectedExecutable)}
	}
	return okOutcome
}

func (m *Manager) expectedWindowsServiceDaemonPath() string {
	programData, _ := m.deps.getenv("ProgramData")
	programData = clientkit.JSTrim(programData)
	if programData == "" {
		programData = `C:\ProgramData`
	}
	// path.join on the Windows machine this runs on; win32 rules on any host
	// so the check is the same wherever it is tested.
	return clientkit.NodePathWin32Join(programData, "PangeaVPN", "PangeaDaemon.exe")
}

// imagePathPattern is /^\s*ImagePath\s+REG_(?:EXPAND_)?SZ\s+(.+)$/im with
// JavaScript's meanings spelled out, since Go's differ: \s is ECMAScript
// whitespace, . stops at any line terminator, ^ and $ (multiline) sit next
// to \n, \r, U+2028 or U+2029, and /i folds ASCII letters only (Go's (?i)
// would also let ſ match s).
var imagePathPattern = func() *regexp.Regexp {
	const ws = `[\t\n\v\f\r \x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]`
	const eol = `\n\r\x{2028}\x{2029}`
	return regexp.MustCompile(`(?:^|[` + eol + `])` + ws + `*` +
		`[Ii][Mm][Aa][Gg][Ee][Pp][Aa][Tt][Hh]` + ws + `+` +
		`[Rr][Ee][Gg]_(?:[Ee][Xx][Pp][Aa][Nn][Dd]_)?[Ss][Zz]` + ws + `+` +
		`([^` + eol + `]+)(?:$|[` + eol + `])`)
}()

// parseServiceExecutablePath is the executable in `reg query`'s ImagePath
// line; ok is false (TS null) when there is none.
func parseServiceExecutablePath(regQueryOutput string) (string, bool) {
	match := imagePathPattern.FindStringSubmatch(regQueryOutput)
	if match == nil {
		return "", false
	}

	raw := clientkit.JSTrim(match[1])
	if raw == "" {
		return "", false
	}

	if strings.HasPrefix(raw, `"`) {
		end := strings.Index(raw[1:], `"`)
		if end >= 0 {
			end++
		}
		if end > 1 {
			return raw[1:end], true
		}
		return "", false
	}

	// An unquoted ImagePath has no reliable delimiter for a path containing
	// spaces, so trust the whole remainder rather than truncate at the first one.
	return raw, true
}

func sameWindowsPath(a, b string) bool {
	return clientkit.JSToLower(clientkit.NodePathWin32Normalize(a)) == clientkit.JSToLower(clientkit.NodePathWin32Normalize(b))
}
