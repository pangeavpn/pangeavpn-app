#!/bin/sh
# Screenshots the WinUI app's own window (PrintWindow, never the screen) for
# one preview and diffs it against the renderer's oracle PNG.
#   scripts/parity/pixels.sh <query> <oracle.png> <out-dir>
# Run check.sh first: it builds <out-dir>/app. Writes <out-dir>/native.png
# and <out-dir>/diff.png (renderer | native | amplified difference).
set -e
query=$1; oracle=$2; out=$3
here=$(cd "$(dirname "$0")" && pwd)
win=$(cygpath -w "$out")
ps=$(cygpath -w "$here/shot.ps1")
powershell -NoProfile -Command "\$p = Start-Process -FilePath '$win\app\PangeaVPN.exe' -ArgumentList '--preview=$query' -PassThru; Start-Sleep -Seconds 4; & '$ps' -ProcessPathLike '$win\app\PangeaVPN.exe' -Out '$win\native.png' -Client; Stop-Process -Id \$p.Id -Force"
python "$here/pixeldiff.py" "$oracle" "$out/native.png" "$out/diff.png"
