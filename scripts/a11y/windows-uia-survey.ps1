<#
.SYNOPSIS
  What a screen reader meets in the Windows app: for each preview, every
  interactive control in the window's UI Automation tree with its control
  type, its name, its state (on/off, pressed, selected, expanded, disabled),
  its value and its description, the unnamed ones first. Exits 1 when an
  interactive control has no name, a text or an image in the control view
  says nothing (an empty status line the cursor would still stop on) or a
  preview shows no window, so it can gate a change.

.EXAMPLE
  ./scripts/a11y/windows-uia-survey.ps1 -Exe apps\desktop-windows\PangeaVPN\bin\ARM64\Debug\net10.0-windows10.0.19041.0\win-arm64\PangeaVPN.exe `
    -Queries 'state=CONNECTED', 'state=CONNECTED&click=menuBtn,menuSettingsBtn'

  A query is a --preview query (scripts/parity/windows-parity.sh lists them).
  Needs a desktop session: each preview opens a window for a few seconds.

.PARAMETER All
  List the rest of what is read too: text, images, groups, panes.

.PARAMETER Raw
  Walk the raw view (everything a peer exists for) instead of the control
  view, which is the one a screen reader moves through. What a view marks
  AccessibilityView="Raw", and what the page's inert covers, is in the raw
  view only.

.PARAMETER MinInteractive
  A preview with fewer interactive controls than this fails too (0): where
  the tree could not be read, nothing is unnamed either.

.PARAMETER PointerClick
  The AutomationId of an element to click with the pointer before the tree
  is read, -PointerClicks times, 0.2s apart: what a preview's click= cannot
  show, since that goes straight to the page. It moves the real pointer and
  clicks where the element says it is, so it is for a runner's desktop, not
  one somebody is working at.

.PARAMETER Wait
  Seconds to let a preview settle before reading it (5). daemon=down shows
  its recovery screen only once enough status polls have failed: -Wait 50.
#>
param(
  [Parameter(Mandatory)][string]$Exe,
  [Parameter(Mandatory)][string[]]$Queries,
  [switch]$All,
  [switch]$Raw,
  [int]$Wait = 5,
  [int]$MinInteractive = 0,
  [string]$PointerClick = '',
  [int]$PointerClicks = 1
)
Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes
$A = [System.Windows.Automation.AutomationElement]
if ($PointerClick) {
  Add-Type -Namespace Survey -Name Pointer -MemberDefinition @'
[DllImport("user32.dll")] public static extern bool SetCursorPos(int x, int y);
[DllImport("user32.dll")] public static extern void mouse_event(uint flags, uint dx, uint dy, uint data, System.UIntPtr extra);
[DllImport("user32.dll")] public static extern bool SetForegroundWindow(System.IntPtr window);
'@
}
$kinds = 'Button','CheckBox','ComboBox','Edit','Hyperlink','ListItem','MenuItem','RadioButton','TabItem','Slider','SplitButton'
$view = if ($Raw) { [System.Windows.Automation.Condition]::TrueCondition } else { [System.Windows.Automation.Automation]::ControlViewCondition }

# The states a control reports through its patterns, as a screen reader says them.
function StateOf($e) {
  $s = @(); $p = $null
  if ($e.TryGetCurrentPattern([System.Windows.Automation.TogglePattern]::Pattern, [ref]$p)) { $s += "toggle:$($p.Current.ToggleState)" }
  if ($e.TryGetCurrentPattern([System.Windows.Automation.SelectionItemPattern]::Pattern, [ref]$p)) { $s += $(if ($p.Current.IsSelected) { 'selected' } else { 'unselected' }) }
  if ($e.TryGetCurrentPattern([System.Windows.Automation.ExpandCollapsePattern]::Pattern, [ref]$p)) { $s += "$($p.Current.ExpandCollapseState)".ToLowerInvariant() }
  if (-not $e.Current.IsEnabled) { $s += 'disabled' }
  $s -join ','
}

# What a combo box or a field holds.
function ValueOf($e) {
  $p = $null
  if ($e.TryGetCurrentPattern([System.Windows.Automation.ValuePattern]::Pattern, [ref]$p)) { "$($p.Current.Value)" } else { '' }
}

$failed = 0
foreach ($q in $Queries) {
  $p = Start-Process -FilePath $Exe -ArgumentList "`"--preview=$q`"" -PassThru
  try {
    $deadline = (Get-Date).AddSeconds(25); $root = $null
    while ((Get-Date) -lt $deadline -and -not $root) { Start-Sleep -Milliseconds 500; $p.Refresh(); if ($p.MainWindowHandle -ne 0) { $root = $A::FromHandle($p.MainWindowHandle) } }
    if (-not $root) { "== $q : no window"; $failed++; continue }
    # A preview's click=a,b,… runs one click every 700ms once the window is up.
    $clicks = if ($q -match '(^|&)click=([^&]*)') { @($Matches[2].Split(',')).Count } else { 0 }
    Start-Sleep -Milliseconds ($Wait * 1000 + [Math]::Max(0, $clicks - 4) * 700)
    if ($PointerClick) {
      $byId = New-Object System.Windows.Automation.PropertyCondition($A::AutomationIdProperty, $PointerClick)
      $aim = $root.FindFirst([System.Windows.Automation.TreeScope]::Descendants, $byId)
      if (-not $aim) { "== $q : no element with the id $PointerClick to click"; $failed++; continue }
      $box = $aim.Current.BoundingRectangle
      $x = [int]($box.X + $box.Width / 2); $y = [int]($box.Y + $box.Height / 2)
      [Survey.Pointer]::SetForegroundWindow($p.MainWindowHandle) | Out-Null
      [Survey.Pointer]::SetCursorPos($x, $y) | Out-Null
      Start-Sleep -Milliseconds 300
      for ($i = 0; $i -lt $PointerClicks; $i++) {
        [Survey.Pointer]::mouse_event(2, 0, 0, 0, [UIntPtr]::Zero)   # left button down
        Start-Sleep -Milliseconds 40
        [Survey.Pointer]::mouse_event(4, 0, 0, 0, [UIntPtr]::Zero)   # and up
        Start-Sleep -Milliseconds 200
      }
      Start-Sleep -Milliseconds 1200
      "     the pointer clicked $PointerClick $PointerClicks time(s) at $x,$y"
    }
    $rows = foreach ($e in $root.FindAll([System.Windows.Automation.TreeScope]::Descendants, $view)) {
      try {
        $c = $e.Current; $t = $c.ControlType.ProgrammaticName.Replace('ControlType.', '')
        [pscustomobject]@{ Type = $t; Id = $c.AutomationId; Name = "$($c.Name)"; State = StateOf $e; Value = ValueOf $e; Help = "$($c.HelpText)"; Interactive = $t -in $kinds }
      } catch [System.Windows.Automation.ElementNotAvailableException] { }
    }
    $interactive = @($rows | Where-Object Interactive)
    $unnamed = @($interactive | Where-Object { $_.Name.Trim().Length -le 1 })
    $failed += $unnamed.Count
    "== $q : $($interactive.Count) interactive, $($unnamed.Count) unnamed"
    if ($interactive.Count -lt $MinInteractive) { "     FEWER than $MinInteractive interactive controls: the tree was not read"; $failed++ }
    foreach ($r in $unnamed) { "     UNNAMED {0,-11} id={1} name='{2}' [{3}]" -f $r.Type, $r.Id, $r.Name, $r.State }
    # A text or an image is there to say something. The raw view holds
    # what is kept from a screen reader, so nothing is asked of it.
    $silent = if ($Raw) { @() } else { @($rows | Where-Object { $_.Type -in 'Text','Image' -and $_.Name.Trim().Length -eq 0 }) }
    $failed += $silent.Count
    foreach ($r in $silent) { "     SILENT  {0,-11} id={1}" -f $r.Type, $r.Id }
    $named = if ($All) { @($rows | Where-Object { $_ -notin $unnamed -and $_ -notin $silent }) } else { @($interactive | Where-Object { $_ -notin $unnamed }) }
    foreach ($r in $named) {
      $name = $r.Name.Substring(0, [Math]::Min(70, $r.Name.Length))
      $value = if ($r.Value) { " value='{0}'" -f $r.Value.Substring(0, [Math]::Min(40, $r.Value.Length)) } else { '' }
      $help = if ($r.Help) { " help='{0}'" -f $r.Help.Substring(0, [Math]::Min(70, $r.Help.Length)) } else { '' }
      "     {0,-11} id={1,-28} '{2}' [{3}]{4}{5}" -f $r.Type, $r.Id, $name, $r.State, $value, $help
    }
  } finally { if (-not $p.HasExited) { $p.Kill() } }
}
if ($failed -gt 0) { "FAILED: $failed interactive controls without a name, texts or images that say nothing, or previews without a window or its controls"; exit 1 }
# Said outright: a caller that reads $LASTEXITCODE finds nothing there
# otherwise, and nothing is not 0.
exit 0
