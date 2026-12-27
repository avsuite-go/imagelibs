// Ported to Go from libjpeg-turbo 3.2.2: src/jquant2.c
//
// Copyright (C) 1991-1996, Thomas G. Lane.
// Copyright (C) 2009, 2014-2015, 2020, 2022-2023, D. R. Commander.
// Go port: Copyright (C) 2026, the imagelibs authors. This file is an altered version of the originals.
// For conditions of distribution and use, see the LICENSE file.

package jpeg

import "math"

const (
	histBits0 = 5 // number of bits of each component that select a cell of the histogram
	histBits1 = 6
	histBits2 = 5
	histCells = 1 << (histBits0 + histBits1 + histBits2)

	regionBits = 3 // a palette search handles 1/8 of the range of each component
)

// histBits holds the same numbers of bits as a list.
var histBits = [3]int{histBits0, histBits1, histBits2}

// colorScales holds the importance of a difference in red, green and blue.
var colorScales = [3]int{2, 3, 1}

// twoPassQuantizer selects the palette from the pixels of the picture.
type twoPassQuantizer[S sample] interface {
	quantizer[S]
	// count examines one row of the picture.
	count(row []S)
	// selectColors makes the palette after the last row.
	selectColors()
}

// colorBox is a part of the color space with at least one pixel. The limits are cells of the histogram.
type colorBox struct {
	min, max [3]int
	volume   int // square of the diagonal with the scales of the components
	colors   int // number of cells with pixels
}

// histogramQuantizer divides the colors of the picture into boxes with the median cut algorithm. The palette has one
// color for each box.
type histogramQuantizer[S sample] struct {
	limit   int // largest number of colors
	dither  Dither
	max     int
	shift   [3]uint           // distance from a sample value to a cell of the histogram
	cells   [histCells]uint16 // number of pixels; in the second pass, the color number + 1 or 0
	palette [][]uint16        // the colors
	row     int               // number of the next row in the second pass
	errors  [][3]int          // errors of the last row, one entry at each end for the pixels outside
	curve   []int             // limits large errors; position max stands for the error 0
}

// newHistogramQuantizer makes a histogramQuantizer.
//
// Parameters: colors is the largest number of colors; dither is the dither method; out is the format of the pixels.
func newHistogramQuantizer[S sample](colors int, dither Dither, out *OutputFormat) quantizer[S] {
	q := &histogramQuantizer[S]{limit: colors, dither: dither, max: 1<<out.Precision - 1}
	for i, bits := range histBits {
		q.shift[i] = uint(out.Precision - bits)
	}
	if dither != DitherNone {
		q.errors = make([][3]int, out.Width+2)
		q.makeCurve()
	}
	return q
}

// makeCurve calculates the function that limits the errors. It does not change small errors, uses half of the medium
// errors, and gives a constant for large errors.
func (q *histogramQuantizer[S]) makeCurve() {
	q.curve = make([]int, 2*q.max+1)
	step := (q.max + 1) / 16
	out := 0
	for in := range q.max + 1 {
		q.curve[q.max+in], q.curve[q.max-in] = out, -out
		if in < step || in < 3*step && in&1 != 0 {
			out++
		}
	}
}

// cell returns the position of a cell in the histogram.
//
// Parameters: c0, c1 and c2 are the numbers of the cell in each direction.
func cell(c0, c1, c2 int) int { return (c0<<histBits1|c1)<<histBits2 | c2 }

// colors implements quantizer.
func (q *histogramQuantizer[S]) colors() [][]uint16 { return q.palette }

// count implements twoPassQuantizer.
func (q *histogramQuantizer[S]) count(row []S) {
	for ; len(row) >= 3; row = row[3:] {
		n := &q.cells[cell(int(row[0])>>q.shift[0], int(row[1])>>q.shift[1], int(row[2])>>q.shift[2])]
		if *n != math.MaxUint16 {
			*n++
		}
	}
}

