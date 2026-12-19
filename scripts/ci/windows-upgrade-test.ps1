#Requires -Version 7.0
<#
.SYNOPSIS
  Runs the native Windows installer the way an existing user meets it: over
  the released Electron install. Then starts what it installed and uninstalls.

.DESCRIPTION
  For a throwaway machine (a GitHub windows runner), elevated. It installs
  and removes PangeaVPN and its PangeaDaemon service, so it refuses to start
  where PangeaVPN is already installed, and outside GitHub Actions without
  -AllowNonCi.

    1. Downloads PangeaVPN-Setup-<baseline>-<arch>.exe from the GitHub release
       (gh with GH_TOKEN, else the release URL) and checks its pinned SHA-256.
    2. Installs it with /S and checks it is the Electron install expected:
       directory, resources\app.asar, registry keys, service, shortcuts.
       Leaves marker files where user data lives and starts the Electron app.
    3. Installs the native installer with /S over it and checks that no
       Electron, Chromium or Node file is left, PangeaVPN.exe is the native
       app at this version, the one Apps & features entry shows it, the
       service runs the new daemon, the shortcuts still resolve and the
       markers are untouched.
    4. Starts the installed app on the mock bridge (--preview, --dump-layout),
       which needs no daemon and no account, then runs --host-selftest.
    5. Runs the registered QuietUninstallString and checks that the directory,
       the service, the registry keys and the shortcuts are gone.

  Every check of a phase is reported before the phase fails. On a failure the
  state of the machine is printed (service, registry, files, processes, the
  app's and the daemon's logs, event log) and the exit code is 1.

  What it relies on, from apps/desktop-windows/installer:
    pangeavpn.nsi   APP_GUID, INSTALL_REGISTRY_KEY, UNINSTALL_REGISTRY_KEY
    base.nsh        setInstallModePerAllUsers: an earlier InstallLocation wins,
                    else $PROGRAMFILES64\PangeaVPN; checkAppRunning closes a
                    running app, without asking when silent
    install.nsh     uninstallOldVersion runs the Electron uninstaller with
                    /S /KEEP_APP_DATA /allusers --keep-shortcuts --updated
    pangea.nsh      the PangeaDaemon service, run from %ProgramData%\PangeaVPN;
                    the desktop shortcut, which a silent install creates
    uninstall.nsh   user data is removed only with --delete-app-data

.EXAMPLE
  ./scripts/ci/windows-upgrade-test.ps1 -Installer dist\bin\windows\installer\x64\PangeaVPN-Setup-*-x64.exe -StagedDir dist\windows\x64\app
