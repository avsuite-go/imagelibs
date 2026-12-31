package ass

import (
	"strings"
	"unicode"
)

// boxes is an engine that has only the font box.ttf. This font shows a rectangle for
// each character.
type boxes struct{ faces map[FontRequest]*boxFace }

// newBoxes returns the engine.
func newBoxes() Engine { return &boxes{map[FontRequest]*boxFace{}} }

// Select implements [Engine].
func (e *boxes) Select(request FontRequest, char rune) Face {
	if char != 0 || !strings.EqualFold(request.Family, "Box") {
		return nil
	}
	f := e.faces[request]
	if f == nil {
		f = &boxFace{FaceInfo{
			Weight: 700, Bold: true, Italic: true, Ascent: 12800, Descent: 3584, TypographicDescent: -3584,
			Underline: Decoration{-1600, 768}, StrikeOut: Decoration{4800, 960},
		}}
		e.faces[request] = f
	}
	return f
}

// Script implements [Engine].
func (*boxes) Script(char rune) Script {
	if unicode.Is(unicode.Latin, char) {
		return 'L'<<24 | 'a'<<16 | 't'<<8 | 'n'
	}
	return ScriptCommon
}

// Levels implements [Engine]. All characters have the direction from left to right.
func (*boxes) Levels(text []rune, _ Direction, _ bool) ([]uint8, Direction) {
	return make([]uint8, len(text)), LeftToRight
}

// Order implements [Engine].
func (*boxes) Order(text []rune, _ []uint8, _ Direction) []int {
	order := make([]int, len(text))
	for i := range order {
		order[i] = i
	}
	return order
}

// Present implements [Engine].
func (*boxes) Present([]rune, []uint8) {}

// boxFace is the font of the engine boxes.
type boxFace struct{ info FaceInfo }

// boxAdvance is the width of a glyph.
const boxAdvance = 160 * 64

// Info implements [Face].
func (f *boxFace) Info() *FaceInfo { return &f.info }

// Index implements [Face].
func (*boxFace) Index(rune, bool) int { return 0 }

// Glyph implements [Face].
func (*boxFace) Glyph(int, bool, bool) (Glyph, bool) {
	const em = EmSize * 64
	return Glyph{
		Contours: [][]Point{{{X: 1024}, {X: 1024, Y: 10240}, {X: 9216, Y: 10240}, {X: 9216}}}, Clockwise: true,
		Advance: boxAdvance, LinearAdvance: em, Height: em,
	}, true
}

// Shape implements [Face].
func (*boxFace) Shape(run *Run) []PlacedGlyph {
	glyphs := make([]PlacedGlyph, run.End-run.Start)
	for i := range glyphs {
		glyphs[i] = PlacedGlyph{Cluster: run.Start + i, AdvanceX: boxAdvance}
	}
	return glyphs
}
