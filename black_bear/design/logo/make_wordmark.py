"""Outline 'black_bear' from Manrope (OFL) for the logo lockups.

Run with the bundled Python:
  python make_wordmark.py
Writes wordmark.svg and wordmark-path.txt next to this script.
"""
from pathlib import Path

from fontTools.misc.transform import Transform
from fontTools.pens.svgPathPen import SVGPathPen
from fontTools.pens.transformPen import TransformPen
from fontTools.ttLib import TTFont
from fontTools.varLib.instancer import instantiateVariableFont

HERE = Path(__file__).resolve().parent
FONT = HERE / "fonts" / "Manrope-Variable.ttf"
TEXT = "black_bear"
SIZE = 64
WEIGHT = 600

font = TTFont(FONT)
font = instantiateVariableFont(font, {"wght": WEIGHT}, inplace=False)
cmap = font.getBestCmap()
glyphs = font.getGlyphSet()
hmtx = font["hmtx"]
upem = font["head"].unitsPerEm
scale = SIZE / upem

x = 0.0
parts = []
for ch in TEXT:
    name = cmap.get(ord(ch))
    if name is None:
        continue
    pen = SVGPathPen(glyphs)
    glyphs[name].draw(TransformPen(pen, Transform(scale, 0, 0, -scale, x, 0)))
    d = pen.getCommands()
    if d:
        parts.append(d)
    x += hmtx[name][0] * scale

d = " ".join(parts)
(HERE / "wordmark-path.txt").write_text(d, encoding="utf-8")
(HERE / "wordmark.svg").write_text(
    f'''<svg width="{x:.0f}" height="96" viewBox="0 0 {x:.0f} 96" fill="none" xmlns="http://www.w3.org/2000/svg">
  <title>black_bear wordmark (Manrope {WEIGHT}, outlined)</title>
  <g transform="translate(0 78)">
    <path d="{d}" fill="#111111"/>
  </g>
</svg>
''',
    encoding="utf-8",
)
print(f"wordmark width: {x:.1f}px at {SIZE}px, glyphs: {len(parts)}")