#>
[CmdletBinding()]
param(
  # The native installer: a path, or a wildcard that matches one file.
  [Parameter(Mandatory)][string]$Installer,
  # The staged layout it was built from (dist\windows\<arch>\app). When given,
  # the installed files must be these, byte for byte, plus the uninstaller
  # and its icon, and nothing else.
  [string]$StagedDir = '',
  [ValidateSet('x64', 'arm64')][string]$Arch = 'x64',
  # The version the installer must install. Default: apps/desktop/package.json.
  [string]$Version = '',
  # Downloads and the app's output files. Default: under RUNNER_TEMP.
  [string]$WorkDir = '',
  # Upgrade with no Electron app running. By default one is started first,
  # as a user's is (in the tray) when they run the installer.
  [switch]$NoRunningApp,
  # Measure both apps while they run (memory, processes, time to a window,
  # size on disk) and write the readings here. Off by default: it adds some
  # four minutes. .github/workflows/measure-footprint.yml turns it on.
  [string]$MeasureDir = '',
  # The Electron release to install first. 0.8.2 is the last stable one, the
  # one a user who updates has; 0.8.3-rc.5 is the last Electron build of
  # all, with the screens the native app has, which is what a measurement
  # compares like with like against.
  [ValidateSet('0.8.2', '0.8.3-rc.5')][string]$BaselineVersion = '0.8.2',
  [switch]$AllowNonCi
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'

# The release the native installer is run over: the last stable Electron
# build, as a user who updates has it. The hashes are its SHA256SUMS.txt.
$BaselineSha256 = @{
  '0.8.2'      = @{
    x64   = '0d5515651759df468cd621bef2a89ab41d2c14847dd92b465477efb87ef915bc'
    arm64 = '9169e970493f5919384f153e89b30fa9705574f0d3ccdb8841fe8407a54239bc'
  }
  '0.8.3-rc.5' = @{
    x64   = '283296f058e2df5b4e240f823b2fe526b6ef763a6f7ca7eee3671d0fb23edf72'
    arm64 = '8a42124a16467c36df24a924332a7acf5e2c3ba6423b953052c0a09d2eaaac5d'
  }
}[$BaselineVersion]
$Repo = 'pangeavpn/pangeavpn-app'

# pangeavpn.nsi: APP_GUID, INSTALL_REGISTRY_KEY, UNINSTALL_REGISTRY_KEY, APP_ID.
# Both installers write them in the 64-bit view (check64BitAndSetRegView).
$AppGuid = '92b4d900-57fb-59ac-85d9-40e18489914a'
$InstallKey = "Software\$AppGuid"
$UninstallRoot = 'Software\Microsoft\Windows\CurrentVersion\Uninstall'
$UninstallKey = "$UninstallRoot\$AppGuid"
$AumiKey = 'Software\Classes\AppUserModelId\com.pangea.pangeavpn'
$ServiceName = 'PangeaDaemon'
$ServiceRunning = 4

$RepoRoot = [System.IO.Path]::GetFullPath((Join-Path $PSScriptRoot '..\..'))
$ProgramFilesX86 = [Environment]::GetFolderPath('ProgramFilesX86')
# electron-builder chose $PROGRAMFILES64 for an x64 build only; its arm64
# build installed under "Program Files (x86)" (base.nsh).
$ExpectedInstallDir = if ($Arch -eq 'x64') { Join-Path $env:ProgramFiles 'PangeaVPN' } else { Join-Path $ProgramFilesX86 'PangeaVPN' }
# pangea.nsh, under SetShellVarContext all: $APPDATA, $SMPROGRAMS, $DESKTOP.
$StateDir = Join-Path $env:ProgramData 'PangeaVPN'
$DaemonPath = Join-Path $StateDir 'PangeaDaemon.exe'
$ExpectedImagePath = "`"$DaemonPath`" --service"
$StartMenuLink = Join-Path ([Environment]::GetFolderPath('CommonPrograms')) 'PangeaVPN.lnk'
$DesktopLink = Join-Path ([Environment]::GetFolderPath('CommonDesktopDirectory')) 'PangeaVPN.lnk'
$UiLog = Join-Path $env:APPDATA 'pangeavpn-desktop\logs\ui.log'

# Where user data lives (electron.nsh): the app's settings, Electron's two
# userData folders (the ones --delete-app-data removes), the daemon's state.
$Markers = @(
  (Join-Path $env:APPDATA 'pangeavpn-desktop\upgrade-test-marker.txt'),
  (Join-Path $env:APPDATA 'PangeaVPN\upgrade-test-marker.txt'),
  (Join-Path $env:APPDATA '@pangeavpn\desktop\upgrade-test-marker.txt'),
  (Join-Path $StateDir 'upgrade-test-marker.txt')
)

# Electron, Chromium and Node, as scripts/verify-windows-package.mjs names
# them for the staged layout (FORBIDDEN_NAMES, FORBIDDEN_PATTERNS).
$ElectronNames = @(
  'electron.exe', 'node.exe', 'node.dll', 'libnode.dll',
  'chrome_100_percent.pak', 'chrome_200_percent.pak', 'resources.pak', 'icudtl.dat',
  'snapshot_blob.bin', 'v8_context_snapshot.bin', 'natives_blob.bin',
  'ffmpeg.dll', 'libegl.dll', 'libglesv2.dll', 'vk_swiftshader.dll', 'vk_swiftshader_icd.json', 'vulkan-1.dll',
  'd3dcompiler_47.dll', 'dxcompiler.dll', 'dxil.dll', 'electron_wer.dll',
  'license.electron.txt', 'licenses.chromium.html', 'app-update.yml', 'elevate.exe', 'package.json'
)
$ElectronPatterns = @(
  '\.asar$', '(^|/)app\.asar\.unpacked(/|$)', '(^|/)node_modules(/|$)', '\.node$', '\.pak$',
  '^locales/', '^swiftshader/', '^resources/app(/|$)'
)

# Seconds. sc.exe stop alone may take 45 (PANGEA_STOP_WAIT_TICKS).
$Timeout = @{
  BaselineInstall = 600
  Upgrade         = 900
  ServiceRunning  = 90
  AppStart        = 120
  HostSelfTest    = 90
  Uninstaller     = 300
  Uninstalled     = 240
}

$script:Failures = [System.Collections.Generic.List[string]]::new()
$script:Warnings = [System.Collections.Generic.List[string]]::new()
$script:Started = Get-Date
$script:InstallDir = ''
$script:ElectronHashes = @{}
$script:ElectronProcessIds = @()
$script:MarkerText = ''
$script:PreflightPassed = $false

# --- reporting ----------------------------------------------------------------

function Write-Step([string]$Text) {
  Write-Host ''
  Write-Host "=== $Text"
}

function Format-Annotation([string]$Text) {
  return $Text.Replace('%', '%25').Replace("`r", '%0D').Replace("`n", '%0A')
}

function Write-Warn([string]$Text) {
  $script:Warnings.Add($Text)
  Write-Host "::warning::windows-upgrade-test: $(Format-Annotation $Text)"
}

# One check. A failed one is recorded and the phase goes on, so a run shows
# everything that is wrong at that point, not only the first thing.
function Assert-That {
  param([bool]$Condition, [string]$Expectation, [string]$Found = '')
  if ($Condition) {
    Write-Host "  ok    $Expectation"
    return
  }
  $line = if ($Found) { "$Expectation (found: $Found)" } else { $Expectation }
  Write-Host "  FAIL  $line"
  $script:Failures.Add($line)
}

function Complete-Phase([string]$Name) {
  if ($script:Failures.Count -gt 0) {
    throw "$Name failed $($script:Failures.Count) check(s)"
  }
}

function Wait-Until {
  param([scriptblock]$Condition, [int]$TimeoutSec, [int]$IntervalMs = 500)
  $deadline = [DateTime]::UtcNow.AddSeconds($TimeoutSec)
  while ($true) {
    if (& $Condition) { return $true }
    if ([DateTime]::UtcNow -ge $deadline) { return $false }
    Start-Sleep -Milliseconds $IntervalMs
  }
}

# --- reading the machine ------------------------------------------------------

function Get-RegistryValues {
  param([string]$SubKey, [string]$Hive = 'LocalMachine', [string]$View = 'Registry64')
  $base = [Microsoft.Win32.RegistryKey]::OpenBaseKey([Microsoft.Win32.RegistryHive]$Hive, [Microsoft.Win32.RegistryView]$View)
  try {
    $key = $base.OpenSubKey($SubKey)
    if ($null -eq $key) { return $null }
    try {
      $values = @{}
      foreach ($name in $key.GetValueNames()) { $values[$name] = $key.GetValue($name) }
      return $values
    } finally {
      $key.Dispose()
    }
  } finally {
    $base.Dispose()
  }
}

function Format-RegistryValues($Values) {
  if ($null -eq $Values) { return '<no such key>' }
  return (($Values.Keys | Sort-Object | ForEach-Object { "$_=$($Values[$_])" }) -join ' | ')
}

# Every Apps & features entry that is PangeaVPN's, in either view and for
# this user: an upgrade must leave one, under UNINSTALL_REGISTRY_KEY.
function Get-UninstallEntries {
  foreach ($where in @(@('LocalMachine', 'Registry64'), @('LocalMachine', 'Registry32'), @('CurrentUser', 'Registry64'))) {
    $base = [Microsoft.Win32.RegistryKey]::OpenBaseKey([Microsoft.Win32.RegistryHive]$where[0], [Microsoft.Win32.RegistryView]$where[1])
    try {
      $root = $base.OpenSubKey($UninstallRoot)
      if ($null -eq $root) { continue }
      try {
        foreach ($name in $root.GetSubKeyNames()) {
          $key = $root.OpenSubKey($name)
          if ($null -eq $key) { continue }
          try {
            $display = [string]$key.GetValue('DisplayName')
            if ($name -like "*$AppGuid*" -or $display -match '^PangeaVPN( |$)') {
              [pscustomobject]@{
                Where          = "$($where[0]) $($where[1])"
                Key            = $name
                DisplayName    = $display
                DisplayVersion = [string]$key.GetValue('DisplayVersion')
              }
            }
          } finally {
            $key.Dispose()
          }
        }
      } finally {
        $root.Dispose()
      }
    } finally {
      $base.Dispose()
    }
  }
}

function Format-Entries($Entries) {
  $list = @($Entries)
  if ($list.Count -eq 0) { return 'none' }
  return (($list | ForEach-Object { "[$($_.Where)] $($_.Key): $($_.DisplayName)" }) -join '; ')
}

# sc.exe and the registry, never Get-Service: a ServiceController left open
# in this process keeps a deleted service "marked for deletion" (1072), and
# the installer deletes and re-creates PangeaDaemon.
function Get-DaemonService {
  $text = (& sc.exe queryex $ServiceName 2>&1 | Out-String).Trim()
  $code = $LASTEXITCODE
  $service = [ordered]@{
    Exists    = ($code -ne 1060) # ERROR_SERVICE_DOES_NOT_EXIST
    State     = 0                # 1 stopped, 2 start pending, 3 stop pending, 4 running
    ProcessId = 0
    ImagePath = ''
    Start     = ''               # 2: automatic
    Account   = ''
    Text      = $text
  }
  if ($code -eq 0) {
    if ($text -match '(?m)^\s*STATE\s*:\s*(\d+)') { $service.State = [int]$Matches[1] }
    if ($text -match '(?m)^\s*PID\s*:\s*(\d+)') { $service.ProcessId = [int]$Matches[1] }
    $values = Get-RegistryValues "SYSTEM\CurrentControlSet\Services\$ServiceName"
    if ($null -ne $values) {
      $service.ImagePath = [string]$values['ImagePath']
      $service.Start = [string]$values['Start']
      $service.Account = [string]$values['ObjectName']
    }
  }
  return [pscustomobject]$service
}

# Test-Path refuses an empty path, which a missing registry value gives.
function Test-File([string]$Path) {
  return [bool]$Path -and (Test-Path -LiteralPath $Path -PathType Leaf)
}

function Get-Sha256([string]$Path) {
  if (-not (Test-File $Path)) { return '' }
  return (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash.ToLowerInvariant()
}

function Get-ShortcutTarget([string]$Path) {
  $shell = New-Object -ComObject WScript.Shell
  try {
    return [string]$shell.CreateShortcut($Path).TargetPath
  } finally {
    [void][System.Runtime.InteropServices.Marshal]::ReleaseComObject($shell)
  }
}

# Files under a directory, as forward-slash paths relative to it.
function Get-RelativeFiles([string]$Root) {
  if (-not $Root -or -not (Test-Path -LiteralPath $Root -PathType Container)) { return }
  $full = [System.IO.Path]::GetFullPath($Root).TrimEnd('\')
  Get-ChildItem -LiteralPath $full -Recurse -File -Force | ForEach-Object {
    $_.FullName.Substring($full.Length + 1).Replace('\', '/')
  }
}

function Get-ElectronFiles([string]$Root) {
  foreach ($rel in @(Get-RelativeFiles $Root)) {
    $name = ($rel -split '/')[-1]
    if ($ElectronNames -contains $name) {
      $rel
      continue
    }
    foreach ($pattern in $ElectronPatterns) {
      if ($rel -match $pattern) {
        $rel
        break
      }
    }
  }
}

function Get-ProcessesUnder([string]$Dir) {
  if (-not $Dir) { return }
  $prefix = $Dir.TrimEnd('\') + '\'
  Get-CimInstance -ClassName Win32_Process | Where-Object {
    $_.ExecutablePath -and $_.ExecutablePath.StartsWith($prefix, [System.StringComparison]::OrdinalIgnoreCase)
  }
}

function Format-Processes($Processes) {
  $list = @($Processes)
  if ($list.Count -eq 0) { return 'none' }
  return (($list | ForEach-Object { "$($_.Name) ($($_.ProcessId))" }) -join ', ')
}

function Get-UiLogLines {
  if (Test-Path -LiteralPath $UiLog -PathType Leaf) { Get-Content -LiteralPath $UiLog }
}

# --- running things -----------------------------------------------------------

# ShellExecute, as Explorer starts an installer: the process inherits none of
# this step's output handles, so one that outlives the script cannot hold the
# step open, and the Process object keeps the handle its ExitCode needs.
function Start-Detached {
  param([string]$FilePath, [string[]]$Arguments = @())
  $info = [System.Diagnostics.ProcessStartInfo]::new($FilePath)
  foreach ($argument in $Arguments) { $info.ArgumentList.Add($argument) }
  $info.UseShellExecute = $true
  $info.WorkingDirectory = $WorkDir
  $process = [System.Diagnostics.Process]::Start($info)
  if ($null -eq $process) { throw "could not start $FilePath" }
  return $process
}

# The process and everything it started.
function Get-ProcessTree([int]$RootId) {
  $all = @(Get-CimInstance -ClassName Win32_Process)
  $ids = [System.Collections.Generic.List[int]]::new()
  $ids.Add($RootId)
  for ($i = 0; $i -lt $ids.Count; $i++) {
    foreach ($candidate in $all) {
      if ([int]$candidate.ParentProcessId -eq $ids[$i] -and -not $ids.Contains([int]$candidate.ProcessId)) {
        $ids.Add([int]$candidate.ProcessId)
      }
    }
  }
  $all | Where-Object { $ids.Contains([int]$_.ProcessId) }
}

# A silent NSIS run that never ends is nearly always a MessageBox without /SD
# (install.nsh's uninstallFailed is one). Its text is the diagnosis, so print
# the windows of the hung process tree.
function Write-ProcessTree([int]$RootId) {
  try {
    if (-not ('PangeaUpgradeTest.Windows' -as [type])) {
      Add-Type -TypeDefinition @'
using System;
using System.Collections.Generic;
using System.Runtime.InteropServices;
using System.Text;

namespace PangeaUpgradeTest
{
    public static class Windows
    {
        private delegate bool EnumProc(IntPtr hwnd, IntPtr lparam);

        [DllImport("user32.dll")]
        private static extern bool EnumWindows(EnumProc callback, IntPtr lparam);

        [DllImport("user32.dll")]
        private static extern bool EnumChildWindows(IntPtr parent, EnumProc callback, IntPtr lparam);

        [DllImport("user32.dll")]
        private static extern uint GetWindowThreadProcessId(IntPtr hwnd, out uint processId);

        [DllImport("user32.dll")]
        private static extern bool IsWindowVisible(IntPtr hwnd);

        [DllImport("user32.dll", CharSet = CharSet.Unicode)]
        private static extern int GetClassNameW(IntPtr hwnd, StringBuilder text, int count);

        [DllImport("user32.dll", CharSet = CharSet.Unicode)]
        private static extern IntPtr SendMessageTimeoutW(IntPtr hwnd, uint message, IntPtr wparam, StringBuilder lparam, uint flags, uint timeout, out IntPtr result);

        private static string ClassOf(IntPtr hwnd)
        {
            var text = new StringBuilder(256);
            GetClassNameW(hwnd, text, text.Capacity);
            return text.ToString();
        }

        // WM_GETTEXT, which unlike GetWindowText reads another process's controls.
        private static string TextOf(IntPtr hwnd)
        {
            var text = new StringBuilder(2048);
            IntPtr result;
            SendMessageTimeoutW(hwnd, 0x000D, (IntPtr)text.Capacity, text, 0x0002, 500, out result);
            return text.ToString().Replace("\r", " ").Replace("\n", " ");
        }

        public static List<string> Describe(uint processId)
        {
            var lines = new List<string>();
            EnumWindows((hwnd, unused) =>
            {
                uint owner;
                GetWindowThreadProcessId(hwnd, out owner);
                if (owner != processId || !IsWindowVisible(hwnd))
                {
                    return true;
                }
                lines.Add("window [" + ClassOf(hwnd) + "] \"" + TextOf(hwnd) + "\"");
                EnumChildWindows(hwnd, (child, unusedToo) =>
                {
                    var text = TextOf(child);
                    if (text.Length > 0)
                    {
                        lines.Add("  [" + ClassOf(child) + "] " + text);
                    }
                    return true;
                }, IntPtr.Zero);
                return true;
            }, IntPtr.Zero);
            return lines;
        }
    }
}
'@
    }
    foreach ($process in @(Get-ProcessTree $RootId)) {
      Write-Host "  $($process.Name) ($($process.ProcessId), parent $($process.ParentProcessId)): $($process.CommandLine)"
      foreach ($line in [PangeaUpgradeTest.Windows]::Describe([uint32]$process.ProcessId)) {
        Write-Host "    $line"
      }
    }
  } catch {
    Write-Host "  (could not list the process tree: $($_.Exception.Message))"
  }
}

function Wait-Exit {
  param([System.Diagnostics.Process]$Process, [int]$TimeoutSec, [string]$What)
  # A silent installer says nothing while it runs. Past its first seconds,
  # what it has started is printed whenever that changes: the step it is on
  # (the old uninstaller, PowerShell, sc.exe) and how long each took.
  $watch = [System.Diagnostics.Stopwatch]::StartNew()
  $last = ''
  while (-not $Process.WaitForExit(5000)) {
    if ($watch.Elapsed.TotalSeconds -ge $TimeoutSec) { break }
    if ($watch.Elapsed.TotalSeconds -lt 20) { continue }
    try {
      $children = @(Get-ProcessTree $Process.Id | Where-Object { [int]$_.ProcessId -ne $Process.Id } | ForEach-Object {
          $line = [string]$_.CommandLine
          if (-not $line) { $line = [string]$_.Name }
          $line = $line -replace '\s+', ' '
          if ($line.Length -gt 150) { $line = $line.Substring(0, 150) + '...' }
          $line
        })
      $now = if ($children.Count -gt 0) { $children -join ' | ' } else { '(no child process: unpacking, copying files or waiting)' }
      if ($now -ne $last) {
        Write-Host ("  {0,4:n0} s  {1}" -f $watch.Elapsed.TotalSeconds, $now)
        $last = $now
      }
    } catch {
      Write-Host "  could not list what $What started: $($_.Exception.Message)"
    }
  }
  if ($Process.HasExited) {
    if ($watch.Elapsed.TotalSeconds -ge 20) { Write-Host ("  {0,4:n0} s  done" -f $watch.Elapsed.TotalSeconds) }
    return $Process.ExitCode
  }
  Write-Host "$What (pid $($Process.Id)) is still running after $TimeoutSec s. Its process tree and windows:"
  Write-ProcessTree $Process.Id
  try { $Process.Kill($true) } catch { Write-Host "could not kill it: $($_.Exception.Message)" }
  throw "$What did not exit within $TimeoutSec s (a silent NSIS run that hangs is usually a MessageBox without /SD: see the window texts above)"
}

function Stop-ProcessesUnder([string]$Dir) {
  foreach ($process in @(Get-ProcessesUnder $Dir)) {
    try {
      Stop-Process -Id $process.ProcessId -Force -ErrorAction Stop
    } catch {
      Write-Host "could not stop $($process.Name) ($($process.ProcessId)): $($_.Exception.Message)"
    }
  }
}

# --- measuring ----------------------------------------------------------------

# What an app costs while it sits at sign-in, read the same way for both:
# every process running from the install directory, which is the whole of
# either app (Electron's main, GPU, utility and renderer processes; the
# native app's one) and not the daemon, which runs from %ProgramData% and is
# the same program under both.
#
# Memory is the private working set, the figure Task Manager shows as
# "Memory": pages in RAM that belong to the process alone. Summed over
# processes it counts nothing twice, which the plain working set would.
function Get-FootprintSample([string]$Dir) {
  $ids = @(Get-ProcessesUnder $Dir | ForEach-Object { [int]$_.ProcessId })
  $rows = @(Get-CimInstance -ClassName Win32_PerfRawData_PerfProc_Process | Where-Object { $ids -contains [int]$_.IDProcess })
  $sum = { param($name) [double](($rows | Measure-Object -Property $name -Sum).Sum) }
  [pscustomobject]@{
    at                = [DateTime]::UtcNow.Ticks
    processes         = $rows.Count
    privateWorkingSet = & $sum 'WorkingSetPrivate'
    workingSet        = & $sum 'WorkingSet'
    privateBytes      = & $sum 'PrivateBytes'
    threads           = & $sum 'ThreadCount'
    handles           = & $sum 'HandleCount'
    # Raw: the processes' CPU time so far, in 100 ns.
    cpuTicks          = & $sum 'PercentProcessorTime'
    rows              = $rows
  }
}

function Get-Median([double[]]$Values) {
  $sorted = @($Values | Sort-Object)
  if ($sorted.Count -eq 0) { return 0 }
  $mid = [int][math]::Floor($sorted.Count / 2)
  if ($sorted.Count % 2) { return $sorted[$mid] }
  return ($sorted[$mid - 1] + $sorted[$mid]) / 2
}

function Get-DirectorySize([string]$Dir) {
  $files = @(Get-ChildItem -LiteralPath $Dir -Recurse -File -Force -ErrorAction SilentlyContinue)
  [pscustomobject]@{ files = $files.Count; bytes = [double](($files | Measure-Object -Property Length -Sum).Sum) }
}

if ($MeasureDir -and -not ('PangeaMeasure.Windows' -as [type])) {
  Add-Type -Namespace PangeaMeasure -Name Windows -MemberDefinition @'
    public delegate bool EnumProc(System.IntPtr hwnd, System.IntPtr lParam);
    [DllImport("user32.dll")] public static extern bool EnumWindows(EnumProc callback, System.IntPtr lParam);
    [DllImport("user32.dll")] public static extern bool IsWindowVisible(System.IntPtr hwnd);
    [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(System.IntPtr hwnd, out uint processId);
    [DllImport("user32.dll")] public static extern bool GetWindowRect(System.IntPtr hwnd, out RECT rect);
    [StructLayout(LayoutKind.Sequential)] public struct RECT { public int Left, Top, Right, Bottom; }
    // The first visible top-level window, at least 200 px each way, of a
    // process whose executable is under the directory: its handle, or zero.
    public static System.IntPtr FindWindowUnder(string directory) {
      System.IntPtr found = System.IntPtr.Zero;
      EnumWindows((hwnd, l) => {
        if (!IsWindowVisible(hwnd)) return true;
        RECT r; if (!GetWindowRect(hwnd, out r) || r.Right - r.Left < 200 || r.Bottom - r.Top < 200) return true;
        uint pid; GetWindowThreadProcessId(hwnd, out pid);
        try {
          string path = System.Diagnostics.Process.GetProcessById((int)pid).MainModule.FileName;
          if (path.StartsWith(directory, System.StringComparison.OrdinalIgnoreCase)) { found = hwnd; return false; }
        } catch { }
        return true;
      }, System.IntPtr.Zero);
      return found;
    }
'@
}

# From starting the executable to its window being on screen, in ms.
function Measure-Launch([string]$Dir) {
  Stop-ProcessesUnder $Dir
  $null = Wait-Until { @(Get-ProcessesUnder $Dir).Count -eq 0 } 30
  Start-Sleep -Seconds 3
  $prefix = $Dir.TrimEnd('\') + '\'
  $watch = [System.Diagnostics.Stopwatch]::StartNew()
  $null = Start-Detached (Join-Path $Dir 'PangeaVPN.exe') @()
  while ($watch.Elapsed.TotalSeconds -lt 45) {
    if ([PangeaMeasure.Windows]::FindWindowUnder($prefix) -ne [IntPtr]::Zero) { return [int]$watch.ElapsedMilliseconds }
    Start-Sleep -Milliseconds 20
  }
  return $null
}

function Save-Screenshot([string]$Path) {
  try {
    Add-Type -AssemblyName System.Drawing, System.Windows.Forms
    $bounds = [System.Windows.Forms.SystemInformation]::VirtualScreen
    $bitmap = [System.Drawing.Bitmap]::new($bounds.Width, $bounds.Height)
    $graphics = [System.Drawing.Graphics]::FromImage($bitmap)
    $graphics.CopyFromScreen($bounds.Location, [System.Drawing.Point]::Empty, $bounds.Size)
    $bitmap.Save($Path, [System.Drawing.Imaging.ImageFormat]::Png)
    $graphics.Dispose(); $bitmap.Dispose()
  } catch {
    Write-Host "no screenshot: $($_.Exception.Message)"
  }
}

# Measures the app that is running from $Dir and leaves one running. A
# reading that cannot be taken is left out; nothing here fails the test.
function Measure-Footprint([string]$Label, [string]$Dir, [string]$InstallerPath) {
  if (-not $MeasureDir) { return }
  Write-Step "Measure the $Label app"
  try {
    $null = New-Item -ItemType Directory -Force -Path $MeasureDir
    # Launches first, so the figures after them are of an app that has sat
    # still: the first start after the install, then four more.
    $launches = @()
    for ($i = 0; $i -lt 5; $i++) { $launches += Measure-Launch $Dir }
    Write-Host "window on screen after (ms): $($launches -join ', ')"
    Start-Sleep -Seconds 60
    Save-Screenshot (Join-Path $MeasureDir "windows-$Label.png")
    $samples = @()
    for ($i = 0; $i -lt 13; $i++) {
      if ($i) { Start-Sleep -Seconds 5 }
      $samples += Get-FootprintSample $Dir
    }
    $first = $samples[0]; $last = $samples[-1]
    $elapsedTicks = [double]($last.at - $first.at)
    $byId = @{}
    foreach ($process in @(Get-ProcessesUnder $Dir)) { $byId[[int]$process.ProcessId] = $process }
    $processes = @($last.rows | Sort-Object -Property WorkingSetPrivate -Descending | ForEach-Object {
      $command = [string]$byId[[int]$_.IDProcess].CommandLine
      $kind = if ($command -match '--type=([a-z-]+)') { $Matches[1] } else { 'main' }
      if ($command -match '--utility-sub-type=([A-Za-z0-9_.]+)') { $kind = "$kind ($($Matches[1]))" }
      [pscustomobject]@{ pid = [int]$_.IDProcess; kind = $kind; privateWorkingSet = [double]$_.WorkingSetPrivate; workingSet = [double]$_.WorkingSet; privateBytes = [double]$_.PrivateBytes; threads = [int]$_.ThreadCount }
    })
    $os = Get-CimInstance -ClassName Win32_OperatingSystem
    $cpu = Get-CimInstance -ClassName Win32_Processor | Select-Object -First 1
    $result = [pscustomobject]@{
      label                  = $Label
      machine                = "$($os.Caption) $($os.Version), $($cpu.Name.Trim()), $($cpu.NumberOfLogicalProcessors) logical processors, $([math]::Round($os.TotalVisibleMemorySize / 1MB, 1)) GB"
      installerBytes         = if ($InstallerPath) { (Get-Item -LiteralPath $InstallerPath).Length } else { $null }
      installed              = Get-DirectorySize $Dir
      samples                = $samples.Count
      processes              = [int](Get-Median @($samples | ForEach-Object { $_.processes }))
      privateWorkingSetBytes = Get-Median @($samples | ForEach-Object { $_.privateWorkingSet })
      workingSetBytes        = Get-Median @($samples | ForEach-Object { $_.workingSet })
      privateBytes           = Get-Median @($samples | ForEach-Object { $_.privateBytes })
      threads                = [int](Get-Median @($samples | ForEach-Object { $_.threads }))
      handles                = [int](Get-Median @($samples | ForEach-Object { $_.handles }))
      # Of one core, over the minute of samples.
      idleCpuPercent         = if ($elapsedTicks -gt 0) { [math]::Round(100 * ($last.cpuTicks - $first.cpuTicks) / $elapsedTicks, 3) } else { $null }
      launchMs               = $launches
      perProcess             = $processes
    }
    $result | ConvertTo-Json -Depth 6 | Set-Content -LiteralPath (Join-Path $MeasureDir "windows-$Label.json") -Encoding utf8
    Write-Host ("{0}: {1} process(es), {2:N1} MB private working set, {3:N1} MB working set, {4:N1} MB commit, {5} threads, {6}% of a core idle, {7:N1} MB installed in {8} files" -f `
      $Label, $result.processes, ($result.privateWorkingSetBytes / 1MB), ($result.workingSetBytes / 1MB), ($result.privateBytes / 1MB), $result.threads, $result.idleCpuPercent, ($result.installed.bytes / 1MB), $result.installed.files)
    $processes | ForEach-Object { Write-Host ("  {0,-28} {1,8:N1} MB private working set" -f $_.kind, ($_.privateWorkingSet / 1MB)) }
  } catch {
    Write-Warn "measuring the $Label app failed: $($_.Exception.Message)"
    Write-Host $_.ScriptStackTrace
  }
}