// selectColors implements twoPassQuantizer.
func (q *histogramQuantizer[S]) selectColors() {
	boxes := make([]colorBox, 1, q.limit)
	boxes[0].max = [3]int{1<<histBits0 - 1, 1<<histBits1 - 1, 1<<histBits2 - 1}
	q.update(&boxes[0])
	for len(boxes) < q.limit {
		// First divide the boxes with the most colors, then the largest boxes.
		b := largestBox(boxes, len(boxes)*2 <= q.limit)
		if b == nil {
			break
		}
		// Green has priority if two sides have the same length, then red.
		axis := 1
		for _, i := range [2]int{0, 2} {
			if q.side(b, i) > q.side(b, axis) {
				axis = i
			}
		}
		second := *b
		middle := (b.max[axis] + b.min[axis]) / 2
		b.max[axis] = middle
		second.min[axis] = middle + 1
		q.update(b)
		q.update(&second)
		boxes = append(boxes, second)
	}
	q.palette = [][]uint16{make([]uint16, len(boxes)), make([]uint16, len(boxes)), make([]uint16, len(boxes))}
	for i := range boxes {
		for axis, v := range q.average(&boxes[i]) {
			q.palette[axis][i] = v
		}
	}
	clear(q.cells[:]) // the second pass uses the memory to store the results of the searches
}

// side returns the scaled length of a side of a box.
//
// Parameters: b is the box; axis is the component.
func (q *histogramQuantizer[S]) side(b *colorBox, axis int) int {
	return (b.max[axis] - b.min[axis]) << q.shift[axis] * colorScales[axis]
}

// largestBox returns the box that must be divided next, or nil if no box can be divided.
//
// Parameters: boxes are all boxes; byColors selects the box with the most colors, not the largest volume.
func largestBox(boxes []colorBox, byColors bool) *colorBox {
	var found *colorBox
	largest := 0
	for i := range boxes {
		b := &boxes[i]
		size := b.volume
		if byColors {
			size = b.colors
		}
		if size > largest && b.volume > 0 {
			found, largest = b, size
		}
	}
	return found
}

// each calls a function for all cells of a box that have pixels.
//
// Parameters: b is the box; f gets the position of the cell and the number of pixels.
func (q *histogramQuantizer[S]) each(b *colorBox, f func(pos [3]int, n int)) {
	for c0 := b.min[0]; c0 <= b.max[0]; c0++ {
		for c1 := b.min[1]; c1 <= b.max[1]; c1++ {
			for c2 := b.min[2]; c2 <= b.max[2]; c2++ {
				if n := q.cells[cell(c0, c1, c2)]; n != 0 {
					f([3]int{c0, c1, c2}, int(n))
				}
			}
		}
	}
}

// update makes a box as small as possible and calculates its volume and number of colors.
//
// Parameters: b is the box.
func (q *histogramQuantizer[S]) update(b *colorBox) {
	low, high := b.max, b.min
	b.colors = 0
	q.each(b, func(pos [3]int, _ int) {
		for i, v := range pos {
			low[i], high[i] = min(low[i], v), max(high[i], v)
		}
		b.colors++
	})
	if b.colors > 0 {
		b.min, b.max = low, high
	}
	b.volume = 0
	for axis := range 3 {
		s := q.side(b, axis)
		b.volume += s * s
	}
}

// average returns the mean color of the pixels in a box.
//
// Parameters: b is the box.
func (q *histogramQuantizer[S]) average(b *colorBox) [3]uint16 {
	var sum [3]int
	total := 0
	q.each(b, func(pos [3]int, n int) {
		for i, v := range pos {
			sum[i] += (v<<q.shift[i] + 1<<q.shift[i]>>1) * n
		}
		total += n
	})
	var mean [3]uint16
	if total > 0 {
		for i, s := range sum {
			mean[i] = uint16((s + total>>1) / total)
		}
	}
	return mean
}

// lookup returns the number of the nearest color.
//
// Parameters: c0, c1 and c2 are the components of a pixel.
func (q *histogramQuantizer[S]) lookup(c0, c1, c2 int) int {
	c0, c1, c2 = c0>>q.shift[0], c1>>q.shift[1], c2>>q.shift[2]
	n := &q.cells[cell(c0, c1, c2)]
	if *n == 0 {
		q.search([3]int{c0, c1, c2})
	}
	return int(*n) - 1
}

