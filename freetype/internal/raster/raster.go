// Copyright (C) 2000-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/smooth/ftgrays.c and src/smooth/ftsmooth.c of FreeType 2.14.3.

// Package raster changes outlines to pictures with 256 gray levels.
package raster

import (
	"math"
	"sync"

	"github.com/avsuite-go/imagelibs/freetype/internal/fixed"
	"github.com/avsuite-go/imagelibs/freetype/internal/outline"
)

const (
	pixelBits = 8
	onePixel  = 1 << pixelBits
)

// null is the index of the cell that receives everything outside the picture. It is also the end of each list.
const null = 0

// cell holds the part of one pixel that the outline covers.
type cell struct {
	x     int32
	cover int32 // the sum of the heights of all segments
	area  int32 // two times the area at the left of the segments
	next  int32 // the index of the next cell in the row
}

// rasterizer finds the cells that an outline touches. Coordinates have 8 bits after the binary point.
type rasterizer struct {
	width, height int32
	cells         []cell
	rows          []int32 // the first cell of each row, in order of x
	current       int32
	x, y          int64
}

// pool keeps the memory of the rasterizers.
var pool = sync.Pool{New: func() any { return new(rasterizer) }}

// Render draws an outline.
//
// Parameters:
//   - o: the outline. The unit is 1/64 pixel. The origin is at the bottom left.
//   - pix: receives the gray levels, with the top row first. It contains only zeros at the start.
//   - width, height: the size of the picture.
//   - stride: the distance between two rows in pix.
func Render(o *outline.Outline, pix []byte, width, height, stride int) error {
	r := pool.Get().(*rasterizer)
	defer pool.Put(r)
	if err := r.convert(o, width, height); err != nil {
		return err
	}
	evenOdd := o.Flags&outline.FlagEvenOdd != 0
	for y := range height {
		line := pix[(height-1-y)*stride:][:width]
		r.sweep(y, evenOdd, func(x, end int32, coverage byte) {
			for i := range line[x:end] {
				line[int(x)+i] = coverage
			}
		})
	}
	return nil
}

// overlapScale is the number of samples in each dimension for outlines with contours that overlap.
const overlapScale = 4

// RenderOverlap draws an outline whose contours can overlap. It takes 4x4 samples for each pixel.
// The parameters are the same as those of Render.
func RenderOverlap(o *outline.Outline, pix []byte, width, height, stride int) error {
	large := o.Clone()
	for i := range large.Points {
		large.Points[i].X *= overlapScale
		large.Points[i].Y *= overlapScale
	}
	r := pool.Get().(*rasterizer)
	defer pool.Put(r)
	if err := r.convert(large, width*overlapScale, height*overlapScale); err != nil {
		return err
	}
	evenOdd := o.Flags&outline.FlagEvenOdd != 0
	const samples = overlapScale * overlapScale
	for y := range height * overlapScale {
		line := pix[(height-1-y/overlapScale)*stride:][:width]
		r.sweep(y, evenOdd, func(x, end int32, coverage byte) {
			cover := (uint32(coverage) + samples/2) / samples
			for ; x < end; x++ {
				sum := uint32(line[x/overlapScale]) + cover
				line[x/overlapScale] = byte(sum - sum>>8)
			}
		})
	}
	return nil
}

// convert finds all cells of an outline.
//
// Parameters:
//   - o: the outline.
//   - width, height: the size of the picture.
func (r *rasterizer) convert(o *outline.Outline, width, height int) error {
	r.width, r.height = int32(width), int32(height)
	r.cells = append(r.cells[:0], cell{x: math.MaxInt32})
	if cap(r.rows) < height {
		r.rows = make([]int32, height)
	}
	r.rows = r.rows[:height]
	clear(r.rows)
	r.current = null
	return o.Decompose(r)
}

// setCell makes the cell at the pixel (ex, ey) the current cell.
func (r *rasterizer) setCell(ex, ey int32) {
	if ey < 0 || ey >= r.height || ex >= r.width {
		r.current = null
		return
	}
	// All pixels at the left of the picture share one cell.
	ex = max(ex, -1)
	previous := int32(null)
	i := r.rows[ey]
	for r.cells[i].x < ex {
		previous, i = i, r.cells[i].next
	}
	if r.cells[i].x != ex {
		n := int32(len(r.cells))
		r.cells = append(r.cells, cell{x: ex, next: i})
		if previous == null {
			r.rows[ey] = n
		} else {
			r.cells[previous].next = n
		}
		i = n
	}
	r.current = i
}

// integrate adds a segment to the current cell.
//
// Parameters:
//   - height: the height of the segment.
//   - width: the sum of the horizontal positions of its ends.
func (r *rasterizer) integrate(height, width int32) {
	c := &r.cells[r.current]
	c.cover += height
	c.area += height * width
}

// reciprocal returns the factor that quotient uses to divide by d.
func reciprocal(d int64) int64 { return 0xFFFFFFFF / d }

