#!/bin/sh
# Pixel and box parity for the GTK app (apps/desktop-linux): for each
# preview, the renderer's oracle PNG and boxes (oracle.mjs, headless Chrome
# at 640x440) and the GTK window's own pixels (import -window, never the
# root window) and boxes (--dump-layout), then pixeldiff.py and, where a
# map pairs the names, compare.mjs. Run inside an X server (xvfb-run) with
# the preview server up on --port 5199 and CHROME pointing at Chrome.
#
#   scripts/parity/linux-parity.sh <pangeavpn-binary> <out-dir> [name=query ...]
#
# A query may end in click=<step>,<step>: the oracle runs those steps in
# the renderer (--eval), the app runs them itself (it strips click=),
# both 700ms apart; README.md lists the steps. Writes
# <out-dir>/<name>/{oracle,native,diff}.png and .json, the app's log,
# compare.txt, and <out-dir>/summary.md.
set -u
app=$1; out=$2; shift 2
here=$(cd "$(dirname "$0")" && pwd)
[ $# -gt 0 ] || set -- connected=state=CONNECTED disconnected=state=DISCONNECTED signin=auth=0 light=theme=light
settle=${SETTLE_SECONDS:-4}
mkdir -p "$out"
printf '| preview | query | differing pixels | boxes |\n|---|---|---|---|\n' > "$out/summary.md"
status=0

. "$here/lib.sh"

for c in "$@"; do
  name=${c%%=*}; query="${c#*=}&platform=linux"
  dir="$out/$name"; mkdir -p "$dir"
  echo "== $name: $query"

  # click=<steps> becomes the oracle's --eval; the app takes the query
  # whole. A step is an id, a .class, "id .class" (URL-encoded), id=text
  # to type into a field, scroll:<name> (the app's alone) or _ to wait.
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
    node "$here/oracle.mjs" "$base" "$dir/oracle" "--eval=$evaljs" || { echo "oracle failed"; status=1; continue; }
  else
    node "$here/oracle.mjs" "$query" "$dir/oracle" || { echo "oracle failed"; status=1; continue; }
  fi

  "$app" "--ui-preview=$query" "--dump-layout=$dir/native.json" > "$dir/native.log" 2>&1 &
  pid=$!
  id=$(timeout 30 xdotool search --sync --onlyvisible --name '^PangeaVPN$' | head -n1)
  if [ -z "$id" ]; then
    echo "no window"; cat "$dir/native.log"; kill $pid 2>/dev/null; status=1; continue
  fi
  # The oracle reads after 3.5s: fonts, the first status poll and the 1.4s
  # drift; each click adds 0.7s on both sides.
  sleep "$settle"
  [ "$clicks" -gt 0 ] && sleep "$clicks"
  xwininfo -id "$id" | grep -E 'Absolute|Width|Height'
  # ImageMagick 7 may only ship "magick import".
  if command -v import > /dev/null; then import -window "$id" "$dir/native.png"; else magick import -window "$id" "$dir/native.png"; fi
  # The dump is rewritten every 0.5s; let one land after the shot.
  sleep 1
  kill $pid 2>/dev/null; wait $pid 2>/dev/null
  echo "-- app log"; cat "$dir/native.log"
  line=$(python3 "$here/pixeldiff.py" "$dir/oracle.png" "$dir/native.png" "$dir/diff.png" | tail -n1)
  echo "$line"
  boxes="n/a"
  map="$here/maps/$(map_for "$name").json"
  if [ -f "$dir/native.json" ] && [ -f "$dir/oracle.json" ] && [ -f "$map" ]; then
    echo "-- boxes ($(basename "$map"))"
    # The flow view dumps the elements it draws under their selectors too
    # (#id, .class): a map name the dump lacks is looked up by its selector.
    node -e '
      const fs = require("fs");
      const [m, n] = process.argv.slice(1);
      const names = new Set(JSON.parse(fs.readFileSync(n, "utf8")).map((b) => b.name));
      const out = {};
      for (const [k, sel] of Object.entries(JSON.parse(fs.readFileSync(m, "utf8")))) {
        const own = names.has(k.replace(/\[\d+\]$/, "")) || sel.startsWith("~");
        out[own ? k : sel] = sel;
      }
      console.log(JSON.stringify(out, null, 1));
    ' "$map" "$dir/native.json" > "$dir/map.json"
    node "$here/compare.mjs" "$dir/oracle.json" "$dir/native.json" "$dir/map.json" | tee "$dir/compare.txt"
    boxes=$(tail -n1 "$dir/compare.txt")
  fi
  printf '| %s | `%s` | %s | %s |\n' "$name" "$query" "$line" "$boxes" >> "$out/summary.md"
done
exit $status
