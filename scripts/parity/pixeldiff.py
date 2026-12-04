"""pixeldiff.py REF WIN OUT: REF and WIN side by side, then a diff (amplified)."""
import sys
from PIL import Image, ImageChops, ImageOps
ref = Image.open(sys.argv[1]).convert("RGB")
win = Image.open(sys.argv[2]).convert("RGB")
if win.size != ref.size:
    print(f"size differs: ref {ref.size} win {win.size}; resizing win")
    win = win.resize(ref.size, Image.LANCZOS)
diff = ImageChops.difference(ref, win)
amp = ImageOps.autocontrast(diff.convert("L"))
w, h = ref.size
out = Image.new("RGB", (w * 3, h), "white")
out.paste(ref, (0, 0)); out.paste(win, (w, 0)); out.paste(amp.convert("RGB"), (w * 2, 0))
out.save(sys.argv[3])
hist = diff.convert("L").histogram()
total = sum(hist); off = sum(hist[16:])
print(f"pixels differing by >15/255: {off} of {total} ({100*off/total:.1f}%)")
