// Ported from libass 0.17.5: ass_render.c.
// Copyright (C) 2006 Evgeniy Stepanov <eugeni.stepanov@gmail.com>

package ass

import (
	"math"

	"github.com/avsuite-go/imagelibs/ass/internal/fixed"
	"github.com/avsuite-go/imagelibs/ass/internal/linebreak"
)

// These are the values of the field WrapStyle. The values 0 and 3 make lines with
// almost equal lengths.
const (
	wrapGreedy = 1 // A line contains as many words as possible.
	wrapNever  = 2 // Only the text itself starts a new line.
)

// lineBreak tells why a line starts at a glyph.
type lineBreak uint8

const (
	noBreak   lineBreak = iota
	softBreak           // The previous line has no more space.
	hardBreak           // The text contains a line break.
)

// line has the dimensions of a line in pixels.
type line struct{ ascent, descent float64 }

// borders is the space around the text for its edge, in pixels.
type borders struct{ x, top, bottom int }

// breaker finds the positions where a line can end.
type breaker struct {
	glyphs []glyph
	breaks []linebreak.Break // It is nil if only spaces and line breaks can end a line.
}

// allowed tells if a line can end after a glyph.
func (b *breaker) allowed(i int) bool {
	if b.breaks != nil {
		return b.breaks[i] == linebreak.Allowed
	}
	return b.glyphs[i].char == ' '
}

// forced tells if a line must end after a glyph.
func (b *breaker) forced(i int) bool {
	if b.breaks != nil {
		return b.breaks[i] == linebreak.Must
	}
	return b.glyphs[i].char == '\n'
}

// placeInOneLine gives each glyph a position, as if the text had only one line.
func (c *context) placeInOneLine() {
	x, y := int32(0), int32(0)
	for i := range c.glyphs {
		partX, partY := x, y
		for g := &c.glyphs[i]; g != nil; g = g.next {
			g.position.X, g.position.Y = partX, partY
			partX += g.advance.X
			partY += g.advance.Y
		}
		x += c.glyphs[i].clusterAdvance.X
		y += c.glyphs[i].clusterAdvance.Y
	}
}

// width returns the distance from the left side of a glyph to the right side of
// another one in pixels.
//
// Parameters:
//   - first, last: the indexes of the glyphs.
func (c *context) width(first, last int) float64 {
	a, b := &c.glyphs[first], &c.glyphs[last]
	return fixed.FromD6((b.bounds.MaxX + b.position.X) - (a.bounds.MinX + a.position.X))
}

// wrap divides the text into lines.
//
// Parameters:
//   - maxWidth: the space in pixels.
func (c *context) wrap(maxWidth float64) {
	b := &breaker{glyphs: c.glyphs}
	if c.track.WrapUnicode {
		b.breaks = linebreak.Find(c.text, c.track.Language)
	}
	c.fillLines(b, maxWidth)
	if c.wrapStyle != wrapGreedy {
		for c.balanceLines(b) {
		}
	}
	c.trimSpaces()
	c.measure()
}

// fillLines puts as many words as possible in each line.
//
// Parameters:
//   - b: finds the ends of the words.
//   - maxWidth: the space in pixels.
func (c *context) fillLines(b *breaker, maxWidth float64) {
	start, lastAllowed := 0, -1
	kind := noBreak
	for i := range c.glyphs {
		end := -1
		a, g := &c.glyphs[start], &c.glyphs[i]
		width := fixed.FromD6(g.bounds.MaxX+g.position.X) - fixed.FromD6(a.bounds.MinX+a.position.X)
		if b.forced(i) {
			kind, end = hardBreak, i
		} else if width >= maxWidth && g.char != ' ' && c.wrapStyle != wrapNever {
			kind, end = softBreak, lastAllowed
		}
		if b.allowed(i) {
			lastAllowed = i
		}
		if end >= 0 && end+1 < len(c.glyphs) {
			start = end + 1
			c.glyphs[start].startsLine = kind
			lastAllowed = -1
		}
	}
}

