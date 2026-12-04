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
3. Record the native screen. The WinUI app takes
   `--preview=state=connected --dump-layout=out/win.json` and writes the box
   of every named element (x:Name, or a Tag string for repeated elements),
   in DIPs from the client origin.
4. Compare: `node scripts/parity/compare.mjs out/ref.json out/win.json scripts/parity/maps/main.json`
   prints each element off by more than half a pixel. A map pairs a native
   name with a renderer selector (`#id`, `.class`, `.class[n]`).

Widths of text blocks differ where CSS stretches a block to its container
and XAML sizes it to its text; positions and heights must match.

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
