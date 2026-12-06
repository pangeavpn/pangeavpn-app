# Parity: native screens against the Electron renderer

The native apps must look exactly like the Electron renderer. These tools
measure that instead of eyeballing it.

1. Serve the renderer with its mock bridge (once):
   `node apps/desktop/scripts/preview/serve.mjs --port=5199`.
   Query options pick the scenario (`state=CONNECTED`, `auth=0`,
   `theme=light`, … see the server's startup message). States are upper case.
2. Record the renderer: `node scripts/parity/oracle.mjs "state=CONNECTED" out/ref`
   writes `out/ref.png` (640x440 at 1x, headless Chrome, which is Chromium's
   layout like Electron's) and `out/ref.json`, the box of every visible element.
   `--eval="document.getElementById('menuBtn').click()"` interacts first
   (it runs as an async function body; `--wait=` ms to settle, default 1200).
3. Record the native screen. The WinUI app takes
   `--preview=state=CONNECTED --dump-layout=out/win.json` and writes the box
   of every named element (x:Name, or a Tag string for repeated elements),
   in DIPs from the client origin. `--preview` runs the Go presenter on the
   mock bridge with the query the preview server takes. Where the oracle
   used `--eval` clicks, add `click=` to the query: ids (`menuBtn`), a class
   (`.collapse-toggle`), a class under an id (`logsSection .collapse-toggle`,
   URL-encoded), `id=text` to type into an input, `scroll:<XamlName>` to
   scroll to the end, or `_` to wait; one every 700 ms. The dump waits for
   them (`--dump-delay=<ms>` overrides). `end=<selector>` scrolls that
   element to its end in the oracle (`steps.mjs` turns a query's steps into
   the `--eval`); of the shells, macOS follows `end=.shell`, which is how its
   logs panel, below the fold, is compared.
4. Compare: `node scripts/parity/compare.mjs out/ref.json out/win.json scripts/parity/maps/main.json`
   prints each element off by more than half a pixel. A map pairs a native
   name with a renderer selector (`#id`, `.class`, `.class[n]`, or
   `~div.parent > h1` for the end of an element's path).

   `scripts/parity/check.sh <query> <ref.json> <out-dir> [map]` does steps 3
   and 4 in one go: builds the WinUI app into `<out-dir>/app`, dumps and
   compares. `scripts/parity/pixels.sh <query> <ref.png> <out-dir>` then
   screenshots the app's own window (PrintWindow on its window only, never
   the screen) and writes `<out-dir>/diff.png`: renderer | native | amplified
   difference. Anti-aliasing alone leaves about 4% of pixels off by >15/255.

   `scripts/parity/windows-parity.sh <out-dir> [name=query ...]` runs the
   whole list of previews that way (boxes, then pixels) and writes a
   summary. It needs the display on. `linux-parity.sh` is the same for the
   GTK app, and CI runs it under Xvfb; the macOS app is compared by its
   workflow (`.github/workflows/build-desktop-macos-native.yml`), which
   has the only Macs.

Widths of text blocks differ where CSS stretches a block to its container
and XAML sizes it to its text; positions and heights must match.

What the pixel count cannot show:

- A display that is not at 100%: the WinUI screenshot is scaled down to
  96 DPI and the scaling alone moves several percent of the pixels.
- Linux antialiasing: GTK 4 has no subpixel (LCD) antialiasing, and Chrome
  uses it when fontconfig asks. CI sets both to greyscale. GTK also places
  glyphs between pixels vertically where Chromium snaps the baseline, so
  text there differs by a soft edge even when its box is exact.
- macOS text: `--ink-grid` on the app (with `--ui-preview`) shows a cap H
  in each font at six fractions of a pixel, and `inkgrid.py` reads where
  each is inked, against Blink's rule. Use it before blaming a font size.

Things learned on the main screen, which apply to every screen:

- `rem` is 16px (the root), not the body's 14px.
- Chromium's `line-height: normal` is the font's rounded ascent plus rounded
  descent: Segoe UI 10.56px is 14, 9.28px is 12, 14.72px is 20. Pin each
  TextBlock with `LineHeight` and `LineStackingStrategy="BlockLineHeight"`.
- WinUI's layout rounding snaps every element to device pixels and the error
  accumulates down a column at 125–175% scaling; Chromium keeps fractional
  layout. Turn `UseLayoutRounding` off on flowing columns.
- `border-radius: 999px` must be half the height in XAML (WinUI draws an
  ellipse, CSS clamps).
- An overflowing grid item starts at the track edge in Chromium, not centred.
- CSS `letter-spacing` also follows the last letter; `CharacterSpacing` does
  not. Add the spacing as a right margin where the width matters (columns,
  siblings after the text).
- A flex row is as tall as its tallest item: don't pin a row's height when
  a chip or badge in it can be taller.
- Chromium's `::placeholder` is #757575 in both themes.
- Weight 650 on a family Chromium sees as static faces resolves to Bold.
- A CSS border is laid out; an outline drawn over a frame (SwiftUI's
  `strokeBorder`, an overlay) is not. Add the border's width to the padding.
- `box-shadow` takes no room, and its spread (`0 6px 20px -6px`) insets the
  shape before the blur. SwiftUI's shadow radius is the Gaussian's sigma:
  half the CSS blur.
- libadwaita dims disabled controls with `filter: opacity(0.5)`; the GTK
  sheet resets it so the renderer's own `:disabled` opacity applies once.
- CSS gradients, dot patterns and box-shadows: `Controls/PaintLayer` paints
  them per device pixel (look theme colours up once per repaint, not per
  pixel); `Controls/BoxShadow` sits behind a control. CSS blur radius is a
  Gaussian with sigma = radius / 2.
- Keep a `DispatcherQueueTimer` in a field: a collected timer never fires.
