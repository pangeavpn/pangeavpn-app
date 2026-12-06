"""inkgrid.py SHOT [APP_LOG]: reads the macOS app's --ink-grid screenshot.

For each font (a row) and each fraction of a pixel its line starts at, the
rows of the cell that the cap H inks, first for bare Text and then for
CSSText. With the app's log, each row is also judged against Blink: the last
inked row is round(offset) + round(ascent) - 1, lower by Blink's 15% for
Helvetica.
"""
import re
import sys
from PIL import Image

OFFSETS = [0, 0.19, 0.31, 0.5, 0.69, 0.81]
CELL_W, CELL_H, ROWS, ORIGIN = 24, 30, 14, (16, 10)

shot = Image.open(sys.argv[1]).convert("L")
scale = shot.size[0] / 640
fonts = {}
if len(sys.argv) > 2:
    pattern = re.compile(r"ink: (\d+) (\S+) ([\d.]+) ascent ([\d.]+) descent ([\d.]+)")
    for line in open(sys.argv[2], encoding="utf-8", errors="replace"):
        m = pattern.search(line)
        if m:
            fonts[int(m.group(1))] = (m.group(2), float(m.group(3)), float(m.group(4)), float(m.group(5)))


def ink(col, row, block):
    """The first and last inked rows of a cell, in px from its top."""
    x0 = (ORIGIN[0] + (block * len(OFFSETS) * 2 + col) * CELL_W) * scale
    y0 = (ORIGIN[1] + row * CELL_H) * scale
    cell = shot.crop((int(x0), int(y0), int(x0 + CELL_W * scale), int(y0 + CELL_H * scale)))
    rows = [y for y in range(cell.size[1]) if max(cell.crop((0, y, cell.size[0], y + 1)).tobytes()) > 110]
    if not rows:
        return None
    return rows[0] / scale, rows[-1] / scale


print("offsets:", " ".join(f"{o:g}" for o in OFFSETS), f"(scale {scale:g})")
index = 0
for block in range(4):
    for row in range(ROWS):
        cells = [ink(col, row, block) for col in range(len(OFFSETS) * 2)]
        if all(c is None for c in cells):
            index += 1
            continue
        show = lambda c: "  --  " if c is None else f"{c[0]:g}-{c[1]:g}".center(6)
        name, verdict = f"#{index}", ""
        if index in fonts:
            face, size, ascent, descent = fonts[index]
            name = f"#{index} {face} {size:g}"
            raised = int((round(ascent) + round(descent)) * 0.15 + 0.5) if face.startswith("Helvetica") else 0
            want = [int(o + 0.5) + round(ascent) + raised - 1 for o in OFFSETS]
            got = [None if c is None else c[1] for c in cells[len(OFFSETS):]]
            off = [f"{o:g}:{g - w:+g}" for o, g, w in zip(OFFSETS, got, want) if g is not None and g != w]
            verdict = "  css as Blink" if not off else "  css off " + " ".join(off)
        print(f"{name:34} text {' '.join(show(c) for c in cells[:len(OFFSETS)])} | css {' '.join(show(c) for c in cells[len(OFFSETS):])}{verdict}")
        index += 1