# --- diagnostics --------------------------------------------------------------

function Write-Section([string]$Title, [scriptblock]$Body) {
  Write-Host ''
  Write-Host "--- $Title"
  try {
    & $Body 2>&1 | Out-String -Width 240 | ForEach-Object { Write-Host $_.TrimEnd() }
  } catch {
    Write-Host "(failed: $($_.Exception.Message))"
  }
}

function Write-Tail([string]$Path, [int]$Lines) {
  if (Test-Path -LiteralPath $Path -PathType Leaf) {
    Get-Content -LiteralPath $Path -Tail $Lines
  } else {
    "<no $Path>"
  }
}

function Write-Diagnostics {
  $dir = if ($script:InstallDir) { $script:InstallDir } else { $ExpectedInstallDir }
  Write-Host '::group::Diagnostics: the state of the machine'
  Write-Section "sc.exe queryex / qc / sdshow $ServiceName" {
    & sc.exe queryex $ServiceName
    & sc.exe qc $ServiceName
    & sc.exe sdshow $ServiceName
  }
  Write-Section 'registry' {
    foreach ($view in 'Registry64', 'Registry32') {
      "HKLM\$InstallKey ($view): $(Format-RegistryValues (Get-RegistryValues $InstallKey 'LocalMachine' $view))"
      "HKLM\$UninstallKey ($view): $(Format-RegistryValues (Get-RegistryValues $UninstallKey 'LocalMachine' $view))"
    }
    "HKCU\${InstallKey}: $(Format-RegistryValues (Get-RegistryValues $InstallKey 'CurrentUser'))"
    "HKCU\${UninstallKey}: $(Format-RegistryValues (Get-RegistryValues $UninstallKey 'CurrentUser'))"
    "HKLM\${AumiKey}: $(Format-RegistryValues (Get-RegistryValues $AumiKey))"
    "HKLM\SYSTEM\CurrentControlSet\Services\${ServiceName}: $(Format-RegistryValues (Get-RegistryValues "SYSTEM\CurrentControlSet\Services\$ServiceName"))"
    "Apps & features entries: $(Format-Entries @(Get-UninstallEntries))"
  }
  Write-Section "files in $dir" {
    if (Test-Path -LiteralPath $dir) {
      # The native app has some 400 DLLs and 100 language folders at the top.
      $top = @(Get-ChildItem -LiteralPath $dir -Force)
      $folders = @($top | Where-Object { $_.PSIsContainer })
      $libraries = @($top | Where-Object { -not $_.PSIsContainer -and $_.Extension -ieq '.dll' })
      "$($folders.Count) folders: $(($folders | ForEach-Object { $_.Name }) -join ' ')"
      "$($libraries.Count) .dll files, and:"
      ($top | Where-Object { -not $_.PSIsContainer -and $_.Extension -ine '.dll' } | Format-Table -AutoSize Length, LastWriteTime, Name | Out-String -Width 240).TrimEnd()
      $files = @(Get-RelativeFiles $dir)
      "$($files.Count) files in all. Below resources\ (first 80):"
      $files | Where-Object { $_ -like 'resources/*' } | Select-Object -First 80
      $electron = @(Get-ElectronFiles $dir)
      "Electron, Chromium or Node files: $($electron.Count)"
      $electron | Select-Object -First 80
    } else {
      "<no $dir>"
    }
  }
  Write-Section "files in $StateDir" {
    if (Test-Path -LiteralPath $StateDir) {
      (Get-ChildItem -LiteralPath $StateDir -Recurse -Force | Select-Object -First 80 | Format-Table -AutoSize Mode, Length, LastWriteTime, FullName | Out-String -Width 240).TrimEnd()
    } else {
      "<no $StateDir>"
    }
  }
  Write-Section 'shortcuts and markers' {
    foreach ($link in $StartMenuLink, $DesktopLink) {
      if (Test-Path -LiteralPath $link) { "$link -> $(Get-ShortcutTarget $link)" } else { "<no $link>" }
    }
    foreach ($marker in $Markers) {
      if (Test-Path -LiteralPath $marker) { "$marker is there" } else { "<no $marker>" }
    }
  }
  Write-Section 'processes of PangeaVPN and of NSIS' {
    Get-CimInstance -ClassName Win32_Process |
      Where-Object {
        $_.Name -match '^(PangeaVPN|PangeaDaemon|Uninstall PangeaVPN|old-uninstaller|Au_|Un_)' -or
        ($_.ExecutablePath -and ($_.ExecutablePath -like "$dir\*" -or $_.ExecutablePath -like "$StateDir\*"))
      } |
      ForEach-Object { "$($_.Name) ($($_.ProcessId), parent $($_.ParentProcessId)): $($_.CommandLine)" }
  }
  Write-Section "$UiLog (last 150 lines)" { Write-Tail $UiLog 150 }
  Write-Section 'daemon.log (last 80 lines)' { Write-Tail (Join-Path $StateDir 'logs\daemon.log') 80 }
  Write-Section 'daemon-crash.log (last 40 lines)' { Write-Tail (Join-Path $StateDir 'logs\daemon-crash.log') 40 }
  Write-Section 'event log since the test began (Application errors, Service Control Manager)' {
    Get-WinEvent -FilterHashtable @{ LogName = 'Application'; Level = 1, 2; StartTime = $script:Started } -MaxEvents 200 -ErrorAction SilentlyContinue |
      Where-Object { $_.Message -match 'Pangea' } |
      Select-Object -First 8 |
      ForEach-Object { "$($_.TimeCreated.ToString('o')) [$($_.ProviderName) $($_.Id)] $($_.Message)" }
    Get-WinEvent -FilterHashtable @{ LogName = 'System'; ProviderName = 'Service Control Manager'; StartTime = $script:Started } -MaxEvents 200 -ErrorAction SilentlyContinue |
      Where-Object { $_.Message -match 'Pangea' } |
      Select-Object -First 12 |
      ForEach-Object { "$($_.TimeCreated.ToString('o')) [SCM $($_.Id)] $($_.Message)" }
  }
  Write-Host '::endgroup::'
}

