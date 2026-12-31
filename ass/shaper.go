// Ported from libass 0.17.5: ass_shaper.c and ass_render.c.
// Copyright (C) 2006 Evgeniy Stepanov <eugeni.stepanov@gmail.com>
// Copyright (C) 2009-2015 Grigori Goronzy <greg@chown.ath.cx>

package ass

import (
	"slices"

	"github.com/avsuite-go/imagelibs/ass/internal/fixed"
)

// Script is a tag of ISO 15924 with four letters, such as Latn. The first letter is
// in the most significant byte.
type Script uint32

// These scripts have a special meaning.
const (
	ScriptCommon    Script = 'Z'<<24 | 'y'<<16 | 'y'<<8 | 'y' // Characters of all scripts, such as digits.
	ScriptInherited Script = 'Z'<<24 | 'i'<<16 | 'n'<<8 | 'h' // Marks.
	ScriptUnknown   Script = 'Z'<<24 | 'z'<<16 | 'z'<<8 | 'z'
)

// String returns the four letters.
func (s Script) String() string {
	return string([]byte{byte(s >> 24), byte(s >> 16), byte(s >> 8), byte(s)})
}

// isNeutral tells if the characters of the script belong to the script of their
// neighbors.
func (s Script) isNeutral() bool { return s == ScriptCommon || s == ScriptInherited }

// scriptLanguages has the most usual language for each script.
var scriptLanguages = map[string]string{
	"Arab": "ar", "Armn": "hy", "Beng": "bn", "Bugi": "bug", "Buhd": "bku", "Cans": "iu", "Cher": "chr", "Copt": "cop",
	"Cyrl": "ru", "Deva": "hi", "Ethi": "am", "Geor": "ka", "Grek": "el", "Gujr": "gu", "Guru": "pa", "Hang": "ko",
	"Hano": "hnn", "Hebr": "he", "Hira": "ja", "Kana": "ja", "Khmr": "km", "Knda": "kn", "Laoo": "lo", "Latn": "en",
	"Mlym": "ml", "Mong": "mn", "Mymr": "my", "Nkoo": "nko", "Orya": "or", "Sinh": "si", "Sylo": "syl", "Syrc": "syr",
	"Tagb": "tbw", "Taml": "ta", "Telu": "te", "Tglg": "tl", "Thaa": "dv", "Thai": "th", "Tibt": "bo", "Ugar": "uga",
	"Xpeo": "peo",
}

// findScripts gives each glyph a script.
func (c *context) findScripts() {
	last := ScriptUnknown
	for i := range c.glyphs {
		g := &c.glyphs[i]
		g.script = c.engine.Script(g.char)
		if !g.script.isNeutral() {
			last = g.script
		} else if last != ScriptUnknown {
			g.script = last
		}
	}
	// The characters before the first script use the script after them.
	last = ScriptUnknown
	for i := range slices.Backward(c.glyphs) {
		g := &c.glyphs[i]
		if !g.script.isNeutral() {
			last = g.script
		} else if last != ScriptUnknown {
			g.script = last
		}
	}
}

// isIgnorable tells if a character is never visible.
func isIgnorable(char rune) bool {
	switch {
	case char == 0xAD, char == 0x34F, char == 0x61C, char == 0xFEFF:
		return true
	case char >= 0x17B4 && char <= 0x17B5, char >= 0x180B && char <= 0x180E,
		char >= 0x200B && char <= 0x200F, char >= 0x202A && char <= 0x202E, char >= 0x2060 && char <= 0x206F,
		char >= 0xFE00 && char <= 0xFE0F, char >= 0xFFF0 && char <= 0xFFF8,
		char >= 0x1D173 && char <= 0x1D17A, char >= 0xE0000 && char <= 0xE0FFF:
		return true
	}
	return false
}

// isJoiner tells if a character controls the shape of its neighbors, also if they
// have a different style.
func isJoiner(char rune) bool {
	const nonJoiner, joiner = 0x200C, 0x200D
	return char == nonJoiner || char == joiner
}