// quotient divides a by the number with the reciprocal inverse.
func quotient(a, inverse int64) int32 { return int32(uint64(a) * uint64(inverse) >> 32) }

// lineTo adds a line from the current position to (toX, toY).
func (r *rasterizer) lineTo(toX, toY int64) {
	fromX, fromY := r.x, r.y
	r.x, r.y = toX, toY
	ey1, ey2 := int32(fromY>>pixelBits), int32(toY>>pixelBits)
	if ey1 >= r.height && ey2 >= r.height || ey1 < 0 && ey2 < 0 {
		return
	}
	ex1, ex2 := int32(fromX>>pixelBits), int32(toX>>pixelBits)
	fx1, fy1 := int32(fromX&(onePixel-1)), int32(fromY&(onePixel-1))
	dx, dy := toX-fromX, toY-fromY

	switch {
	case ex1 == ex2 && ey1 == ey2:
	case dy == 0:
		r.setCell(ex2, ey2)
		return
	case dx == 0:
		if dy > 0 {
			for ; ey1 != ey2; fy1 = 0 {
				r.integrate(onePixel-fy1, fx1*2)
				ey1++
				r.setCell(ex1, ey1)
			}
		} else {
			for ; ey1 != ey2; fy1 = onePixel {
				r.integrate(-fy1, fx1*2)
				ey1--
				r.setCell(ex1, ey1)
			}
		}
	default:
		fx1, fy1 = r.slopedLine(ex1, ey1, ex2, ey2, fx1, fy1, dx, dy)
	}
	fx2, fy2 := int32(toX&(onePixel-1)), int32(toY&(onePixel-1))
	r.integrate(fy2-fy1, fx1+fx2)
}

// slopedLine adds the parts of a line in all its cells before the last cell. The sign of the cross product of the line
// with each corner of a cell tells through which edge the line goes.
//
// Parameters:
//   - ex1, ey1, ex2, ey2: the first and the last cell.
//   - fx1, fy1: the start in the first cell.
//   - dx, dy: the direction.
//
// The results are the position where the line enters the last cell.
func (r *rasterizer) slopedLine(ex1, ey1, ex2, ey2, fx1, fy1 int32, dx, dy int64) (int32, int32) {
	prod := dx*int64(fy1) - dy*int64(fx1)
	var invX, invY int64
	if ex1 != ex2 {
		invX = reciprocal(dx)
	}
	if ey1 != ey2 {
		invY = reciprocal(dy)
	}
	for {
		switch {
		case prod-dx*onePixel > 0 && prod <= 0: // left
			fy2 := quotient(-prod, -invX)
			prod -= dy * onePixel
			r.integrate(fy2-fy1, fx1)
			fx1, fy1 = onePixel, fy2
			ex1--
		case prod-dx*onePixel+dy*onePixel > 0 && prod-dx*onePixel <= 0: // up
			prod -= dx * onePixel
			fx2 := quotient(-prod, invY)
			r.integrate(onePixel-fy1, fx1+fx2)
			fx1, fy1 = fx2, 0
			ey1++
		case prod+dy*onePixel >= 0 && prod-dx*onePixel+dy*onePixel <= 0: // right
			prod += dy * onePixel
			fy2 := quotient(prod, invX)
			r.integrate(fy2-fy1, fx1+onePixel)
			fx1, fy1 = 0, fy2
			ex1++
		default: // down
			fx2 := quotient(prod, -invY)
			prod += dx * onePixel
			r.integrate(-fy1, fx1+fx2)
			fx1, fy1 = fx2, onePixel
			ey1--
		}
		r.setCell(ex1, ey1)
		if ex1 == ex2 && ey1 == ey2 {
			return fx1, fy1
		}
	}
}

// upscale changes a 26.6 position to the format of the rasterizer.
func upscale(v fixed.Vector) fixed.Vector {
	return fixed.Vector{X: v.X * (onePixel >> 6), Y: v.Y * (onePixel >> 6)}
}

// outside tells if all points are above or all points are below the picture.
func (r *rasterizer) outside(points ...fixed.Vector) bool {
	above, below := true, true
	for _, p := range points {
		y := int32(p.Y >> pixelBits)
		above = above && y >= r.height
		below = below && y < 0
	}
	return above || below
}

// MoveTo implements the interface outline.Sink.
func (r *rasterizer) MoveTo(to fixed.Vector) {
	to = upscale(to)
	r.setCell(int32(to.X>>pixelBits), int32(to.Y>>pixelBits))
	r.x, r.y = to.X, to.Y
}

// LineTo implements the interface outline.Sink.
func (r *rasterizer) LineTo(to fixed.Vector) {
	to = upscale(to)
	r.lineTo(to.X, to.Y)
}

