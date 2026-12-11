<#
.SYNOPSIS
  What a screen reader meets in the Windows app: for each preview, every
  interactive control in the window's UI Automation tree with its name, the
  unnamed ones first.

.EXAMPLE
  ./scripts/a11y/windows-uia-survey.ps1 -Exe apps\desktop-windows\PangeaVPN\bin\ARM64\Debug\net10.0-windows10.0.19041.0\win-arm64\PangeaVPN.exe `
    -Queries 'state=CONNECTED', 'state=CONNECTED&click=menuBtn,menuSettingsBtn'

  A query is a --preview query (scripts/parity/windows-parity.sh lists them).
  Needs a desktop session: each preview opens a window for a few seconds.
#>
param([Parameter(Mandatory)][string]$Exe, [Parameter(Mandatory)][string[]]$Queries)
Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes
$kinds = 'Button','CheckBox','ComboBox','Edit','Hyperlink','ListItem','MenuItem','RadioButton','TabItem','Slider','SplitButton'
foreach ($q in $Queries) {
  $p = Start-Process -FilePath $Exe -ArgumentList "`"--preview=$q`"" -PassThru
  try {
    $deadline = (Get-Date).AddSeconds(25); $root = $null
    while ((Get-Date) -lt $deadline -and -not $root) { Start-Sleep -Milliseconds 500; $p.Refresh(); if ($p.MainWindowHandle -ne 0) { $root = [System.Windows.Automation.AutomationElement]::FromHandle($p.MainWindowHandle) } }
    if (-not $root) { "== $q : no window"; continue }
    Start-Sleep -Seconds 5
    $all = $root.FindAll([System.Windows.Automation.TreeScope]::Descendants, [System.Windows.Automation.Condition]::TrueCondition)
    $rows = foreach ($e in $all) { $c = $e.Current; $t = $c.ControlType.ProgrammaticName.Replace('ControlType.',''); if ($t -in $kinds) { [pscustomobject]@{ Type = $t; Id = $c.AutomationId; Name = $c.Name } } }
    $unnamed = @($rows | Where-Object { -not $_.Name -or $_.Name.Length -le 1 })
    "== $q : $(@($rows).Count) interactive, $($unnamed.Count) unnamed"
    foreach ($r in $unnamed) { "     UNNAMED {0,-9} id={1} name='{2}'" -f $r.Type, $r.Id, $r.Name }
    foreach ($r in @($rows | Where-Object { $_.Name -and $_.Name.Length -gt 1 })) { "     {0,-9} id={1,-24} '{2}'" -f $r.Type, $r.Id, ($r.Name.Substring(0, [Math]::Min(60, $r.Name.Length))) }
  } finally { if (-not $p.HasExited) { $p.Kill() } }
}