# --- the phases ---------------------------------------------------------------

function Invoke-Preflight {
  Write-Step 'Preflight'
  if (-not $IsWindows) { throw 'this test runs on Windows' }
  if ($env:GITHUB_ACTIONS -ne 'true' -and -not $AllowNonCi) {
    throw 'this test installs and removes PangeaVPN and its service. It is meant for a GitHub runner; pass -AllowNonCi on another throwaway machine'
  }

  # Before anything is touched: never run over somebody's install.
  $existing = @()
  if ((Get-DaemonService).Exists) { $existing += "the $ServiceName service" }
  foreach ($view in 'Registry64', 'Registry32') {
    if ($null -ne (Get-RegistryValues $InstallKey 'LocalMachine' $view)) { $existing += "HKLM\$InstallKey ($view)" }
  }
  if ($null -ne (Get-RegistryValues $InstallKey 'CurrentUser')) { $existing += "HKCU\$InstallKey" }
  foreach ($entry in @(Get-UninstallEntries)) { $existing += "the Apps & features entry '$($entry.DisplayName)'" }
  foreach ($dir in @((Join-Path $env:ProgramFiles 'PangeaVPN'), (Join-Path $ProgramFilesX86 'PangeaVPN')) | Select-Object -Unique) {
    if (Test-Path -LiteralPath $dir) { $existing += $dir }
  }
  if ($existing.Count -gt 0) {
    throw "PangeaVPN is already on this machine ($($existing -join '; ')). This test installs and removes it: run it on a clean, throwaway machine only"
  }

  $identity = [System.Security.Principal.WindowsIdentity]::GetCurrent()
  $elevated = [System.Security.Principal.WindowsPrincipal]::new($identity).IsInRole([System.Security.Principal.WindowsBuiltInRole]::Administrator)
  if (-not $elevated) { throw 'the installer is per-machine and registers a service: run this elevated' }

  $found = @(Resolve-Path -Path $Installer -ErrorAction SilentlyContinue)
  if ($found.Count -ne 1) { throw "-Installer $Installer matches $($found.Count) files; it must match one" }
  $script:Installer = $found[0].ProviderPath
  if ($StagedDir) {
    $script:StagedDir = [System.IO.Path]::GetFullPath($StagedDir)
    if (-not (Test-Path -LiteralPath $script:StagedDir -PathType Container)) { throw "-StagedDir $StagedDir is not a directory" }
  }
  if (-not $Version) {
    $script:Version = [string](Get-Content -LiteralPath (Join-Path $RepoRoot 'apps\desktop\package.json') -Raw | ConvertFrom-Json).version
  }
  if (-not $WorkDir) {
    $temp = if ($env:RUNNER_TEMP) { $env:RUNNER_TEMP } else { [System.IO.Path]::GetTempPath() }
    $script:WorkDir = Join-Path $temp 'pangeavpn-upgrade-test'
  }
  $script:WorkDir = [System.IO.Path]::GetFullPath($script:WorkDir)
  New-Item -ItemType Directory -Force -Path $script:WorkDir | Out-Null

  Write-Host "native installer:  $script:Installer"
  Write-Host "expected version:  $script:Version"
  Write-Host "Electron baseline: $BaselineVersion ($Arch)"
  Write-Host "install directory: $ExpectedInstallDir"
  Write-Host "work directory:    $script:WorkDir"
  Write-Host "Windows $([Environment]::OSVersion.Version), PowerShell $($PSVersionTable.PSVersion), user $($identity.Name)"

  # VIAddVersionKey ProductVersion "${VERSION}" (pangeavpn.nsi).
  $stamped = ([string](Get-Item -LiteralPath $script:Installer).VersionInfo.ProductVersion).Trim()
  Assert-That ($stamped -eq $script:Version) "the installer is version $script:Version" "'$stamped'"
  Complete-Phase 'Preflight'
  $script:PreflightPassed = $true
}