// ConicTo implements the interface outline.Sink. It divides the curve into lines with forward differences.
func (r *rasterizer) ConicTo(control, to fixed.Vector) {
	p0, p1, p2 := fixed.Vector{X: r.x, Y: r.y}, upscale(control), upscale(to)
	if r.outside(p0, p1, p2) {
		r.x, r.y = p2.X, p2.Y
		return
	}
	b := p1.Sub(p0)
	a := p2.Sub(p1).Sub(b)
	d := max(fixed.Abs(a.X), fixed.Abs(a.Y))
	if d <= onePixel/4 {
		r.lineTo(p2.X, p2.Y)
		return
	}
	shift := 16
	for {
		d >>= 2
		shift--
		if d <= onePixel/4 {
			break
		}
	}
	rx, ry := a.X<<(2*shift), a.Y<<(2*shift)
	qx, qy := b.X<<(shift+17)+rx, b.Y<<(shift+17)+ry
	rx, ry = rx*2, ry*2
	px, py := p0.X<<32, p0.Y<<32
	for range 0x10000 >> shift {
		px, py = px+qx, py+qy
		qx, qy = qx+rx, qy+ry
		r.lineTo(px>>32, py>>32)
	}
}

// splitCubic divides a curve into two halves.
//
// Parameters:
//   - base: the first 4 points are the curve, in reverse order. The result uses 7 points.
func splitCubic(base []fixed.Vector) {
	base = base[:7]
	halve := func(p0, p1, p2, p3 int64) (r1, r2, r3, r4, r5 int64) {
		a, b, c := p0+p1, p1+p2, p2+p3
		r5, r1 = c>>1, a>>1
		c += b
		a += b
		return r1, a >> 2, (a + c) >> 3, c >> 2, r5
	}
	base[6] = base[3]
	p := [4]fixed.Vector(base)
	base[1].X, base[2].X, base[3].X, base[4].X, base[5].X = halve(p[0].X, p[1].X, p[2].X, p[3].X)
	base[1].Y, base[2].Y, base[3].Y, base[4].Y, base[5].Y = halve(p[0].Y, p[1].Y, p[2].Y, p[3].Y)
}

// flat tells if a part of a curve is almost a line.
func flat(arc []fixed.Vector) bool {
	return fixed.Abs(2*arc[0].X-3*arc[1].X+arc[3].X) <= onePixel/2 &&
		fixed.Abs(2*arc[0].Y-3*arc[1].Y+arc[3].Y) <= onePixel/2 &&
		fixed.Abs(arc[0].X-3*arc[2].X+2*arc[3].X) <= onePixel/2 &&
		fixed.Abs(arc[0].Y-3*arc[2].Y+2*arc[3].Y) <= onePixel/2
}

// CubicTo implements the interface outline.Sink. It halves the curve until the parts are almost lines.
func (r *rasterizer) CubicTo(control1, control2, to fixed.Vector) {
	var stack [16*3 + 1]fixed.Vector
	stack[0], stack[1], stack[2] = upscale(to), upscale(control2), upscale(control1)
	stack[3] = fixed.Vector{X: r.x, Y: r.y}
	if r.outside(stack[:4]...) {
		r.x, r.y = stack[0].X, stack[0].Y
		return
	}
	for i := 0; i >= 0; {
		// Very long curves can fill the stack. The C library writes outside its stack in this condition.
		if !flat(stack[i:]) && i+7 <= len(stack) {
			splitCubic(stack[i:])
			i += 3
			continue
		}
		r.lineTo(stack[i].X, stack[i].Y)
		i -= 3
	}
}

// coverage changes an area to a gray level.
//
// Parameters:
//   - area: the area in units of 1/(2*256*256) pixel.
//   - evenOdd: use the even-odd rule, not the nonzero rule.
func coverage(area int32, evenOdd bool) byte {
	c := area >> (pixelBits*2 + 1 - 8)
	if evenOdd {
		if c&0x100 != 0 {
			c = ^c
		}
		return byte(c)
	}
	if c < 0 {
		c = ^c
	}
	return byte(min(c, 255))
}

// sweep gives all runs of pixels with the same gray level in one row to a function.
//
// Parameters:
//   - y: the row. Row 0 is at the bottom.
//   - evenOdd: use the even-odd rule.
//   - span: receives the first pixel, the pixel after the last, and the gray level.
func (r *rasterizer) sweep(y int, evenOdd bool, span func(x, end int32, coverage byte)) {
	x, cover := int32(0), int32(0)
	for i := r.rows[y]; i != null; i = r.cells[i].next {
		c := &r.cells[i]
		if cover != 0 && c.x > x {
			span(x, c.x, coverage(cover, evenOdd))
		}
		cover += c.cover * (onePixel * 2)
		if area := cover - c.area; area != 0 && c.x >= 0 {
			span(c.x, c.x+1, coverage(area, evenOdd))
		}
		x = c.x + 1
	}
	if cover != 0 && x < r.width {
		span(x, r.width, coverage(cover, evenOdd))
	}
}