// findRuns finds the font of each glyph, and gives a number to each group of glyphs
// that the engine can arrange together.
func (c *context) findRuns() {
	c.findScripts()
	run := 0
	for i := range c.glyphs {
		g := &c.glyphs[i]
		g.skip = isIgnorable(g.char)
		if g.drawing == "" && !g.skip {
			g.face, g.index = g.font.find(c.engine, g.char)
		}
		if i > 0 {
			last := &c.glyphs[i-1]
			if last.font != g.font || !g.skip && last.face != g.face || last.script != g.script || g.startsRun ||
				!c.whole && g.spacing != 0 ||
				last.underline != g.underline || last.strikeOut != g.strikeOut || last.rotated != g.rotated {
				run++
			} else if g.skip {
				g.face = last.face
			}
		}
		g.run = run
	}
}

// isParagraphEnd tells if a character has the bidirectional class B.
func isParagraphEnd(char rune) bool {
	switch char {
	case '\n', '\r', 0x1C, 0x1D, 0x1E, 0x85, 0x2029:
		return true
	}
	return false
}

// endsPart tells if the text after a glyph has its own order.
//
// Parameters:
//   - i: the index of the glyph.
func (c *context) endsPart(i int) bool {
	return i == len(c.glyphs)-1 || isParagraphEnd(c.source[i]) ||
		!c.whole && (c.glyphs[i+1].startsRun || c.glyphs[i].spacing != 0)
}

// arrange finds the glyphs of the fonts for the text, and their positions.
func (c *context) arrange() {
	direction := LeftToRight // Older programs do not find the direction.
	if c.encoding == -1 {
		direction = Automatic
	}
	c.whole = c.track.WholeText || direction == Automatic
	c.findRuns()
	c.source = make([]rune, len(c.glyphs))
	for i := range c.glyphs {
		c.source[i] = c.glyphs[i].char
	}
	c.text = slices.Clone(c.source)
	for i, start := 0, 0; i < len(c.glyphs); i++ {
		if c.endsPart(i) {
			levels, base := c.engine.Levels(c.text[start:i+1], direction, c.track.PairBrackets)
			c.levels = append(c.levels, levels...)
			if !c.whole {
				base = direction
			}
			c.bases = append(c.bases, base)
			start = i + 1
		}
	}
	if c.Simple {
		c.arrangeSimple()
	} else {
		c.arrangeComplex()
	}
}

// arrangeSimple uses one glyph for each character.
func (c *context) arrangeSimple() {
	c.engine.Present(c.text, c.levels)
	for i := range c.glyphs {
		g := &c.glyphs[i]
		g.char = c.text[i]
		g.index = g.font.faces[g.face].Index(g.char, false)
	}
}

// arrangeComplex uses all functions of the fonts.
func (c *context) arrangeComplex() {
	for i := range c.glyphs {
		c.glyphs[i].skip = true // place makes a glyph visible.
	}
	for end := 0; end < len(c.glyphs); {
		start, first := end, &c.glyphs[end]
		end++
		if first.drawing != "" {
			first.skip = false
			continue
		}
		for end < len(c.glyphs) && c.glyphs[end].run == first.run && c.levels[end] == c.levels[start] {
			end++
		}

		// The context has an effect on the shape of the first and the last letter.
		before, after := 0, len(c.glyphs)
		if !c.whole {
			before, after = start, end
			if start > 0 && !first.startsRun && isJoiner(c.glyphs[start-1].char) {
				before--
			}
			if end < len(c.glyphs) && !c.glyphs[end].startsRun && isJoiner(c.glyphs[end].char) {
				after++
			}
		}
		run := &Run{
			Text: c.text[before:after], Start: start - before, End: end - before,
			Script: first.script, Language: c.track.Language, RightToLeft: c.levels[start]&1 != 0,
			Kerning: c.track.Kerning, Ligatures: first.spacing == 0,
		}
		if run.Language == "" {
			run.Language = scriptLanguages[first.script.String()]
		}
		for _, p := range first.font.faces[first.face].Shape(run) {
			c.glyphs[before+p.Cluster].place(&p)
		}
	}
}

