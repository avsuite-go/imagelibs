"""Makes the font box.ttf for the tests.

Usage: python3 box.py OUTPUT_FILE

The font has no characters, thus a text shows the glyph for a missing character, which is a rectangle. The font is
bold and italic, thus the renderer does not change its glyph. The script uses the Python package fontTools.
"""

import sys

from fontTools.fontBuilder import FontBuilder
from fontTools.pens.ttGlyphPen import TTGlyphPen

MISSING = ".notdef"

pen = TTGlyphPen(None)
pen.moveTo((64, 0))
pen.lineTo((64, 640))
pen.lineTo((576, 640))
pen.lineTo((576, 0))
pen.closePath()

font = FontBuilder(1024)
font.font.recalcTimestamp = False
font.updateHead(created=0, modified=0, macStyle=3)
font.setupGlyphOrder([MISSING])
font.setupCharacterMap({})
font.setupGlyf({MISSING: pen.glyph()})
font.setupHorizontalMetrics({MISSING: (640, 64)})
font.setupHorizontalHeader(ascent=800, descent=-224)
font.setupNameTable({"familyName": "Box", "styleName": "Regular", "fullName": "Box", "psName": "Box"})
font.setupOS2(
    usWeightClass=700, fsSelection=0x21, usWinAscent=800, usWinDescent=224, sTypoAscender=800, sTypoDescender=-224,
    yStrikeoutPosition=300, yStrikeoutSize=60,
)
font.setupPost(underlinePosition=-100, underlineThickness=48)
font.save(sys.argv[1])
