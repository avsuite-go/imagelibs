package harfbuzz_test

import (
	"fmt"

	"github.com/avsuite-go/imagelibs/harfbuzz"
)

// metrics gives the glyphs and the distances of a font. A program gets them from its
// font library.
type metrics struct{}

func (metrics) NominalGlyph(char rune) (harfbuzz.GID, bool)          { return harfbuzz.GID(char), true }
func (metrics) VariationGlyph(char, _ rune) (harfbuzz.GID, bool)     { return 0, false }
func (metrics) HorizontalAdvance(harfbuzz.GID) harfbuzz.Position     { return 600 }
func (metrics) VerticalAdvance(harfbuzz.GID) harfbuzz.Position       { return -1000 }
func (metrics) VerticalOrigin(harfbuzz.GID) (x, y harfbuzz.Position) { return 300, 800 }
func (metrics) Extents(harfbuzz.GID) (harfbuzz.GlyphExtents, bool) {
	return harfbuzz.GlyphExtents{}, false
}
func (metrics) ContourPoint(harfbuzz.GID, uint16) (x, y harfbuzz.Position, ok bool) {
	return 0, 0, false
}
func (metrics) Kerning(first, second harfbuzz.GID) harfbuzz.Position {
	if first == 'A' && second == 'V' {
		return -80
	}
	return 0
}

// This example finds the positions of the letters of a word.
func Example() {
	// This font has no tables for the layout. Thus the library uses only the kerning.
	face := harfbuzz.NewFace(func(tag string) []byte { return nil }, 1000, 1000)
	font := harfbuzz.NewFont(face, metrics{}, harfbuzz.Size{XScale: 1000, YScale: 1000, XPPEM: 20, YPPEM: 20})

	buffer := harfbuzz.NewBuffer()
	buffer.AddRunes([]rune("AVA"), 0, -1)
	buffer.GuessSegmentProperties()
	buffer.Shape(font, nil)
	for i, glyph := range buffer.Info {
		fmt.Println(glyph.Glyph, glyph.Cluster, buffer.Pos[i].XAdvance)
	}
	// Output:
	// 65 0 560
	// 86 1 560
	// 65 2 600
}
