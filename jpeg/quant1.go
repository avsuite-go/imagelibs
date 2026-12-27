// Ported to Go from libjpeg-turbo 3.2.2: src/jquant1.c
//
// Copyright (C) 1991-1996, Thomas G. Lane.
// Copyright (C) 2009, 2015, 2022-2023, 2026, D. R. Commander.
// Go port: Copyright (C) 2026, the imagelibs authors. This file is an altered version of the originals.
// For conditions of distribution and use, see the LICENSE file.

package jpeg

const (
	ditherSize  = 16                      // width and height of the dither pattern
	ditherCells = ditherSize * ditherSize // number of cells of the dither pattern
)

// ditherPattern is the pattern for ordered dither, with the values from 0 to 255.
var ditherPattern = [ditherSize][ditherSize]uint8{
	{0, 192, 48, 240, 12, 204, 60, 252, 3, 195, 51, 243, 15, 207, 63, 255},
	{128, 64, 176, 112, 140, 76, 188, 124, 131, 67, 179, 115, 143, 79, 191, 127},
	{32, 224, 16, 208, 44, 236, 28, 220, 35, 227, 19, 211, 47, 239, 31, 223},
	{160, 96, 144, 80, 172, 108, 156, 92, 163, 99, 147, 83, 175, 111, 159, 95},
	{8, 200, 56, 248, 4, 196, 52, 244, 11, 203, 59, 251, 7, 199, 55, 247},
	{136, 72, 184, 120, 132, 68, 180, 116, 139, 75, 187, 123, 135, 71, 183, 119},
	{40, 232, 24, 216, 36, 228, 20, 212, 43, 235, 27, 219, 39, 231, 23, 215},
	{168, 104, 152, 88, 164, 100, 148, 84, 171, 107, 155, 91, 167, 103, 151, 87},
	{2, 194, 50, 242, 14, 206, 62, 254, 1, 193, 49, 241, 13, 205, 61, 253},
	{130, 66, 178, 114, 142, 78, 190, 126, 129, 65, 177, 113, 141, 77, 189, 125},
	{34, 226, 18, 210, 46, 238, 30, 222, 33, 225, 17, 209, 45, 237, 29, 221},
	{162, 98, 146, 82, 174, 110, 158, 94, 161, 97, 145, 81, 173, 109, 157, 93},
	{10, 202, 58, 250, 6, 198, 54, 246, 9, 201, 57, 249, 5, 197, 53, 245},
	{138, 74, 186, 122, 134, 70, 182, 118, 137, 73, 185, 121, 133, 69, 181, 117},
	{42, 234, 26, 218, 38, 230, 22, 214, 41, 233, 25, 217, 37, 229, 21, 213},
	{170, 106, 154, 90, 166, 102, 150, 86, 169, 105, 153, 89, 165, 101, 149, 85},
}

// quantizer changes pixels to color numbers.
type quantizer[S sample] interface {
	// colors returns the palette: a list of values for each component.
	colors() [][]uint16
	// quantize changes one row. The rows must be in sequence.
	//
	// Parameters: dst gets the color numbers; src holds the pixels.
	quantize(dst, src []S)
}

// newQuantizer selects a quantizer.
//
// Parameters: o are the options; out is the format of the pixels.
func newQuantizer[S sample](o *PaletteOptions, out *OutputFormat) (quantizer[S], error) {
	colors := o.Colors
	if colors == 0 {
		colors = 256
	}
	if o.Dither > DitherNone {
		return nil, UsageError("incorrect dither method")
	}
	if colors > 1<<out.Precision {
		return nil, usageErrorf("a palette cannot have more than %d colors", 1<<out.Precision)
	}
	if out.Components == 3 && !o.OnePass {
		if colors < 8 {
			return nil, UsageError("a palette must have a minimum of 8 colors")
		}
		return newHistogramQuantizer[S](colors, o.Dither, out), nil
	}
	return newCubeQuantizer[S](colors, o.Dither, out)
}

// cubeQuantizer uses a fixed palette with the same number of steps, or almost the same, for each component.
type cubeQuantizer[S sample] struct {
	palette [][]uint16
	index   [][]int // for each component and sample value, the part of the color number
	comps   int
	max     int
	dither  Dither
	row     int // number of the next row
	pattern [][ditherSize][ditherSize]int
	errors  [][]int // errors of the last row for each component, one entry at each end for the pixels outside
}

