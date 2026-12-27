#!/bin/sh
# Box and pixel parity for the WinUI app (apps/desktop-windows), on a
# Windows machine with its display on: for each preview, the renderer's
# oracle PNG and boxes (oracle.mjs), the app's boxes (--dump-layout) and its
# own window's pixels (shot.ps1: PrintWindow, never the screen), then
# compare.mjs and pixeldiff.py. Run from Git Bash with the preview server up
# on --port 5199.
#
#   scripts/parity/windows-parity.sh <out-dir> [name=query ...]
#
# A query may end in click=<step>,<step> (steps.mjs lists the steps): the
# oracle runs them in the renderer and the app runs them itself. Builds the
# Go core and the app once, the app into <out-dir>/app, and writes
# <out-dir>/<name>/{ref,native,diff}.png, the boxes, compare.txt, and
# <out-dir>/summary.md.
#
# The screenshot is the client area scaled to 96 DPI. On a display that is
# not at 100%, that scaling alone moves several percent of the pixels: read
# the boxes for the layout and the diff image for what is misplaced.
set -u
out=$1; shift
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
. "$here/lib.sh"
[ $# -gt 0 ] || set -- \
  connected=state=CONNECTED disconnected=state=DISCONNECTED signin=auth=0 light=theme=light \
  'connected-light=state=CONNECTED&theme=light' \
  'inspect=state=CONNECTED&inspect=1' \
  'tailscale-dns=state=CONNECTED&tsdns=1' \
  'menu=state=CONNECTED&click=menuBtn' \
  'settings=state=CONNECTED&click=menuBtn,menuSettingsBtn' \
  'settings-transport=state=CONNECTED&click=menuBtn,menuSettingsBtn,transportPickerBtn' \
  'settings-provisioning=state=CONNECTED&click=menuBtn,menuSettingsBtn,provisioningPickerBtn' \
  'picker=state=CONNECTED&click=serverPickerBtn' \
  'picker-many=state=DISCONNECTED&servers=many&click=serverPickerBtn' \
  'picker-multihop=state=DISCONNECTED&click=multihopBtn,serverPickerBtn' \
  'multihop=state=DISCONNECTED&click=multihopBtn,.region-entry-slot' \
  'update=state=CONNECTED&update=available&click=menuBtn,menuUpdateBtn' \
  'devices=state=CONNECTED&devices=3&click=menuBtn,menuSettingsBtn,menuDevicesBtn' \
  recovery=daemon=down 'signin-browser=auth=0&login=browser' \
  'expired=state=DISCONNECTED&sub=expired' \
  'device-limit=auth=0&login=limit&click=loginTokenInput=ABCD-EFGH-JKMN-PQRS,loginScreenBtn' \
  'diagnostics=state=CONNECTED&click=menuBtn,menuSettingsBtn,settingsSendDiagnosticsBtn' \
  'diagnostics-result=state=CONNECTED&click=menuBtn,menuSettingsBtn,settingsSendDiagnosticsBtn,diagnosticsSendBtn'
mkdir -p "$out"
win=$(cygpath -w "$out")

# The SDK's own architecture: Windows PowerShell is x64 on an ARM64 machine
# and reports the emulated one, and an x64 build of the app does not start
# there.
dotnet="/c/Program Files/dotnet/dotnet.exe"
case "$("$dotnet" --info | sed -n 's/^ *RID: *//p' | tr -d '\r')" in
  win-arm64) platform=ARM64; rid=win-arm64; goarch=arm64 ;;
  *) platform=x64; rid=win-x64; goarch=amd64 ;;
esac
# The Go core the app loads, from this tree: a pangeacore.dll left from an
# earlier build has that build's preview mock, and the previews it does not
# know (devices=, login=limit, update=) come out as other screens.
node "$root/scripts/build-core.mjs" --arch "$goarch" || { echo "the core did not build"; exit 1; }
"$dotnet" build "$root/apps/desktop-windows/PangeaVPN" -c Debug "-p:Platform=$platform" -r "$rid" -o "$win\\app\\" 2>&1 \
  | grep -E " error |rror\(s\)" | head -20
[ -f "$out/app/PangeaVPN.exe" ] || { echo "the app did not build"; exit 1; }
exe="$win\\app\\PangeaVPN.exe"

printf '| preview | query | differing pixels | boxes |\n|---|---|---|---|\n' > "$out/summary.md"
status=0
for c in "$@"; do
  name=${c%%=*}; query=${c#*=}
  # The preview's platform is darwin unless told: settings' Appearance has
  # two more rows there than the Windows app draws.
  case "&$query" in *"&platform="*) ;; *) query="platform=win32&$query" ;; esac
  dir="$out/$name"; mkdir -p "$dir"; wdir=$(cygpath -w "$dir")
  echo "== $name: $query"

  base=$query; evaljs=""; clicks=0
  case "$query" in
    *click=*)
      base=$(printf '%s' "$query" | sed 's/&*click=[^&]*//')
      steps=$(node "$here/steps.mjs" "$query")
      clicks=$(printf '%s\n' "$steps" | head -n1)
      evaljs=$(printf '%s\n' "$steps" | tail -n +2)
      ;;
  esac
  if [ -n "$evaljs" ]; then
    node "$here/oracle.mjs" "$base" "$dir/ref" "--eval=$evaljs" || { echo "oracle failed"; status=1; continue; }
  else
    node "$here/oracle.mjs" "$query" "$dir/ref" || { echo "oracle failed"; status=1; continue; }
  fi

  # Boxes: the app dumps once its clicks have run, and exits.
  rm -f "$dir/native.json"
  powershell -NoProfile -Command "\$p = Start-Process -FilePath '$exe' -ArgumentList '--preview=$query','--dump-layout=$wdir\\native.json' -PassThru; if (-not \$p.WaitForExit(30000)) { Stop-Process -Id \$p.Id -Force; Write-Host 'app did not exit: hung?' }"
  boxes="n/a"
  map="$here/maps/$(map_for "$name").json"
  if [ -f "$dir/native.json" ] && [ -f "$map" ]; then
    case "&$query" in *"&lang=ar"*|*"&lang=fa"*) rtl=--rtl ;; *) rtl= ;; esac
    node "$here/compare.mjs" "$dir/ref.json" "$dir/native.json" "$map" $rtl > "$dir/compare.txt"
    boxes=$(tail -n1 "$dir/compare.txt")
  fi

  # Pixels: the oracle reads 3.5s after load and each click adds 0.7s.
  rm -f "$dir/native.png"
  powershell -NoProfile -Command "\$p = Start-Process -FilePath '$exe' -ArgumentList '--preview=$query' -PassThru; Start-Sleep -Seconds $((4 + clicks)); & '$(cygpath -w "$here/shot.ps1")' -ProcessPathLike '$exe' -Out '$wdir\\native.png' -Client | Out-Null; Stop-Process -Id \$p.Id -Force"
  line="no screenshot"
  if [ -f "$dir/native.png" ]; then
    line=$(python "$here/pixeldiff.py" "$dir/ref.png" "$dir/native.png" "$dir/diff.png" | tail -n1)
  else
    status=1
  fi
  echo "$line; $boxes"
  printf '| %s | `%s` | %s | %s |\n' "$name" "$query" "$line" "$boxes" >> "$out/summary.md"
done
exit $status