function Get-Baseline {
  Write-Step "Download the Electron $BaselineVersion installer"
  $asset = "PangeaVPN-Setup-$BaselineVersion-$Arch.exe"
  $dir = Join-Path $WorkDir 'baseline'
  New-Item -ItemType Directory -Force -Path $dir | Out-Null
  $file = Join-Path $dir $asset
  Remove-Item -LiteralPath $file -Force -ErrorAction SilentlyContinue

  if (Get-Command gh -ErrorAction SilentlyContinue) {
    & gh release download "v$BaselineVersion" --repo $Repo --pattern $asset --dir $dir --clobber 2>&1 | Out-Host
    if ($LASTEXITCODE -ne 0) { Write-Host "gh release download exited with $LASTEXITCODE; trying the release URL" }
  }
  if (-not (Test-Path -LiteralPath $file -PathType Leaf)) {
    $url = "https://github.com/$Repo/releases/download/v$BaselineVersion/$asset"
    Write-Host "downloading $url"
    Invoke-WebRequest -Uri $url -OutFile $file -MaximumRetryCount 3 -RetryIntervalSec 5 -TimeoutSec 120
  }

  $actual = Get-Sha256 $file
  if ($actual -ne $BaselineSha256[$Arch]) {
    throw "$asset has SHA-256 '$actual', not the pinned $($BaselineSha256[$Arch]): not running it"
  }
  Unblock-File -LiteralPath $file
  Write-Host "$asset ($((Get-Item -LiteralPath $file).Length) bytes), SHA-256 as pinned"
  $script:Baseline = $file
}

function Install-Baseline {
  Write-Step "Install Electron $BaselineVersion silently"
  Write-Host "`"$script:Baseline`" /S"
  $code = Wait-Exit (Start-Detached $script:Baseline @('/S')) $Timeout.BaselineInstall "the Electron $BaselineVersion installer"
  Assert-That ($code -eq 0) 'the Electron installer exits with 0' "$code"

  $install = Get-RegistryValues $InstallKey
  $location = if ($null -ne $install) { [string]$install['InstallLocation'] } else { '' }
  Assert-That ($location -ieq $ExpectedInstallDir) "HKLM\$InstallKey InstallLocation is $ExpectedInstallDir" "'$location'"
  $script:InstallDir = if ($location) { $location } else { $ExpectedInstallDir }
  $dir = $script:InstallDir

  foreach ($rel in 'PangeaVPN.exe', 'Uninstall PangeaVPN.exe', 'resources\app.asar', 'resources\daemon\PangeaDaemon.exe') {
    Assert-That (Test-Path -LiteralPath (Join-Path $dir $rel) -PathType Leaf) "$dir\$rel is installed"
  }
  # The scan the upgrade is judged by must see this install for what it is.
  $electron = @(Get-ElectronFiles $dir)
  Assert-That ($electron.Count -ge 5) 'it is an Electron install: the scan for Electron files finds its runtime' "$($electron.Count) files"

  $entries = @(Get-UninstallEntries)
  Assert-That ($entries.Count -eq 1) 'one PangeaVPN entry in Apps & features' (Format-Entries $entries)
  $uninstall = Get-RegistryValues $UninstallKey
  Assert-That ($null -ne $uninstall) "HKLM\$UninstallKey exists"
  if ($null -ne $uninstall) {
    Assert-That ([string]$uninstall['DisplayVersion'] -eq $BaselineVersion) "its DisplayVersion is $BaselineVersion" "'$($uninstall['DisplayVersion'])'"
    Assert-That ([string]$uninstall['UninstallString'] -ieq "`"$dir\Uninstall PangeaVPN.exe`" /allusers") 'its UninstallString is the uninstaller with /allusers' "$($uninstall['UninstallString'])"
  }

  $service = Get-DaemonService
  Assert-That $service.Exists "the $ServiceName service exists" $service.Text
  Assert-That ($service.ImagePath -ieq $ExpectedImagePath) "the service runs $ExpectedImagePath" $service.ImagePath
  if (-not (Wait-Until { (Get-DaemonService).State -eq $ServiceRunning } 60)) {
    Write-Warn "the Electron $BaselineVersion daemon service is not running (state $((Get-DaemonService).State)); the upgrade replaces a stopped service"
  }

  foreach ($link in $StartMenuLink, $DesktopLink) {
    Assert-That (Test-Path -LiteralPath $link -PathType Leaf) "$link exists"
  }

  $script:ElectronHashes = @{
    App         = Get-Sha256 (Join-Path $dir 'PangeaVPN.exe')
    Uninstaller = Get-Sha256 (Join-Path $dir 'Uninstall PangeaVPN.exe')
    Daemon      = Get-Sha256 $DaemonPath
  }
  Write-Host "Electron PangeaVPN.exe $($script:ElectronHashes.App)"
  Write-Host "Electron daemon        $($script:ElectronHashes.Daemon)"
  Complete-Phase "The Electron $BaselineVersion install"

  # User data the upgrade and the uninstall must leave alone.
  $script:MarkerText = "pangeavpn upgrade test $([guid]::NewGuid())"
  foreach ($marker in $Markers) {
    New-Item -ItemType Directory -Force -Path (Split-Path -Parent $marker) | Out-Null
    Set-Content -LiteralPath $marker -Value $script:MarkerText -NoNewline
  }
  Write-Host "wrote $($Markers.Count) marker files"
}

# A user's app is running when they upgrade. Whether Electron starts on this
# machine is not what is tested, so that part only warns.
function Start-ElectronApp {
  if ($NoRunningApp) { return }
  Write-Step 'Start the Electron app, for the upgrade to close'
  $dir = $script:InstallDir
  try {
    $null = Start-Detached (Join-Path $dir 'PangeaVPN.exe')
  } catch {
    Write-Warn "the Electron app did not start ($($_.Exception.Message)); the upgrade has no running app to close"
    return
  }
  $null = Wait-Until { @(Get-ProcessesUnder $dir).Count -gt 0 } 30
  Start-Sleep -Seconds 10
  $running = @(Get-ProcessesUnder $dir)
  $script:ElectronProcessIds = @($running | ForEach-Object { [int]$_.ProcessId })
  if ($running.Count -eq 0) {
    Write-Warn 'the Electron app did not stay up; the upgrade has no running app to close'
  } else {
    Write-Host "running from ${dir}: $(Format-Processes $running)"
  }
  Measure-Footprint 'electron' $dir $script:Baseline
  $script:ElectronProcessIds = @(Get-ProcessesUnder $dir | ForEach-Object { [int]$_.ProcessId })
}