// newCubeQuantizer makes a cubeQuantizer.
//
// Parameters: colors is the largest number of colors; dither is the dither method; out is the format of the pixels.
func newCubeQuantizer[S sample](colors int, dither Dither, out *OutputFormat) (quantizer[S], error) {
	q := &cubeQuantizer[S]{comps: out.Components, max: 1<<out.Precision - 1, dither: dither}
	if q.comps > 4 {
		return nil, UsageError("a palette is not possible for more than 4 components")
	}
	steps, total := cubeSteps(q.comps, colors, out.ColorSpace == ColorRGB)
	if steps == nil {
		return nil, usageErrorf("%d colors are not sufficient for a palette", colors)
	}
	q.palette = make([][]uint16, q.comps)
	q.index = make([][]int, q.comps)
	size := total
	for i, n := range steps {
		size /= n // distance between two steps of this component
		q.palette[i] = make([]uint16, total)
		for c := range q.palette[i] {
			q.palette[i][c] = uint16((c/size%n*q.max + (n-1)/2) / (n - 1))
		}
		q.index[i] = make([]int, q.max+1)
		step := 0
		for v := range q.index[i] {
			// Go to the next step after the middle between two palette values.
			for v > ((2*step+1)*q.max+n-1)/(2*(n-1)) {
				step++
			}
			q.index[i][v] = step * size
		}
	}
	switch dither {
	case DitherOrdered:
		q.pattern = make([][ditherSize][ditherSize]int, q.comps)
		for i, n := range steps {
			for y, line := range ditherPattern {
				for x, v := range line {
					q.pattern[i][y][x] = (ditherCells - 1 - 2*int(v)) * q.max / (2 * ditherCells * (n - 1))
				}
			}
		}
	case DitherFloydSteinberg:
		q.errors = make([][]int, q.comps)
		for i := range q.errors {
			q.errors[i] = make([]int, out.Width+2)
		}
	}
	return q, nil
}

// cubeSteps selects the number of steps for each component. It returns nil if there are not sufficient colors.
//
// Parameters: comps is the number of components; colors is the largest number of colors; rgb tells that the
// components are red, green and blue. In that case, green gets additional steps first, and blue last.
func cubeSteps(comps, colors int, rgb bool) (steps []int, total int) {
	power := func(base int) int {
		p := 1
		for range comps {
			p *= base
		}
		return p
	}
	root := 1
	for power(root+1) <= colors {
		root++
	}
	if root < 2 {
		return nil, 0
	}
	steps = make([]int, comps)
	for i := range steps {
		steps[i] = root
	}
	total = power(root)
	order := []int{0, 1, 2, 3}
	if rgb {
		order = []int{1, 0, 2}
	}
	for changed := true; changed; {
		changed = false
		for _, i := range order[:comps] {
			more := total / steps[i] * (steps[i] + 1)
			if more > colors {
				break
			}
			steps[i]++
			total = more
			changed = true
		}
	}
	return steps, total
}

// colors implements quantizer.
func (q *cubeQuantizer[S]) colors() [][]uint16 { return q.palette }

// quantize implements quantizer.
func (q *cubeQuantizer[S]) quantize(dst, src []S) {
	clear(dst)
	for i := range q.comps {
		switch q.dither {
		case DitherOrdered:
			q.ordered(dst, src[i:], i)
		case DitherFloydSteinberg:
			q.spread(dst, src[i:], i)
		default:
			index := q.index[i]
			for x := range dst {
				dst[x] += S(index[src[i+x*q.comps]])
			}
		}
	}
	q.row++
}

// ordered adds one component to the color numbers of a row with ordered dither.
//
// Parameters: dst holds the color numbers; src starts with the first sample of the component; i is the component.
func (q *cubeQuantizer[S]) ordered(dst, src []S, i int) {
	index, pattern := q.index[i], &q.pattern[i][q.row%ditherSize]
	for x := range dst {
		v := int(src[x*q.comps]) + pattern[x%ditherSize]
		dst[x] += S(index[min(max(v, 0), q.max)])
	}
}

// spread adds one component to the color numbers of a row with Floyd-Steinberg dither. The direction changes after
// each row.
//
// Parameters: dst holds the color numbers; src starts with the first sample of the component; i is the component.
func (q *cubeQuantizer[S]) spread(dst, src []S, i int) {
	index, palette, errors := q.index[i], q.palette[i], q.errors[i]
	x, dir := 0, 1
	if q.row&1 != 0 {
		x, dir = len(dst)-1, -1
	}
	cur, below, previous := 0, 0, 0 // errors for the next pixel, and for two pixels of the next row
	for range dst {
		// errors[x+1] belongs to the pixel x. The entry of the pixel before it is not necessary anymore.
		cur = (cur + errors[x+1] + 8) >> 4
		v := min(max(cur+int(src[x*q.comps]), 0), q.max)
		code := index[v]
		dst[x] += S(code)
		e := v - int(palette[code])
		errors[x+1-dir] = previous + 3*e
		previous = below + 5*e
		below = e
		cur = 7 * e
		x += dir
	}
	errors[x+1-dir] = previous
}