// lastVisible returns the index of the last glyph that is not a space.
//
// Parameters:
//   - first: the first glyph of the line. The result is not before it.
//   - end: the first glyph after the line.
func (c *context) lastVisible(first, end int) int {
	end--
	for end > first && c.glyphs[end].char == ' ' {
		end--
	}
	return end
}

// balanceLines moves the last word of a line to the next line if this makes the
// lengths more equal. It returns false if no word moved.
//
// Parameters:
//   - b: finds the ends of the words.
func (c *context) balanceLines(b *breaker) (moved bool) {
	first, second, third := -1, -1, 0 // The starts of two lines, and the end of the second one.
	for i := 0; i <= len(c.glyphs); i++ {
		if i < len(c.glyphs) && c.glyphs[i].startsLine == noBreak {
			continue
		}
		first, second, third = second, third, i
		if first < 0 || second >= len(c.glyphs) || c.glyphs[second].startsLine != softBreak {
			continue
		}
		oldEnd := c.lastVisible(first, second)
		word := oldEnd
		for word > first && !b.allowed(word) {
			word--
		}
		newEnd := word
		for newEnd > first && c.glyphs[newEnd].char == ' ' {
			newEnd--
		}
		if c.glyphs[word].char == ' ' {
			word++
		}
		if word == first {
			continue // The line has only one word.
		}
		last := c.lastVisible(second, third)
		before := math.Abs(c.width(first, oldEnd) - c.width(second, last))
		after := math.Abs(c.width(first, newEnd) - c.width(word, last))
		if after < before {
			c.glyphs[second].startsLine = noBreak
			c.glyphs[word].startsLine = softBreak
			second = word
			moved = true
		}
	}
	return moved
}

// trimSpaces hides the spaces at the start and at the end of each line.
func (c *context) trimSpaces() {
	isSpace := func(i int) bool { return c.glyphs[i].char == ' ' || c.glyphs[i].char == '\n' }
	canTrim := func(i int) bool { return isSpace(i) && c.glyphs[i].startsLine == noBreak }
	trim := func(i int) { c.glyphs[i].skip, c.glyphs[i].trimmed = true, true }
	n := len(c.glyphs)

	// after hides the spaces from a position and returns the next glyph.
	after := func(i int) int {
		for ; i < n && canTrim(i); i++ {
			trim(i)
		}
		if i < n {
			c.glyphs[i].startsRun = true
		}
		return i
	}
	// before hides the spaces up to a position. It keeps the first glyph.
	before := func(i int) {
		for ; i > 0 && canTrim(i); i-- {
			trim(i)
		}
	}
	before(n - 1)
	after(0)
	for i := 0; i < n; i++ {
		if c.glyphs[i].startsLine == noBreak {
			continue
		}
		before(i - 1)
		if isSpace(i) {
			trim(i)
			i = after(i+1) - 1
		} else {
			c.glyphs[i].startsRun = true
		}
	}
}

// measure calculates the dimensions of all lines.
func (c *context) measure() {
	const usual, onlyBreaks = 1.0 / 64, 0.5 / 64 // An empty line has half of the usual height.
	c.lines, c.height, c.borders = nil, 0, borders{}
	var ascent, descent int32
	var borderX, borderY float64
	scale, empty := onlyBreaks, true
	finish := func() {
		l := line{float64(scale * float64(ascent)), float64(scale * float64(descent))}
		c.lines = append(c.lines, l)
		c.height += l.ascent + l.descent
		c.borders.bottom = int(float64(c.borderScaleY*borderY) + 0.5)
		if len(c.lines) == 1 {
			c.borders.top = c.borders.bottom
		}
		c.borders.x = max(c.borders.x, int(float64(c.borderScaleX*borderX)+0.5))
	}
	clear := func() { ascent, descent, borderX, borderY = 0, 0, 0, 0 }
	for i := range c.glyphs {
		g := &c.glyphs[i]
		if g.startsLine != noBreak {
			finish()
			clear()
			scale, empty = onlyBreaks, true
		}
		// The hidden spaces have an effect only if the line contains nothing else.
		if empty && !g.trimmed {
			empty = false
			clear()
		} else if !empty && g.trimmed {
			continue
		}
		ascent, descent = max(ascent, g.ascent), max(descent, g.descent)
		borderX, borderY = max(borderX, g.borderX), max(borderY, g.borderY)
		if g.char != '\n' {
			scale = usual
		}
	}
	finish()
}

