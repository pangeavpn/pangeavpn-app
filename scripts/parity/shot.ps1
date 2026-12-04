param(
  [Parameter(Mandatory = $true)][string]$ProcessPathLike,
  [Parameter(Mandatory = $true)][string]$Out,
  [int]$Scale = 1,
  # Crop to the client area and scale it to 96 DPI, for pixel comparison
  # with a 640x440 renderer screenshot.
  [switch]$Client
)
# Renders ONE process's largest visible window with PrintWindow, which draws
# only that window's own content, never whatever else is on screen.
Add-Type -AssemblyName System.Drawing
Add-Type @"
using System;
using System.Runtime.InteropServices;
public static class Win {
  [StructLayout(LayoutKind.Sequential)] public struct RECT { public int L, T, R, B; }
  [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h, out RECT r);
  [DllImport("user32.dll")] public static extern bool SetProcessDPIAware();
  [DllImport("user32.dll")] public static extern bool PrintWindow(IntPtr h, IntPtr hdc, uint flags);
  public delegate bool EnumProc(IntPtr h, IntPtr p);
  [DllImport("user32.dll")] public static extern bool EnumWindows(EnumProc f, IntPtr p);
  [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr h, out uint pid);
  [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr h);
  [StructLayout(LayoutKind.Sequential)] public struct POINT { public int X, Y; }
  [DllImport("user32.dll")] public static extern bool GetClientRect(IntPtr h, out RECT r);
  [DllImport("user32.dll")] public static extern bool ClientToScreen(IntPtr h, ref POINT p);
  [DllImport("user32.dll")] public static extern uint GetDpiForWindow(IntPtr h);
}
"@
[Win]::SetProcessDPIAware() | Out-Null
$ids = @(Get-Process | Where-Object { $_.Path -like $ProcessPathLike } | ForEach-Object { [uint32]$_.Id })
if ($ids.Count -eq 0) { Write-Output "no process matches $ProcessPathLike"; exit 1 }
$script:found = [IntPtr]::Zero
$script:best = 0
[Win]::EnumWindows({ param($h, $p)
    $wpid = 0; [Win]::GetWindowThreadProcessId($h, [ref]$wpid) | Out-Null
    if ($ids -contains $wpid -and [Win]::IsWindowVisible($h)) {
      $r = New-Object Win+RECT; [Win]::GetWindowRect($h, [ref]$r) | Out-Null
      $area = ($r.R - $r.L) * ($r.B - $r.T)
      if ($area -gt $script:best) { $script:best = $area; $script:found = $h }
    }
    return $true }, [IntPtr]::Zero) | Out-Null
if ($script:found -eq [IntPtr]::Zero) { Write-Output "no visible window for $ProcessPathLike"; exit 1 }
$r = New-Object Win+RECT; [Win]::GetWindowRect($script:found, [ref]$r) | Out-Null
$w = $r.R - $r.L; $h = $r.B - $r.T
$bmp = New-Object System.Drawing.Bitmap $w, $h
$g = [System.Drawing.Graphics]::FromImage($bmp)
$hdc = $g.GetHdc()
# PW_RENDERFULLCONTENT (2): includes DirectComposition content (WinUI, Chromium).
[Win]::PrintWindow($script:found, $hdc, 2) | Out-Null
$g.ReleaseHdc($hdc)
if ($Client) {
  $cr = New-Object Win+RECT; [Win]::GetClientRect($script:found, [ref]$cr) | Out-Null
  $pt = New-Object Win+POINT; [Win]::ClientToScreen($script:found, [ref]$pt) | Out-Null
  $cx = $pt.X - $r.L; $cy = $pt.Y - $r.T; $cw = $cr.R; $ch = $cr.B
  $dpi = [Win]::GetDpiForWindow($script:found); $f = $dpi / 96.0
  $small = New-Object System.Drawing.Bitmap ([int][math]::Round($cw / $f)), ([int][math]::Round($ch / $f))
  $g2 = [System.Drawing.Graphics]::FromImage($small)
  $g2.InterpolationMode = [System.Drawing.Drawing2D.InterpolationMode]::HighQualityBicubic
  $g2.DrawImage($bmp, (New-Object System.Drawing.Rectangle 0, 0, $small.Width, $small.Height), (New-Object System.Drawing.Rectangle $cx, $cy, $cw, $ch), [System.Drawing.GraphicsUnit]::Pixel)
} else {
$small = New-Object System.Drawing.Bitmap ([int]($w / $Scale)), ([int]($h / $Scale))
$g2 = [System.Drawing.Graphics]::FromImage($small)
$g2.InterpolationMode = [System.Drawing.Drawing2D.InterpolationMode]::HighQualityBicubic
$g2.DrawImage($bmp, 0, 0, $small.Width, $small.Height)
}
$small.Save($Out, [System.Drawing.Imaging.ImageFormat]::Png)
Write-Output "saved $Out (${w}x${h})"
