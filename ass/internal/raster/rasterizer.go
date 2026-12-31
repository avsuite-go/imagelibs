// Ported from libass 0.17.5: ass_rasterizer.c.
// Copyright (C) 2014-2016 Vabishchevich Nikolay <vabnick@gmail.com>

package raster

import (
	"math/bits"

	"github.com/avsuite-go/imagelibs/ass/internal/outline"
)

// The rasterizer converts the curves to lines first. Then it divides the picture
// into two parts again and again, until a part has the size of a tile, or until its
// contents are simple: an empty or full area, or one side of a line.

// Rasterizer draws outlines. The zero value is ready for use. Use the same value
// again for the next outline, because it keeps its memory.
type Rasterizer struct {
	lines  [2][]line // The two lists that the parts of the picture use as stacks.
	bounds outline.Rect
	buffer [tileSize * tileSize]byte
}

// tolerance is the permitted error of a curve in 1/64 pixel.
const tolerance = 16

// Draw draws the area inside of two outlines. It returns nil if the area is empty.
//
// Parameters:
//   - first, second: the outlines. Each one has its own winding numbers.
func (r *Rasterizer) Draw(first, second *outline.Outline) *Bitmap {
	r.lines[0], r.lines[1] = r.lines[0][:0], r.lines[1][:0]
	r.bounds = outline.EmptyRect
	r.addOutline(first)
	counts := group{len(r.lines[0])}
	r.addOutline(second)
	counts[1] = len(r.lines[0]) - counts[0]
	if counts.sum() == 0 {
		return nil
	}

	// The bitmap has an empty pixel at the right and at the bottom for Shift.
	left, top := (r.bounds.MinX-1)>>6, (r.bounds.MinY-1)>>6
	align := func(v int32) int { return int(v+tileSize-1) &^ (tileSize - 1) }
	width, height := align((r.bounds.MaxX+127)>>6-left), align((r.bounds.MaxY+127)>>6-top)
	if int64(width)*int64(height) > MaxSize {
		return nil
	}
	b := NewBitmap(int(left), int(top), width, height)
	for i := range r.lines[0] {
		l := &r.lines[0][i]
		l.moveOrigin(horizontal, left<<6)
		l.moveOrigin(vertical, top<<6)
	}
	r.fill(part{b.Pix, width, width, height}, 0, counts, group{})
	return b
}

// addOutline converts an outline to lines.
func (r *Rasterizer) addOutline(o *outline.Outline) {
	start, current := 0, 0
	for _, segment := range o.Segments {
		n := segment.Points()
		points := o.Points[current : current+n]
		current += n
		end := current
		if segment&outline.End != 0 {
			end, start = start, current
		}
		switch last := o.Points[end]; n {
		case 1:
			r.addLine(points[0], last)
		case 2:
			r.addQuadratic(&[3]outline.Vector{points[0], points[1], last})
		case 3:
			r.addCubic(&[4]outline.Vector{points[0], points[1], points[2], last})
		}
	}
}

// addLine adds a line.
func (r *Rasterizer) addLine(from, to outline.Vector) {
	if l, ok := newLine(from, to); ok {
		r.lines[0] = append(r.lines[0], l)
		r.bounds.Add(from)
		r.bounds.Add(to)
	}
}

// isFlat tells if points are near a line.
//
// Parameters:
//   - from, to: the ends of the line.
//   - points: the points.
func isFlat(from, to outline.Vector, points ...outline.Vector) bool {
	x, y := int64(to.X-from.X), int64(to.Y-from.Y)
	limit := tolerance * max(x, -x, y, -y)
	for _, p := range points {
		px, py := int64(p.X-from.X), int64(p.Y-from.Y)
		along, across := x*px+y*py, x*py-y*px
		if along < -limit || along > x*x+y*y+limit || max(across, -across) > limit {
			return false
		}
	}
	return true
}

// addQuadratic adds a quadratic curve.
func (r *Rasterizer) addQuadratic(p *[3]outline.Vector) {
	if isFlat(p[0], p[2], p[1]) {
		r.addLine(p[0], p[2])
		return
	}
	first, second := outline.SplitQuadratic(p)
	r.addQuadratic(&first)
	r.addQuadratic(&second)
}

// addCubic adds a cubic curve.
func (r *Rasterizer) addCubic(p *[4]outline.Vector) {
	if isFlat(p[0], p[3], p[1], p[2]) {
		r.addLine(p[0], p[3])
		return
	}
	first, second := outline.SplitCubic(p)
	r.addCubic(&first)
	r.addCubic(&second)
}

// part is a rectangle of a bitmap.
type part struct {
	pix           []byte
	stride        int
	width, height int
}