// place adds a glyph of the font to a character.
//
// Parameters:
//   - p: the glyph and its position.
func (g *glyph) place(p *PlacedGlyph) {
	last := g
	if !g.skip {
		for last.next != nil {
			last = last.next
		}
		added := *last
		last.next = &added
		last = &added
	}
	last.skip = false
	last.index = p.Index
	last.offset.X = int32(fixed.Round(float64(p.OffsetX) * last.scaleX))
	last.offset.Y = int32(fixed.Round(float64(-p.OffsetY) * last.scaleY))
	last.advance.X = int32(fixed.Round(float64(p.AdvanceX) * last.scaleX))
	last.advance.Y = int32(fixed.Round(float64(-p.AdvanceY) * last.scaleY))
	g.clusterAdvance.X += last.advance.X
	g.clusterAdvance.Y += last.advance.Y
}

// addShapes finds the outline of each glyph.
func (c *context) addShapes() {
	for i := range c.glyphs {
		g := &c.glyphs[i]
		for part := g; part != nil; part = part.next {
			c.addShape(part)
		}
		// A slanted letter needs more space before an upright one.
		if i > 0 && c.glyphs[i-1].italic != 0 && g.italic == 0 {
			back := i - 1
			for back > 0 && c.glyphs[back].bounds.MaxX == c.glyphs[back].bounds.MinX && c.glyphs[back].italic != 0 {
				back--
			}
			last := &c.glyphs[back]
			last.clusterAdvance.X = max(last.clusterAdvance.X, last.bounds.MaxX)
		}
		g.clusterAdvance.X += g.gap
	}
}

// drawingScale returns the size of one unit of a drawing.
//
// Parameters:
//   - scale: the exponent of the power of 2 that divides the coordinates, plus 1.
func drawingScale(scale int32) float64 {
	if divisor := int32(1) << (uint32(scale-1) & 31); divisor > 0 {
		return 1 / float64(divisor)
	}
	return 0
}

// addShape finds the outline and the dimensions of a glyph.
func (c *context) addShape(g *glyph) {
	key := shapeKey{kind: shapeDrawing, drawing: g.drawing}
	if g.drawing == "" {
		key = shapeKey{
			font: g.font, face: g.face, index: g.index, rotated: g.rotated, underline: g.underline, strikeOut: g.strikeOut,
		}
	}
	s := c.shape(key)
	if s == nil {
		return
	}
	t := transform{scaleX: g.scaleX, scaleY: g.scaleY}
	ascent, descent := s.ascent, s.descent
	if g.drawing != "" {
		unit := drawingScale(g.scale)
		t.scaleX = g.scaleX * unit * c.screenScaleX / c.aspect
		t.scaleY = g.scaleY * unit * c.screenScaleY
		descent = 64 * g.baseline
		ascent -= descent
		t.offsetY = float64(-ascent) * t.scaleY
	}
	g.shape, g.transform = s, t

	scale := func(v int32, factor, offset float64) int32 {
		return int32(fixed.Round(float64(float64(v)*factor) + offset))
	}
	g.bounds.MinX = scale(s.bounds.MinX, t.scaleX, 0)
	g.bounds.MinY = scale(s.bounds.MinY, t.scaleY, t.offsetY)
	g.bounds.MaxX = scale(s.bounds.MaxX, t.scaleX, 0)
	g.bounds.MaxY = scale(s.bounds.MaxY, t.scaleY, t.offsetY)
	if g.drawing != "" || c.Simple {
		g.advance.X, g.advance.Y = scale(s.advance, t.scaleX, 0), 0
		g.clusterAdvance = g.advance
	}
	g.ascent, g.descent = scale(ascent, t.scaleY, 0), scale(descent, t.scaleY, 0)
}

// reorder calculates the visual order of the glyphs, from left to right.
func (c *context) reorder() {
	direction, start := 0, 0
	c.order = make([]int, 0, len(c.glyphs))
	for i := range c.glyphs {
		if !c.endsPart(i) && c.glyphs[i+1].startsLine == noBreak {
			continue
		}
		base := LeftToRight
		if c.whole {
			base = c.bases[direction]
		}
		for _, at := range c.engine.Order(c.source[start:i+1], c.levels[start:i+1], base) {
			c.order = append(c.order, start+at)
		}
		start = i + 1
		if c.whole && isParagraphEnd(c.source[i]) {
			direction = min(direction+1, len(c.bases)-1)
		}
	}
}