function Assert-Markers([string]$After) {
  foreach ($marker in $Markers) {
    $text = if (Test-Path -LiteralPath $marker -PathType Leaf) { Get-Content -LiteralPath $marker -Raw } else { $null }
    Assert-That ($text -eq $script:MarkerText) "$marker is untouched by $After" $(if ($null -eq $text) { 'missing' } else { 'changed' })
  }
}

# The installed files against the staged layout the installer was built from.
function Assert-MatchesStaged([string]$Dir) {
  $installerOnly = @('uninstallerIcon.ico', 'Uninstall PangeaVPN.exe') # File /oname and WriteUninstaller (install.nsh)
  $staged = @(Get-RelativeFiles $StagedDir)
  $installed = @(Get-RelativeFiles $Dir)
  $missing = @($staged | Where-Object { $installed -notcontains $_ })
  $extra = @($installed | Where-Object { $staged -notcontains $_ -and $installerOnly -notcontains $_ })
  $changed = @($staged | Where-Object { $installed -contains $_ } | Where-Object {
      (Get-Sha256 (Join-Path $StagedDir $_)) -ne (Get-Sha256 (Join-Path $Dir $_))
    })
  Assert-That ($staged.Count -gt 0 -and $missing.Count -eq 0) "all $($staged.Count) staged files are installed" "missing $($missing.Count): $(($missing | Select-Object -First 20) -join ', ')"
  Assert-That ($extra.Count -eq 0) 'nothing is installed that the installer does not hold' "$($extra.Count) extra: $(($extra | Select-Object -First 20) -join ', ')"
  Assert-That ($changed.Count -eq 0) 'every installed file is the staged file, byte for byte' "$($changed.Count) differ: $(($changed | Select-Object -First 20) -join ', ')"
}

function Install-Native {
  $dir = $script:InstallDir
  Write-Step "Install $(Split-Path -Leaf $Installer) silently over it"
  Write-Host "`"$Installer`" /S"
  $code = Wait-Exit (Start-Detached $Installer @('/S')) $Timeout.Upgrade 'the native installer'
  Assert-That ($code -eq 0) 'the native installer exits with 0' "$code (2: its script aborted, as when the Electron uninstaller fails or the app cannot be closed; 1: cancelled)"

  Write-Host 'The app that was running:'
  $running = @(Get-ProcessesUnder $dir)
  Assert-That ($running.Count -eq 0) "no process runs from $dir (it closed $($script:ElectronProcessIds.Count) of the Electron app's and started none)" (Format-Processes $running)

  Write-Host 'The installed files:'
  $electron = @(Get-ElectronFiles $dir)
  Assert-That ($electron.Count -eq 0) 'no Electron, Chromium or Node file is left' "$($electron.Count): $(($electron | Select-Object -First 25) -join ', ')"
  foreach ($rel in 'PangeaVPN.exe', 'PangeaVPN.dll', 'pangeacore.dll', 'coreclr.dll', 'resources\daemon\PangeaDaemon.exe', 'Uninstall PangeaVPN.exe', 'uninstallerIcon.ico') {
    Assert-That (Test-Path -LiteralPath (Join-Path $dir $rel) -PathType Leaf) "$rel is installed"
  }
  $exe = Join-Path $dir 'PangeaVPN.exe'
  if (Test-Path -LiteralPath $exe -PathType Leaf) {
    $info = (Get-Item -LiteralPath $exe).VersionInfo
    Write-Host "PangeaVPN.exe: ProductVersion '$($info.ProductVersion)', FileVersion '$($info.FileVersion)', OriginalFilename '$($info.OriginalFilename)'"
    Assert-That (([string]$info.ProductVersion).Trim() -eq $Version) "PangeaVPN.exe has ProductVersion $Version (apps/desktop/package.json)" "'$($info.ProductVersion)'"
    Assert-That ((Get-Sha256 $exe) -ne $script:ElectronHashes.App) 'PangeaVPN.exe is no longer the Electron executable'
  }
  Assert-That ((Get-Sha256 (Join-Path $dir 'Uninstall PangeaVPN.exe')) -ne $script:ElectronHashes.Uninstaller) 'the uninstaller is no longer the Electron one'
  if (Get-Command node -ErrorAction SilentlyContinue) {
    # Required files, PE architectures and the same Electron lists, from their source.
    & node (Join-Path $RepoRoot 'scripts\verify-windows-package.mjs') --arch $Arch $dir 2>&1 | Out-Host
    Assert-That ($LASTEXITCODE -eq 0) 'scripts/verify-windows-package.mjs accepts the install directory' "exit code $LASTEXITCODE"
  } else {
    Write-Host '  skip  scripts/verify-windows-package.mjs: node is not on PATH'
  }
  if ($StagedDir) {
    Assert-MatchesStaged $dir
  }

  Write-Host 'The registry:'
  $install = Get-RegistryValues $InstallKey
  Assert-That ($null -ne $install -and [string]$install['InstallLocation'] -ieq $dir) "HKLM\$InstallKey InstallLocation is still $dir" (Format-RegistryValues $install)
  $entries = @(Get-UninstallEntries)
  Assert-That ($entries.Count -eq 1) 'still one PangeaVPN entry in Apps & features, not two' (Format-Entries $entries)
  $uninstall = Get-RegistryValues $UninstallKey
  Assert-That ($null -ne $uninstall) "it is the same key, HKLM\$UninstallKey"
  if ($null -ne $uninstall) {
    $uninstaller = "`"$dir\Uninstall PangeaVPN.exe`""
    Assert-That ([string]$uninstall['DisplayVersion'] -eq $Version) "its DisplayVersion is $Version" "'$($uninstall['DisplayVersion'])'"
    Assert-That ([string]$uninstall['DisplayName'] -eq "PangeaVPN $Version") "its DisplayName is 'PangeaVPN $Version'" "'$($uninstall['DisplayName'])'"
    Assert-That ([string]$uninstall['UninstallString'] -ieq "$uninstaller /allusers") "its UninstallString is $uninstaller /allusers" "$($uninstall['UninstallString'])"
    Assert-That ([string]$uninstall['QuietUninstallString'] -ieq "$uninstaller /allusers /S") "its QuietUninstallString is $uninstaller /allusers /S" "$($uninstall['QuietUninstallString'])"
    Assert-That (Test-File ([string]$uninstall['DisplayIcon'])) 'its DisplayIcon exists' "'$($uninstall['DisplayIcon'])'"
  }
  $aumi = Get-RegistryValues $AumiKey
  Assert-That ($null -ne $aumi -and [string]$aumi['DisplayName'] -eq 'PangeaVPN' -and (Test-File ([string]$aumi['IconUri']))) 'the toast identity names PangeaVPN and an icon that exists' (Format-RegistryValues $aumi)

  Write-Host 'The daemon service:'
  $service = Get-DaemonService
  Assert-That $service.Exists "the $ServiceName service exists" $service.Text
  Assert-That ($service.ImagePath -ieq $ExpectedImagePath) "it runs $ExpectedImagePath" $service.ImagePath
  Assert-That ($service.Start -eq '2' -and $service.Account -ieq 'LocalSystem') 'it starts automatically, as LocalSystem' "Start=$($service.Start), ObjectName=$($service.Account)"
  foreach ($name in 'PangeaDaemon.exe', 'wireguard.dll', 'wintun.dll') {
    $shipped = Get-Sha256 (Join-Path $dir "resources\daemon\$name")
    $copied = Get-Sha256 (Join-Path $StateDir $name)
    Assert-That ($shipped -and $copied -eq $shipped) "$StateDir\$name is the installer's" "'$copied', the installer's is '$shipped'"
  }
  foreach ($file in @(Get-ChildItem -LiteralPath (Join-Path $dir 'resources\bin\win') -File -ErrorAction SilentlyContinue)) {
    Assert-That ((Get-Sha256 (Join-Path $StateDir "bin\win\$($file.Name)")) -eq (Get-Sha256 $file.FullName)) "$StateDir\bin\win\$($file.Name) is the installer's"
  }
  Assert-That ((Get-Sha256 $DaemonPath) -ne $script:ElectronHashes.Daemon) 'the daemon is no longer the Electron release''s'
  # "(A;;RPLOLC;;;BU)": lets the app, unelevated, start and query the service.
  $descriptor = (& sc.exe sdshow $ServiceName 2>&1 | Out-String).Trim()
  $ace = [regex]::Match($descriptor, '\(A;;([A-Z]+);;;BU\)')
  $rights = @([regex]::Matches($ace.Groups[1].Value, '..') | ForEach-Object { $_.Value })
  Assert-That ($ace.Success -and $rights -contains 'RP' -and $rights -contains 'LO' -and $rights -contains 'LC') 'users may start and query it (RP, LO, LC for BU)' $descriptor

  $up = Wait-Until { (Get-DaemonService).State -eq $ServiceRunning } $Timeout.ServiceRunning
  $service = Get-DaemonService
  Assert-That $up "it reaches RUNNING within $($Timeout.ServiceRunning) s" "state $($service.State)"
  if ($up) {
    # Its failure actions restart it after 5 s: a daemon that keeps crashing
    # is RUNNING now and then, under a new process each time.
    Start-Sleep -Seconds 8
    $later = Get-DaemonService
    Assert-That ($later.State -eq $ServiceRunning -and $later.ProcessId -eq $service.ProcessId) 'it is still the same process 8 s later' "state $($later.State), pid $($service.ProcessId) -> $($later.ProcessId)"
    $answers = Wait-Until {
      try { [bool](Invoke-RestMethod -Uri 'http://127.0.0.1:8787/ping' -NoProxy -TimeoutSec 3).ok } catch { $false }
    } 30 1000
    if ($answers) { Write-Host '  ok    it answers http://127.0.0.1:8787/ping' } else { Write-Warn 'the daemon runs but does not answer http://127.0.0.1:8787/ping' }
  }

  Write-Host 'Shortcuts and user data:'
  foreach ($link in $StartMenuLink, $DesktopLink) {
    if (Test-Path -LiteralPath $link -PathType Leaf) {
      $target = Get-ShortcutTarget $link
      Assert-That ($target -ieq $exe -and (Test-File $target)) "$link points at $exe, which exists" "'$target'"
    } else {
      Assert-That $false "$link exists"
    }
  }
  Assert-Markers 'the upgrade'
  Complete-Phase "The upgrade to $Version"
}

