"""Final one-colour black_bear symbol.

A bear-eared ink tile with a custom geometric lowercase b cut out as a true
negative-space hole (evenodd). The b counter is the same ink as the tile, so
the whole mark uses one paint colour; no masks, no live text.
"""
from pathlib import Path

HERE = Path(__file__).resolve().parent

# Tile silhouette: square bottom, two semicircular ear bumps on the top edge.
tile = (
    "M56 42"
    "A26 26 0 0 1 108 42"
    "L148 42"
    "A26 26 0 0 1 200 42"
    "A32 32 0 0 1 232 74"
    "L232 198"
    "A32 32 0 0 1 200 230"
    "L56 230"
    "A32 32 0 0 1 24 198"
    "L24 74"
    "A32 32 0 0 1 56 42"
    "Z"
)

# Custom b: stem x=76..104, bowl centre (136,152) r=44.
# The right bowl arc runs between the two stem intersections (y=121.80 and 182.20).
b_outer = (
    "M76 86"
    "L104 86"
    "L104 121.8"
    "A44 44 0 1 1 104 182.2"
    "L104 194"
    "L76 194"
    "Z"
)

svg = f'''<svg width="256" height="256" viewBox="0 0 256 256" xmlns="http://www.w3.org/2000/svg">
  <title>black_bear symbol</title>
  <path fill="#111111" fill-rule="evenodd" d="{tile} {b_outer}"/>
  <circle cx="136" cy="152" r="21" fill="#111111"/>
</svg>
'''
(HERE / "blackbear-symbol.svg").write_text(svg, encoding="utf-8")
print(HERE / "blackbear-symbol.svg")



