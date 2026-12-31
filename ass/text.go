// Ported from libass 0.17.5: ass_parse.c, ass_render.c and ass_utils.c.
// Copyright (C) 2006 Evgeniy Stepanov <eugeni.stepanov@gmail.com>
// Copyright (C) 2009-2015 Grigori Goronzy <greg@chown.ath.cx>

package ass

import (
	"math"
	"strings"

	"github.com/avsuite-go/imagelibs/ass/internal/fixed"
	"github.com/avsuite-go/imagelibs/ass/internal/outline"
)

// glyph is a character with its style and its position. If the font has more than one
// glyph for a character, the field next has the others.
type glyph struct {
	look
	char     rune
	script   Script
	face     int // The index in the list of the font.
	index    int // The number of the glyph in the font.
	run      int
	rotated  bool // The glyph is upright in vertical text.
	drawing  string
	scale    int32 // The scale of the drawing.
	baseline int32 // The distance from the baseline to the drawing.
	karaoke  karaoke
	fade     int

	skip       bool // The glyph is not visible.
	trimmed    bool // The glyph is a space at the start or at the end of a line.
	startsLine lineBreak
	startsRun  bool // The style, the script or the font changes here.

	shape          *shape
	transform      transform
	bounds         outline.Rect
	position       outline.Vector
	offset         outline.Vector
	advance        outline.Vector
	clusterAdvance outline.Vector // The sum of the glyphs of this character.
	ascent         int32
	descent        int32
	gap            int32          // The value of the field spacing in 1/64 pixel.
	enlargement    float64        // The factor that changed the size of the font to EmSize.
	origin         outline.Vector // The position relative to the center of the rotation.

	next *glyph
}

// transform changes the coordinates of an outline.
type transform struct{ scaleX, scaleY, offsetY float64 }

// object is the character that replaces a drawing in the text.
const object = 0xFFFC

// readText converts the text of the event to glyphs. It returns false if there is
// no font.
func (c *context) readText() bool {
	s, _, _ := strings.Cut(c.event.Text, "\x00")
	for p := 0; p < len(s); {
		if s[p] == '{' {
			if size := strings.IndexByte(s[p:], '}'); size >= 0 {
				c.applyTags(s, p, p+size, 1, false)
				p += size + 1
				continue
			}
		}
		char, drawing := rune(object), ""
		if c.drawing != 0 {
			end := strings.IndexByte(s[p+1:], '{')
			if end += p + 1; end == p {
				end = len(s)
			}
			drawing, p = s[p:end], end
		} else {
			var size int
			char, size = c.nextChar(s[p:])
			p += size
		}
		if char == 0 {
			break
		}
		if c.font == nil {
			return false
		}
		c.addGlyph(char, drawing)
	}
	return true
}

// addGlyph adds a character or a drawing with the current style.
//
// Parameters:
//   - char: the character.
//   - drawing: the drawing. It is empty for a character.
func (c *context) addGlyph(char rune, drawing string) {
	g := glyph{look: c.look, char: char, karaoke: c.karaoke, fade: c.fade, enlargement: 1}
	c.karaoke = karaoke{}
	g.rotated = c.font.request.Vertical && char >= firstRotated
	// The height of the picture controls the size of letters in both directions.
	g.fontSize = math.Abs(c.fontSize * c.screenScaleY)
	if drawing != "" {
		g.drawing, g.scale, g.baseline = drawing, c.drawing, toInt32(c.baseline)
	} else {
		g.gap = fixed.D6(g.spacing * c.screenScaleX / c.aspect * g.scaleX)
		// All glyphs of a font have the same size, because this gives a smooth animation.
		factor := g.fontSize / EmSize
		if factor != 0 {
			g.enlargement = 1 / factor
		}
		g.scaleX *= factor
		g.scaleY *= factor
		g.fontSize = EmSize
	}
	c.glyphs = append(c.glyphs, g)
}

// nextChar returns the first character of a text and its size.
func (c *context) nextChar(s string) (char rune, size int) {
	const noBreakSpace = 0xA0
	if s[0] == '\t' {
		return ' ', 1
	}
	if s[0] == '\\' {
		switch next := at(s, 1); next {
		case 'N':
			return '\n', 2
		case 'n':
			if c.wrapStyle == wrapNever {
				return '\n', 2
			}
			return ' ', 2
		case 'h':
			return noBreakSpace, 2
		case '{', '}':
			return rune(next), 2
		}
	}
	return decodeChar(s)
}

// decodeChar decodes a character with the encoding UTF-8. If the bytes are not
// correct, the first one is the character. The function also accepts sequences that
// are too long, as the original does.
func decodeChar(s string) (char rune, size int) {
	first := s[0]
	count := 0
	for mask := byte(0x80); first&mask != 0; mask >>= 1 {
		count++
	}
	if count == 0 || count == 1 || count > 5 {
		return rune(first), 1
	}
	char = rune(first & (0x7F >> count))
	for size = 1; at(s, size)&0xC0 == 0x80; size++ {
		if size == count {
			return rune(first), 1
		}
		char = char<<6 | rune(s[size]&0x3F)
	}
	if size != count {
		return rune(first), 1
	}
	return char, size
}

// splitStyles marks the glyphs where the style changes.
func (c *context) splitStyles() {
	kind := c.glyphs[0].karaoke.kind
	c.glyphs[0].startsRun = true
	for i := 1; i < len(c.glyphs); i++ {
		g, last := &c.glyphs[i], &c.glyphs[i-1]
		k := g.karaoke
		g.startsRun = k.duration != 0 || k.kind != karaokeNone && k.kind != kind ||
			g.drawing != "" || last.drawing != "" || g.look != last.look
		if k.kind != karaokeNone {
			kind = k.kind
		}
	}
}