function Test-InstalledApp {
  $exe = Join-Path $script:InstallDir 'PangeaVPN.exe'

  # What "Smoke-test the x64 app" does with the staged app, from where the
  # installer put it: .NET and the Windows App SDK start, pangeacore.dll
  # loads, a screen is laid out. --preview needs no daemon and no account.
  Write-Step 'Start the installed app (--preview, --dump-layout)'
  $layout = Join-Path $WorkDir 'installed-layout.json'
  Remove-Item -LiteralPath $layout -Force -ErrorAction SilentlyContinue
  $logged = @(Get-UiLogLines).Count
  $process = Start-Detached $exe @('--preview=state=connected', "--dump-layout=$layout")
  $exited = $process.WaitForExit($Timeout.AppStart * 1000)
  if (-not $exited) {
    Write-Host 'Still running. Its process tree and windows:'
    Write-ProcessTree $process.Id
    try { $process.Kill($true) } catch { Write-Host "could not kill it: $($_.Exception.Message)" }
  }
  @(Get-UiLogLines) | Select-Object -Skip $logged | ForEach-Object { Write-Host "  ui.log: $_" }
  Assert-That $exited "PangeaVPN.exe exits after its layout dump, within $($Timeout.AppStart) s"
  $appExit = if ($exited) { $process.ExitCode } else { 'none' }
  Assert-That (Test-Path -LiteralPath $layout -PathType Leaf) 'it wrote the layout of its window' "exit code $appExit, no $layout"
  if (Test-Path -LiteralPath $layout -PathType Leaf) {
    $boxes = @(Get-Content -LiteralPath $layout -Raw | ConvertFrom-Json)
    Assert-That ($boxes.Count -ge 1) 'the layout has elements' "$($boxes.Count)"
    Write-Host "the installed app started, loaded pangeacore.dll and laid out $($boxes.Count) elements (exit code $appExit)"
  }
  Complete-Phase 'Starting the installed app'

  # Every host call the shell implements, once. It has not run on a headless
  # runner before, so what it finds is a warning until it is known to hold.
  Write-Step 'Host self-test of the installed app (warnings only)'
  $report = Join-Path $WorkDir 'installed-host-selftest.json'
  Remove-Item -LiteralPath $report -Force -ErrorAction SilentlyContinue
  $logged = @(Get-UiLogLines).Count
  $process = Start-Detached $exe @("--host-selftest=$report")
  if (-not $process.WaitForExit($Timeout.HostSelfTest * 1000)) {
    try { $process.Kill($true) } catch { Write-Host "could not kill it: $($_.Exception.Message)" }
    Write-Warn "the host self-test did not exit within $($Timeout.HostSelfTest) s"
  }
  @(Get-UiLogLines) | Select-Object -Skip $logged | ForEach-Object { Write-Host "  ui.log: $_" }
  if (Test-Path -LiteralPath $report -PathType Leaf) {
    $steps = @(Get-Content -LiteralPath $report -Raw | ConvertFrom-Json)
    $bad = @($steps | Where-Object { -not $_.ok })
    foreach ($step in $bad) { Write-Warn "host self-test: $($step.method) -> $($step.error)" }
    Write-Host "$($steps.Count) host calls, $($bad.Count) failed"
  } else {
    Write-Warn 'the installed app wrote no host self-test report'
  }
  Stop-ProcessesUnder $script:InstallDir
}

# What is on the app's window, read as a screen reader reads it: the
# AutomationIds of the sign-in field and of the recovery screen's button.
function Get-AppScreen([System.Diagnostics.Process]$Process) {
  try {
    Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes
    $Process.Refresh()
    if ($Process.MainWindowHandle -eq [IntPtr]::Zero) { return 'no window' }
    $root = [System.Windows.Automation.AutomationElement]::FromHandle($Process.MainWindowHandle)
    $ids = @($root.FindAll([System.Windows.Automation.TreeScope]::Descendants, [System.Windows.Automation.Condition]::TrueCondition) |
      ForEach-Object { try { $_.Current.AutomationId } catch { '' } })
    if ($ids -contains 'LoginTokenInput') { return 'sign-in' }
    if ($ids -contains 'DaemonRecoveryBtn') { return 'recovery' }
    if ($ids -contains 'ServerConnectBtn' -or $ids -contains 'ServerDisconnectBtn') { return 'main' }
    return "other ($($ids.Count) elements)"
  } catch {
    return "unread ($($_.Exception.Message))"
  }
}

# The daemon answers within a few polls and the loading screen gives way to
# sign-in; the recovery screen takes some 50 s of failed ones.
function Assert-ReachesDaemon([System.Diagnostics.Process]$Process) {
  $null = Wait-Until { $script:screenNow = Get-AppScreen $Process; $script:screenNow -in 'sign-in', 'main', 'recovery' } 90 2000
  $screen = $script:screenNow
  Write-Host "the window shows: $screen"
  if ($screen -like 'unread*' -or $screen -like 'other*' -or $screen -eq 'no window') {
    Write-Warn "could not tell which screen the app shows ($screen)"
  } else {
    Assert-That ($screen -ne 'recovery') "the app reaches the $ServiceName service (it shows sign-in, not service recovery)" $screen
  }
}

# The installed app as a user starts it: no preview and no mock, the real
# main process against the service this installer has just set up. Every
# other start in this test is a preview, which needs neither. It must start
# its main process, open its window, find the daemon (the sign-in screen;
# the recovery screen is what it shows when it cannot) and, started again,
# hand over to the one that is running. It is left running for the second
# install to close.
function Test-RealStart {
  if ($NoRunningApp) { return }
  $dir = $script:InstallDir
  $exe = Join-Path $dir 'PangeaVPN.exe'
  Write-Step 'Start the installed app as a user does (no preview)'
  $logged = @(Get-UiLogLines).Count
  $process = Start-Detached $exe @()
  $new = { @(Get-UiLogLines) | Select-Object -Skip $logged }
  $ready = Wait-Until { @(& $new) -match 'app: window created|did not start|launch failed' } $Timeout.AppStart
  $lines = @(& $new)
  $lines | ForEach-Object { Write-Host "  ui.log: $_" }
  Assert-That $ready "the app opens its window within $($Timeout.AppStart) s"
  Assert-That ([bool]($lines -match 'app: app\.ready .*"started":\s*true')) 'its main process started (app.ready)' 'no such line in ui.log'
  Assert-That (-not ($lines -match 'unhandled|launch failed|did not start|app\.ready failed')) 'ui.log has no failure in it'
  # The window waits up to two seconds for the page's first tree, and the
  # page waits for the main process, which waits for the host: a start that
  # stands still for the whole two seconds has them waiting on each other.
  # The wait logs when it runs out. The time from app.ready is not the sign:
  # it takes in the main process's boot before it asks for the window, which
  # on the Arm runner alone has gone past two seconds (1.5 s of it before
  # createWindow, the wait itself under 1.1 s).
  $stamp = { param($pattern) $line = @($lines -match $pattern)[0]; if ($line) { [datetime]::Parse(($line -split ' ')[0]).ToUniversalTime() } }
  $readyAt = & $stamp 'app: app\.ready '
  $windowAt = & $stamp 'app: window created'
  if ($readyAt -and $windowAt) {
    Write-Host "  the window was built $([int]($windowAt - $readyAt).TotalMilliseconds) ms after app.ready"
  }
  Assert-That (-not ($lines -match 'ui: no first tree within')) 'the window is built without waiting out the first tree' 'its wait ran out'
  $process.Refresh()
  Assert-That (-not $process.HasExited) 'it is still running' "exit code $(if ($process.HasExited) { $process.ExitCode })"

  Assert-ReachesDaemon $process

  # A second start hands over to the first and exits.
  $logged = @(Get-UiLogLines).Count
  $second = Start-Detached $exe @()
  $exited = $second.WaitForExit(30000)
  if (-not $exited) { try { $second.Kill($true) } catch { } }
  @(& $new) | ForEach-Object { Write-Host "  ui.log: $_" }
  Assert-That $exited 'a second start exits within 30 s'
  Assert-That ([bool](@(& $new) -match 'another instance is running; handed off')) 'it handed over to the running app'
  $running = @(Get-ProcessesUnder $dir)
  Assert-That ($running.Count -eq 1) 'one process runs from the install directory' (Format-Processes $running)
  Complete-Phase 'Starting the installed app for real'
  Measure-Footprint 'native' $dir $script:Installer
}

