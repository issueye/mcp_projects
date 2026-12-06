"""Compose horizontal and stacked black_bear lockups from the final symbol
and the outlined Manrope wordmark."""
import re
from pathlib import Path

HERE = Path(__file__).resolve().parent
symbol_svg = (HERE / "blackbear-symbol.svg").read_text(encoding="utf-8")
wordmark = (HERE / "wordmark-path.txt").read_text(encoding="utf-8").strip()

m = re.search(r'<path fill="#111111" fill-rule="evenodd" d="([^"]+)"', symbol_svg)
if not m:
    raise SystemExit("symbol path not found")
symbol_path = m.group(1)

symbol_group = (
    f'<g transform="translate({0} {0}) scale(0.625)">'
    f'<path fill="#111111" fill-rule="evenodd" d="{symbol_path}"/>'
    f'<circle cx="136" cy="152" r="21" fill="#111111"/></g>'
)

horizontal = f'''<svg width="640" height="256" viewBox="0 0 640 256" xmlns="http://www.w3.org/2000/svg">
  <title>black_bear — horizontal lockup</title>
  {symbol_group.format(32).replace('translate(32 32)', 'translate(32 48)')}
  <g transform="translate(224 156)"><path fill="#111111" d="{wordmark}"/></g>
</svg>
'''

stacked = f'''<svg width="512" height="360" viewBox="0 0 512 360" xmlns="http://www.w3.org/2000/svg">
  <title>black_bear — stacked lockup</title>
  {symbol_group.format(176).replace('translate(176 176)', 'translate(176 40)')}
  <g transform="translate(84.7 300)"><path fill="#111111" d="{wordmark}"/></g>
</svg>
'''

(HERE / "blackbear-lockup-horizontal.svg").write_text(horizontal, encoding="utf-8")
(HERE / "blackbear-lockup-stacked.svg").write_text(stacked, encoding="utf-8")
print("wrote lockups")