// search finds the nearest colors for all cells in the region around a cell and stores them.
//
// Parameters: pos is the position of the cell.
func (q *histogramQuantizer[S]) search(pos [3]int) {
	var first, start, count, step [3]int // first cell, its middle value, number of cells, scaled size of a cell
	for i := range pos {
		bits := histBits[i] - regionBits
		count[i] = 1 << bits
		first[i] = pos[i] &^ (count[i] - 1)
		start[i] = first[i]<<q.shift[i] + 1<<q.shift[i]>>1
		step[i] = 1 << q.shift[i] * colorScales[i]
	}
	var best [1 << (histBits0 + histBits1 + histBits2 - 3*regionBits)]int
	for i := range best {
		best[i] = math.MaxInt32
	}
	for _, color := range q.candidates(start, count) {
		var delta [3]int // scaled distance from the first cell to the color
		for i := range delta {
			delta[i] = (start[i] - int(q.palette[i][color])) * colorScales[i]
		}
		n := 0
		for c0 := range count[0] {
			d0 := square(delta[0] + c0*step[0])
			for c1 := range count[1] {
				d1 := d0 + square(delta[1]+c1*step[1])
				for c2 := range count[2] {
					if d := d1 + square(delta[2]+c2*step[2]); d < best[n] {
						best[n] = d
						q.cells[cell(first[0]+c0, first[1]+c1, first[2]+c2)] = uint16(color + 1)
					}
					n++
				}
			}
		}
	}
}

// square returns the square of a number.
//
// Parameters: v is the number.
func square(v int) int { return v * v }

// candidates returns the colors that can be the nearest color for a cell of a region.
//
// Parameters: start is the middle of the first cell of the region; count is the number of cells in each direction.
func (q *histogramQuantizer[S]) candidates(start, count [3]int) []int {
	colors := len(q.palette[0])
	nearest := make([]int, colors) // smallest distance from a color to the region
	limit := math.MaxInt32         // all points of the region are nearer than this to one of the colors
	for c := range colors {
		farthest := 0
		for i := range 3 {
			low := start[i]
			high := low + (count[i]-1)<<q.shift[i]
			x := int(q.palette[i][c])
			toLow, toHigh := square((x-low)*colorScales[i]), square((x-high)*colorScales[i])
			if x < low || x > high {
				nearest[c] += min(toLow, toHigh)
			}
			if x <= (low+high)>>1 {
				farthest += toHigh
			} else {
				farthest += toLow
			}
		}
		limit = min(limit, farthest)
	}
	list := make([]int, 0, colors)
	for c, d := range nearest {
		if d <= limit {
			list = append(list, c)
		}
	}
	return list
}

// quantize implements quantizer.
func (q *histogramQuantizer[S]) quantize(dst, src []S) {
	if q.dither == DitherNone {
		for x := range dst {
			p := src[x*3:][:3]
			dst[x] = S(q.lookup(int(p[0]), int(p[1]), int(p[2])))
		}
		return
	}
	x, dir := 0, 1
	if q.row&1 != 0 {
		x, dir = len(dst)-1, -1 // the direction changes after each row
	}
	q.row++
	var cur, below, previous [3]int // errors for the next pixel, and for two pixels of the next row
	for range dst {
		p := src[x*3:][:3]
		var v [3]int
		for i := range v {
			// errors[x+1] belongs to the pixel x.
			e := (cur[i] + q.errors[x+1][i] + 8) >> 4
			v[i] = min(max(int(p[i])+q.curve[q.max+e], 0), q.max)
		}
		color := q.lookup(v[0], v[1], v[2])
		dst[x] = S(color)
		for i := range v {
			e := v[i] - int(q.palette[i][color])
			q.errors[x+1-dir][i] = previous[i] + 3*e
			previous[i] = below[i] + 5*e
			below[i] = e
			cur[i] = 7 * e
		}
		x += dir
	}
	q.errors[x+1-dir] = previous
}
