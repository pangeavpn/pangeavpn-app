#!/bin/sh
# Builds the WinUI app, dumps one preview's layout and compares it with the
# renderer's.   scripts/parity/check.sh <query> <oracle.json> <out-dir> [map]
set -e
query=$1; oracle=$2; out=$3; map=${4:-main}
root=$(cd "$(dirname "$0")/../.." && pwd)
"/c/Program Files/dotnet/dotnet.exe" build "$root/apps/desktop-windows/PangeaVPN" -c Debug -p:Platform=ARM64 -r win-arm64 -o "$out/app" 2>&1 | grep -E " error |rror\(s\)" | head -20
win=$(cygpath -w "$out")
powershell -NoProfile -Command "\$p = Start-Process -FilePath '$win\app\PangeaVPN.exe' -ArgumentList '--preview=$query','--dump-layout=$win\native.json' -PassThru; \$p.WaitForExit(20000) | Out-Null"
node "$root/scripts/parity/compare.mjs" "$oracle" "$out/native.json" "$root/scripts/parity/maps/$map.json"