// fillSolid gives all pixels the same value.
func (p part) fillSolid(value byte) {
	if value == 0 {
		return // A new bitmap is empty.
	}
	for y := range p.height {
		row := p.pix[y*p.stride:][:p.width]
		for x := range row {
			row[x] = value
		}
	}
}

// fillHalf fills the side of a line. No other line is in the part.
//
// Parameters:
//   - l: the line.
//   - scale: the scale of the line. A negative one gives the area on the other side.
func (p part) fillHalf(l *line, scale int32) {
	if p.width == tileSize && p.height == tileSize {
		tile{p.pix, p.stride}.fillHalf(l, l.c, scale)
		return
	}
	a, b := int64(l.factors[0]), int64(l.factors[1])
	size := (max(a, -a) + max(b, -b)) << (tileOrder + 5)
	center := (a + b) << (tileOrder + 5)
	for y := 0; y < p.height; y += tileSize {
		for x := 0; x < p.width; x += tileSize {
			c := l.c - (a*int64(x)+b*int64(y))<<6
			area := part{p.pix[y*p.stride+x:], p.stride, tileSize, tileSize}
			if d := center - c; max(d, -d) < size {
				tile{area.pix, p.stride}.fillHalf(l, c, scale)
			} else if (d < 0) != (scale < 0) {
				area.fillSolid(255)
			}
		}
	}
}

// content describes how one outline fills a part of the picture.
type content uint8

const (
	empty   content = iota
	solid           // The outline covers the full part.
	half            // The part has one line, and the outline covers one side of it.
	reverse         // As half, but the outline covers the other side.
	complex         // The part has more than one line.
)

// examine finds the content of a part.
//
// Parameters:
//   - lines: the lines of the outline in the part.
//   - winding: the winding number at the first corner.
func examine(lines []line, winding int) content {
	switch len(lines) {
	case 0:
		if winding != 0 {
			return solid
		}
		return empty
	case 1:
	default:
		return complex
	}
	const test = flagDiagonal | flags(4) // The line touches the left side at the top.
	if (lines[0].flags&test != test) == (lines[0].flags&flagDown == 0) {
		winding++
	}
	switch winding {
	case 0:
		return reverse
	case 1:
		return half
	}
	return solid
}

// draw fills a part that is not empty and not solid.
//
// Parameters:
//   - p: the part. It has the size of a tile if the content is complex.
//   - lines, winding: see examine.
func (c content) draw(p part, lines []line, winding int) {
	switch c {
	case half:
		p.fillHalf(&lines[0], lines[0].scale)
	case reverse:
		p.fillHalf(&lines[0], -lines[0].scale)
	case complex:
		tile{p.pix, p.stride}.fillLines(lines, winding)
	}
}

// fill fills a part of the picture. It removes the lines of the part from their list.
//
// Parameters:
//   - p: the part.
//   - index: the list that has the lines of the part at its end.
//   - counts: the number of lines of each outline.
//   - winding: the winding number of each outline at the first corner.
func (r *Rasterizer) fill(p part, index int, counts, winding group) {
	start := len(r.lines[index]) - counts.sum()
	lines := r.lines[index][start:]
	lines0, lines1 := lines[:counts[0]], lines[counts[0]:]
	first, second := examine(lines0, winding[0]), examine(lines1, winding[1])
	isTile := p.width == tileSize && p.height == tileSize
	done := true
	switch {
	case first == solid || second == solid:
		p.fillSolid(255)
	case first == empty && (second != complex || isTile):
		second.draw(p, lines1, winding[1])
	case second == empty && (first != complex || isTile):
		first.draw(p, lines0, winding[0])
	case isTile:
		other := part{r.buffer[:], tileSize, tileSize, tileSize}
		first.draw(p, lines0, winding[0])
		second.draw(other, lines1, winding[1])
		tile{p.pix, p.stride}.merge(tile{other.pix, other.stride})
	default:
		done = false
	}
	if done {
		r.lines[index] = r.lines[index][:start]
		return
	}

	p0, p1 := p, p
	direction, at := vertical, 0
	if p.width > p.height {
		direction = horizontal
		at = 1 << (bits.Len(uint(p.width-1)) - 1)
		p0.width, p1.width = at, p.width-at
		p1.pix = p.pix[at:]
	} else {
		at = 1 << (bits.Len(uint(p.height-1)) - 1)
		p0.height, p1.height = at, p.height-at
		p1.pix = p.pix[at*p.stride:]
	}
	before, after, counts0, counts1, winding1 := split(
		lines, counts, winding, direction, int32(at<<6), r.lines[index][:start], r.lines[1-index])
	r.lines[index], r.lines[1-index] = before, after
	r.fill(p0, index, counts0, winding)
	r.fill(p1, 1-index, counts1, winding1)
}
