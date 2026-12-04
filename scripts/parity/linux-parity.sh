#!/bin/sh
# Pixel parity for the GTK app (apps/desktop-linux): for each preview, the
# renderer's oracle PNG (oracle.mjs, headless Chrome at 640x440) and the
# GTK window's own pixels (import -window, never the root window), then
# pixeldiff.py. Run inside an X server (xvfb-run) with the preview server
# up on --port 5199 and CHROME pointing at Chrome.
#
#   scripts/parity/linux-parity.sh <pangeavpn-binary> <out-dir> [name=query ...]
#
# Writes <out-dir>/<name>/{oracle,native,diff}.png, the oracle's boxes,
# the app's log, and <out-dir>/summary.md.
set -u
app=$1; out=$2; shift 2
here=$(cd "$(dirname "$0")" && pwd)
[ $# -gt 0 ] || set -- connected=state=CONNECTED disconnected=state=DISCONNECTED signin=auth=0 light=theme=light
settle=${SETTLE_SECONDS:-4}
mkdir -p "$out"
printf '| preview | query | differing pixels |\n|---|---|---|\n' > "$out/summary.md"
status=0
for c in "$@"; do
  name=${c%%=*}; query="${c#*=}&platform=linux"
  dir="$out/$name"; mkdir -p "$dir"
  echo "== $name: $query"
  node "$here/oracle.mjs" "$query" "$dir/oracle" || { echo "oracle failed"; status=1; continue; }

  "$app" "--ui-preview=$query" > "$dir/native.log" 2>&1 &
  pid=$!
  id=$(timeout 30 xdotool search --sync --onlyvisible --name '^PangeaVPN$' | head -n1)
  if [ -z "$id" ]; then
    echo "no window"; cat "$dir/native.log"; kill $pid 2>/dev/null; status=1; continue
  fi
  # The oracle reads after 3.5s: fonts, the first status poll and the 1.4s drift.
  sleep "$settle"
  xwininfo -id "$id" | grep -E 'Absolute|Width|Height'
  # ImageMagick 7 may only ship "magick import".
  if command -v import > /dev/null; then import -window "$id" "$dir/native.png"; else magick import -window "$id" "$dir/native.png"; fi
  kill $pid 2>/dev/null; wait $pid 2>/dev/null
  echo "-- app log"; cat "$dir/native.log"
  line=$(python3 "$here/pixeldiff.py" "$dir/oracle.png" "$dir/native.png" "$dir/diff.png" | tail -n1)
  echo "$line"
  printf '| %s | `%s` | %s |\n' "$name" "$query" "$line" >> "$out/summary.md"
done
exit $status