// placeInOrder gives the glyphs their positions in the lines, in the visual order.
func (c *context) placeInOrder() {
	x, y := int32(0), int32(0)
	row := 0
	for i, at := range c.order {
		g := &c.glyphs[at]
		if c.glyphs[i].startsLine != noBreak {
			x = 0
			y += fixed.D6(c.lines[row].descent)
			row++
			y += fixed.D6(c.lines[row].ascent)
		}
		if g.skip {
			continue
		}
		partX, partY := x, y
		x += g.clusterAdvance.X
		y += g.clusterAdvance.Y
		for ; g != nil; g = g.next {
			g.position.X, g.position.Y = g.offset.X+partX, g.offset.Y+partY
			partX += g.advance.X
			partY += g.advance.Y
		}
	}
}

// forLines calls a function for each line.
//
// Parameters:
//   - f: gets the glyphs of a line and the sum of their widths in pixels.
func (c *context) forLines(f func(glyphs []glyph, width float64)) {
	start, width := 0, 0.0
	for i := 0; i <= len(c.glyphs); i++ {
		if i == len(c.glyphs) || c.glyphs[i].startsLine != noBreak {
			f(c.glyphs[start:i], width)
			start, width = i, 0
		}
		if i < len(c.glyphs) && !c.glyphs[i].skip && c.glyphs[i].char != '\n' {
			width += fixed.FromD6(c.glyphs[i].clusterAdvance.X)
		}
	}
}

// alignLines moves the lines to the left or to the right.
//
// Parameters:
//   - space: the width of the area for the text in pixels.
func (c *context) alignLines(space float64) {
	block, lines := c.alignment.horizontal(), c.justify
	if c.motion&motionHorizontal != 0 {
		block, lines = AlignLeft, block
	}
	if lines != AlignLeft && lines != AlignCenter && lines != AlignRight {
		lines = block
	}
	widest := 0.0
	c.forLines(func(_ []glyph, width float64) { widest = max(widest, width) })
	c.forLines(func(glyphs []glyph, width float64) {
		// This order of the operations gives the same rounding as the original.
		shift := 0.0
		switch block {
		case AlignLeft:
			switch lines {
			case AlignRight:
				shift = widest - width
			case AlignCenter:
				shift = (widest - width) / 2
			}
		case AlignRight:
			switch lines {
			case AlignLeft:
				shift = space - widest
			case AlignCenter:
				shift = space - widest + float64((widest-width)/2)
			default:
				shift = space - width
			}
		case AlignCenter:
			switch lines {
			case AlignLeft:
				shift = (space - widest) / 2
			case AlignRight:
				shift = float64((space-widest)/2) + widest - width
			default:
				shift = (space - width) / 2
			}
		}
		distance := fixed.D6(shift)
		for i := range glyphs {
			for g := &glyphs[i]; g != nil; g = g.next {
				g.position.X += distance
			}
		}
	})
}

// shearBaseline moves each letter up or down if the tag \fay slants the line.
func (c *context) shearBaseline() {
	height := int32(0)
	for i, at := range c.order {
		if c.glyphs[i].startsLine != noBreak || !c.track.WholeText && c.glyphs[i].startsRun {
			height = 0
		}
		g := &c.glyphs[at]
		if g.scaleX == 0 || g.scaleY == 0 {
			g.skip = true
		}
		if g.skip {
			continue
		}
		slope := g.shearY / g.scaleX * g.scaleY
		for ; g != nil; g = g.next {
			g.position.Y = toInt32(float64(g.position.Y) + (float64(height) + float64(slope*float64(g.offset.X))))
			height = toInt32(float64(height) + float64(slope*float64(g.advance.X)))
		}
	}
}