# The start a login makes: with --hidden the app is up in the tray and its
# window stays out of sight, and starting it again, as its shortcut does,
# brings the window up. A window the main process creates and does not show
# is not a main window to Windows, which is what is read here.
function Test-HiddenStart {
  if ($NoRunningApp) { return }
  $dir = $script:InstallDir
  $exe = Join-Path $dir 'PangeaVPN.exe'
  Write-Step 'Start the app as a login starts it (--hidden), then from its shortcut'
  Stop-ProcessesUnder $dir
  $null = Wait-Until { @(Get-ProcessesUnder $dir).Count -eq 0 } 30
  $logged = @(Get-UiLogLines).Count
  $new = { @(Get-UiLogLines) | Select-Object -Skip $logged }
  $process = Start-Detached $exe @('--hidden')
  $ready = Wait-Until { @(& $new) -match 'app: window created|did not start|launch failed' } $Timeout.AppStart
  Assert-That $ready "the app is up within $($Timeout.AppStart) s"
  # Long enough for a window that was going to show to have shown.
  Start-Sleep -Seconds 6
  $process.Refresh()
  Assert-That (-not $process.HasExited) 'it is running' "exit code $(if ($process.HasExited) { $process.ExitCode })"
  Assert-That ($process.MainWindowHandle -eq [IntPtr]::Zero) 'it shows no window' "window $($process.MainWindowHandle) '$($process.MainWindowTitle)'"

  $second = Start-Detached $exe @()
  $exited = $second.WaitForExit(30000)
  if (-not $exited) { try { $second.Kill($true) } catch { } }
  Assert-That $exited 'a start from the shortcut exits within 30 s (it hands over)'
  $shown = Wait-Until { $process.Refresh(); $process.MainWindowHandle -ne [IntPtr]::Zero } 30
  Assert-That $shown 'and the window of the app that was running comes up within 30 s'
  $lines = @(& $new)
  $lines | ForEach-Object { Write-Host "  ui.log: $_" }
  Assert-That (-not ($lines -match 'unhandled|launch failed|did not start|app\.ready failed')) 'ui.log has no failure in it'
  $running = @(Get-ProcessesUnder $dir)
  Assert-That ($running.Count -eq 1) 'one process runs from the install directory' (Format-Processes $running)
  Complete-Phase 'Starting the app hidden'
}

# A service that is not running when the app starts (stopped by hand, or
# left down by something that went wrong) is started by the app, with no
# prompt: the installer lets a user start it. The app must then come up on
# sign-in, not on service recovery. It is left running, as Test-RealStart
# left it.
function Test-StoppedService {
  if ($NoRunningApp) { return }
  $dir = $script:InstallDir
  Write-Step "Start the app with the $ServiceName service stopped"
  Stop-ProcessesUnder $dir
  $null = Wait-Until { @(Get-ProcessesUnder $dir).Count -eq 0 } 30
  $stop = (& sc.exe stop $ServiceName 2>&1 | Out-String).Trim()
  $stopped = Wait-Until { (Get-DaemonService).State -eq 1 } 60
  Assert-That $stopped "the $ServiceName service stops when asked" "state $((Get-DaemonService).State); sc stop said: $($stop -replace '\s+', ' ')"
  $before = (Get-DaemonService).ProcessId

  $logged = @(Get-UiLogLines).Count
  $process = Start-Detached (Join-Path $dir 'PangeaVPN.exe') @()
  $up = Wait-Until { (Get-DaemonService).State -eq $ServiceRunning } $Timeout.ServiceRunning
  $service = Get-DaemonService
  Assert-That $up "the app starts the service: it is RUNNING within $($Timeout.ServiceRunning) s" "state $($service.State)"
  Write-Host "the service's process: $before before, $($service.ProcessId) now"
  Assert-ReachesDaemon $process
  $lines = @(Get-UiLogLines | Select-Object -Skip $logged)
  $lines | ForEach-Object { Write-Host "  ui.log: $_" }
  Assert-That (-not ($lines -match 'unhandled|launch failed|did not start|app\.ready failed')) 'ui.log has no failure in it'
  $process.Refresh()
  Assert-That (-not $process.HasExited) 'the app is still running' "exit code $(if ($process.HasExited) { $process.ExitCode })"
  Complete-Phase 'Starting the app with the service stopped'
}

# The native app, left running as a user's is: the real app when the service
# is there for it (Test-RealStart may have left it running already, in which
# case this start hands over to it), which is one process where the
# Electron app was several.
function Start-NativeApp([string]$For) {
  $dir = $script:InstallDir
  $null = Start-Detached (Join-Path $dir 'PangeaVPN.exe') @()
  $null = Wait-Until { @(Get-ProcessesUnder $dir).Count -gt 0 } 30
  Start-Sleep -Seconds 5
  $running = @(Get-ProcessesUnder $dir)
  Write-Host "running from ${dir}: $(Format-Processes $running)"
  Assert-That ($running.Count -ge 1) "the native app is running, for $For to close"
  return $running.Count
}

# An update, or a second run of the installer, installs over the native app
# while it runs. The installer's check for a running app counted processes
# in a way that missed exactly one, which is what the native app is.
function Update-RunningApp {
  if ($NoRunningApp) { return }
  $dir = $script:InstallDir
  Write-Step "Install $(Split-Path -Leaf $Installer) again, over the running native app"
  $count = Start-NativeApp 'the installer'
  Write-Host "`"$Installer`" /S"
  $code = Wait-Exit (Start-Detached $Installer @('/S')) $Timeout.Upgrade 'the native installer'
  Assert-That ($code -eq 0) 'the native installer exits with 0 over the running app' "$code (2: its script aborted, as when the app cannot be closed)"
  $running = @(Get-ProcessesUnder $dir)
  Assert-That ($running.Count -eq 0) "no process runs from $dir (it closed the app's $count and started none)" (Format-Processes $running)
  if ($StagedDir) {
    Assert-MatchesStaged $dir
  }
  $entries = @(Get-UninstallEntries)
  Assert-That ($entries.Count -eq 1) 'still one PangeaVPN entry in Apps & features' (Format-Entries $entries)
  $up = Wait-Until { (Get-DaemonService).State -eq $ServiceRunning } $Timeout.ServiceRunning
  Assert-That $up "the $ServiceName service is RUNNING again within $($Timeout.ServiceRunning) s" "state $((Get-DaemonService).State)"
  Assert-Markers 'the second install'
  Complete-Phase 'The install over the running native app'
}

function Uninstall-Native {
  $dir = $script:InstallDir
  if (-not $NoRunningApp) {
    Write-Step 'Start the native app, for the uninstall to close'
    $null = Start-NativeApp 'the uninstaller'
  }
  Write-Step 'Uninstall silently'
  $uninstall = Get-RegistryValues $UninstallKey
  $command = if ($null -ne $uninstall) { [string]$uninstall['QuietUninstallString'] } else { '' }
  if ($command -notmatch '^\s*"([^"]+)"\s*(.*)$') { throw "cannot read the uninstaller from QuietUninstallString '$command'" }
  $file = $Matches[1]
  $arguments = @($Matches[2] -split '\s+' | Where-Object { $_ })
  Write-Host $command
  # Without _?= an NSIS uninstaller copies itself to %TEMP%, starts the copy
  # and returns at once, so its exit says little: wait for what it removes.
  $code = Wait-Exit (Start-Detached $file $arguments) $Timeout.Uninstaller 'the uninstaller'
  Assert-That ($code -eq 0) 'the uninstaller exits with 0' "$code"
  $done = Wait-Until {
    -not (Test-Path -LiteralPath $dir) -and
    -not (Get-DaemonService).Exists -and
    $null -eq (Get-RegistryValues $UninstallKey) -and
    $null -eq (Get-RegistryValues $InstallKey)
  } $Timeout.Uninstalled 1000
  if (-not $done) { Write-Host "the uninstall is not complete after $($Timeout.Uninstalled) s:" }

  $left = @(Get-RelativeFiles $dir)
  Assert-That (-not (Test-Path -LiteralPath $dir)) "$dir is gone" "$($left.Count) files left: $(($left | Select-Object -First 20) -join ', ')"
  $service = Get-DaemonService
  Assert-That (-not $service.Exists) "the $ServiceName service is gone" ($service.Text -replace '\s+', ' ')
  Assert-That ($null -eq (Get-RegistryValues $UninstallKey)) "HKLM\$UninstallKey is gone"
  Assert-That ($null -eq (Get-RegistryValues $InstallKey)) "HKLM\$InstallKey is gone"
  $entries = @(Get-UninstallEntries)
  Assert-That ($entries.Count -eq 0) 'no PangeaVPN entry is left in Apps & features' (Format-Entries $entries)
  Assert-That ($null -eq (Get-RegistryValues $AumiKey)) "HKLM\$AumiKey is gone"
  foreach ($link in $StartMenuLink, $DesktopLink) {
    Assert-That (-not (Test-Path -LiteralPath $link)) "$link is gone"
  }
  foreach ($rel in 'PangeaDaemon.exe', 'wireguard.dll', 'wintun.dll', 'bin') {
    Assert-That (-not (Test-Path -LiteralPath (Join-Path $StateDir $rel))) "$StateDir\$rel is gone"
  }
  $running = @(@(Get-ProcessesUnder $dir) + @(Get-ProcessesUnder $StateDir))
  Assert-That ($running.Count -eq 0) 'nothing of PangeaVPN is running' (Format-Processes $running)
  # Not --delete-app-data: settings and the daemon's state stay (uninstall.nsh).
  Assert-Markers 'the uninstall'
  Complete-Phase 'The uninstall'
}

# --- main ---------------------------------------------------------------------

$exitCode = 0
try {
  Invoke-Preflight
  Get-Baseline
  Install-Baseline
  Start-ElectronApp
  Install-Native
  Test-InstalledApp
  Test-RealStart
  Test-HiddenStart
  Test-StoppedService
  Update-RunningApp
  Uninstall-Native
  Write-Host ''
  Write-Host "PASS: Electron $BaselineVersion upgraded in place to $Version, started, installed over itself while running and uninstalled ($($script:Warnings.Count) warning(s))"
} catch {
  $exitCode = 1
  Write-Host ''
  Write-Host "::error::windows-upgrade-test: $(Format-Annotation $_.Exception.Message)"
  foreach ($failure in $script:Failures) {
    Write-Host "::error::windows-upgrade-test: $(Format-Annotation $failure)"
  }
  Write-Host $_.ScriptStackTrace
  # A refused run has changed nothing, and the machine is not the test's to describe.
  if ($script:PreflightPassed) {
    try { Write-Diagnostics } catch { Write-Host "diagnostics failed: $($_.Exception.Message)" }
  }
} finally {
  # Nothing this test started may outlive it.
  if ($script:InstallDir) {
    try { Stop-ProcessesUnder $script:InstallDir } catch { Write-Host "cleanup failed: $($_.Exception.Message)" }
  }
}
exit $exitCode
