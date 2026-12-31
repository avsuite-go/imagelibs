// Ported from libass 0.17.5: ass_blur.c and c_blur.c.
// Copyright (C) 2014-2016 Vabishchevich Nikolay <vabnick@gmail.com>

package raster

import (
	"math"

	"github.com/avsuite-go/imagelibs/ass/internal/cmath"
)

// The Gaussian blur makes the picture smaller by a power of 2, applies a filter with
// 9 to 17 coefficients, and then makes the picture larger again. The filter comes
// from the solution of a least squares problem, which makes the result of all steps
// similar to an ideal filter.

// plane is a picture with values from 0 to 0x4000.
type plane struct {
	width, height int
	pix           []int16
}

// newPlane returns an empty plane.
func newPlane(width, height int) *plane { return &plane{width, height, make([]int16, width*height)} }

// row returns a row, or zero if there is no such row.
//
// Parameters:
//   - y: the number of the row.
//   - zero: an empty row.
func (p *plane) row(y int, zero []int16) []int16 {
	if y < 0 || y >= p.height {
		return zero[:p.width]
	}
	return p.pix[y*p.width:][:p.width]
}

// shrinkPixel is the filter with the weights 1, 5, 10, 10, 5 and 1.
func shrinkPixel(a, b, c, d, e, f int16) int16 {
	r := (int32(a) + int32(b) + int32(e) + int32(f)) >> 1
	r = (r + int32(c) + int32(d)) >> 1
	r = (r + int32(b) + int32(e)) >> 1
	return int16((r + int32(c) + int32(d) + 2) >> 2)
}

// expandPixel gives two pixels. It has the filters with the weights 5, 10, 1 and 1,
// 10, 5.
func expandPixel(a, b, c int16) (int16, int16) {
	r := (uint16(a+c)>>1 + uint16(b)) >> 1
	return int16((uint16(r+uint16(a))>>1 + uint16(b) + 1) >> 1), int16((uint16(r+uint16(c))>>1 + uint16(b) + 1) >> 1)
}

// margin is the number of empty pixels on each side of a row in a filter.
const margin = 8

// pad copies a row between empty pixels.
//
// Parameters:
//   - padded: receives the row.
//   - row: the row.
func pad(padded, row []int16) { copy(padded[margin:], row) }

// shrinkRows makes the height smaller.
func (p *plane) shrinkRows() *plane {
	q, zero := newPlane(p.width, (p.height+5)>>1), make([]int16, p.width)
	for y := range q.height {
		var rows [6][]int16
		for i := range rows {
			rows[i] = p.row(2*y-4+i, zero)
		}
		a, b, c, d, e, f := rows[0], rows[1], rows[2], rows[3], rows[4], rows[5]
		for x, out := 0, q.pix[y*q.width:][:q.width]; x < len(out); x++ {
			out[x] = shrinkPixel(a[x], b[x], c[x], d[x], e[x], f[x])
		}
	}
	return q
}

// shrinkColumns makes the width smaller.
func (p *plane) shrinkColumns() *plane {
	q, padded := newPlane((p.width+5)>>1, p.height), make([]int16, p.width+2*margin)
	for y := range q.height {
		pad(padded, p.row(y, nil))
		for x, out := 0, q.pix[y*q.width:][:q.width]; x < len(out); x++ {
			s := padded[margin-4+2*x:][:6]
			out[x] = shrinkPixel(s[0], s[1], s[2], s[3], s[4], s[5])
		}
	}
	return q
}

// expandRows makes the height larger.
func (p *plane) expandRows() *plane {
	q, zero := newPlane(p.width, 2*p.height+4), make([]int16, p.width)
	for y := range p.height + 2 {
		a, b, c := p.row(y-2, zero), p.row(y-1, zero), p.row(y, zero)
		first, second := q.pix[2*y*q.width:][:q.width], q.pix[(2*y+1)*q.width:][:q.width]
		for x := range first {
			first[x], second[x] = expandPixel(a[x], b[x], c[x])
		}
	}
	return q
}

// expandColumns makes the width larger.
func (p *plane) expandColumns() *plane {
	q, padded := newPlane(2*p.width+4, p.height), make([]int16, p.width+2*margin)
	for y := range q.height {
		pad(padded, p.row(y, nil))
		out := q.pix[y*q.width:][:q.width]
		for x := range p.width + 2 {
			s, o := padded[margin-2+x:][:3], out[2*x:][:2]
			o[0], o[1] = expandPixel(s[0], s[1], s[2])
		}
	}
	return q
}

// accumulate adds the products of a coefficient and the differences between two
// pixels and the center.
func accumulate(sums []int32, first, second, center []int16, coefficient int16) {
	first, second, center = first[:len(sums)], second[:len(sums)], center[:len(sums)]
	for x := range sums {
		c := center[x]
		sums[x] += (int32(first[x]-c) + int32(second[x]-c)) * int32(coefficient)
	}
}

// finish writes the result of a filter.
//
// Parameters:
//   - out: receives the row.
//   - center: the pixels in the center of the filter.
//   - sums: the sums. The function prepares them for the next row.
func finish(out, center []int16, sums []int32) {
	out, center = out[:len(sums)], center[:len(sums)]
	for x, sum := range sums {
		out[x] = center[x] + int16(sum>>16)
		sums[x] = rounding
	}
}

// rounding is the start value of a sum in a filter.
const rounding = 0x8000

// newSums returns a row of sums.
func newSums(width int) []int32 {
	sums := make([]int32, width)
	for i := range sums {
		sums[i] = rounding
	}
	return sums
}

// filterRows applies a filter in the vertical direction.
func (p *plane) filterRows(coefficients []int16) *plane {
	n := len(coefficients)
	q, zero, sums := newPlane(p.width, p.height+2*n), make([]int16, p.width), newSums(p.width)
	for y := range q.height {
		center := p.row(y-n, zero)
		for i := n; i > 0; i-- {
			accumulate(sums, p.row(y-n-i, zero), p.row(y-n+i, zero), center, coefficients[i-1])
		}
		finish(q.pix[y*q.width:], center, sums)
	}
	return q
}

// filterColumns applies a filter in the horizontal direction.
func (p *plane) filterColumns(coefficients []int16) *plane {
	n := len(coefficients)
	q := newPlane(p.width+2*n, p.height)
	padded, sums := make([]int16, p.width+4*n), newSums(q.width)
	for y := range q.height {
		copy(padded[2*n:], p.row(y, nil))
		center := padded[n:]
		for i := n; i > 0; i-- {
			accumulate(sums, padded[n-i:], padded[n+i:], center, coefficients[i-1])
		}
		finish(q.pix[y*q.width:], center, sums)
	}
	return q
}

// gauss calculates the values of a Gaussian function for 0, 1, 2 and so on.
//
// Parameters:
//   - values: receives the values.
//   - variance: the square of the standard deviation.
func gauss(values []float64, variance float64) {
	alpha := 0.5 / variance
	factor := cmath.Exp(-alpha)
	square := factor * factor
	values[0] = math.Sqrt(alpha / math.Pi)
	values[1] = values[0] * factor
	for i := 2; i < len(values); i++ {
		factor *= square
		values[i] = values[i-1] * factor
	}
}

// convolve applies a symmetrical filter to a symmetrical function.
//
// Parameters:
//   - values: the values of the function for 0, 1, 2 and so on. The function changes
//     them. There must be 3 more values than the results.
//   - kernel: the coefficients of the filter.
func convolve(values []float64, kernel *[4]float64) {
	previous := [3]float64{values[1], values[2], values[3]}
	for i := range len(values) - 3 {
		sum := float64(values[i] * kernel[0])
		for k, p := range previous {
			sum += float64((p + values[i+k+1]) * kernel[k+1])
		}
		previous = [3]float64{values[i], previous[0], previous[1]}
		values[i] = sum
	}
}

// maxRadius is the largest number of coefficients on one side of a filter.
const maxRadius = 8

// invert replaces a symmetrical matrix with its inverse.
//
// Parameters:
//   - n: the size of the matrix.
func invert(m *[maxRadius][maxRadius]float64, n int) {
	for k := range n {
		z := 1 / m[k][k]
		m[k][k] = 1
		for i := range n {
			if i == k {
				continue
			}
			factor := m[i][k] * z
			m[i][k] = 0
			for j := range n {
				m[i][j] -= float64(m[k][j] * factor)
			}
		}
		for j := range n {
			m[k][j] *= z
		}
	}
}

// solve finds the coefficients of the filter.
//
// Parameters:
//   - n: the number of coefficients on one side.
//   - variance: the square of the standard deviation of the complete blur.
//   - scale: the square of the factor that makes the picture smaller.
func solve(n int, variance, scale float64) (result [maxRadius]float64) {
	const w = 12096.0
	horner := func(a, b, c, d float64) float64 {
		return float64((float64((float64(a*scale)+b)*scale)+c)*scale) + d
	}
	kernel := [4]float64{
		horner(3280/w, 1092/w, 2520/w, 5204/w), horner(-2460/w, -273/w, -210/w, 2943/w),
		horner(984/w, -546/w, -924/w, 486/w), horner(-164/w, 273/w, -126/w, 17/w),
	}
	var matrix [17]float64
	copy(matrix[:], kernel[:])
	convolve(matrix[:7+3], &kernel)
	var vector [maxRadius + 4]float64
	gauss(vector[:n+4], variance*scale)
	convolve(vector[:n+4], &kernel)

	var m [maxRadius][maxRadius]float64
	for i := range n {
		m[i][i] = matrix[2*i+2] + float64(3*matrix[0]) - float64(4*matrix[i+1])
		for j := i + 1; j < n; j++ {
			m[i][j] = matrix[i+j+2] + matrix[j-i] + float64(2*(matrix[0]-matrix[i+1]-matrix[j+1]))
			m[j][i] = m[i][j]
		}
	}
	invert(&m, n)
	for i := range n {
		for j := range n {
			result[i] += float64(m[i][j] * (matrix[0] - matrix[j+1] - vector[0] + vector[j+1]))
		}
		result[i] = max(0, result[i])
	}
	return result
}

// gaussian is a blur in one direction.
type gaussian struct {
	level        int // The number of times to divide the size by 2.
	coefficients []int16
}

// newGaussian finds the blur for a square of the standard deviation.
func newGaussian(variance float64) gaussian {
	radius, level := 4, 0
	var c [maxRadius]float64
	if variance < 0.5 {
		c[1] = 0.085 * variance * variance * variance
		c[0] = float64(0.5*variance) - float64(4*c[1])
	} else {
		var fraction float64
		fraction, level = math.Frexp(math.Sqrt(float64(0.11569*variance) + 0.20591047))
		scale := math.Ldexp(1, -2*level)
		radius = max(8-int((10.1525+float64(0.8335*scale))*(1-fraction)), 4)
		c = solve(radius, variance, scale)
	}
	g := gaussian{level, make([]int16, radius)}
	for i := range g.coefficients {
		g.coefficients[i] = int16(int(float64(0x10000*c[i]) + 0.5))
	}
	return g
}

// extent returns the size of the result.
//
// Parameters:
//   - size: the size of the picture.
func (g gaussian) extent(size int) int {
	return (size+(2*len(g.coefficients)+9)<<g.level-5)&^(1<<g.level-1) - 4
}

// offset returns the number of pixels that the blur adds before the picture.
func (g gaussian) offset() int { return (len(g.coefficients)+4)<<g.level - 4 }

// dither has the values that hide the steps between two levels.
var dither = [2][2]int16{{8, 40}, {56, 24}}

// GaussianBlur makes the bitmap less sharp.
//
// Parameters:
//   - varianceX, varianceY: the squares of the standard deviations in pixels.
func (b *Bitmap) GaussianBlur(varianceX, varianceY float64) {
	blurX := newGaussian(varianceX)
	blurY := blurX
	if varianceY != varianceX {
		blurY = newGaussian(varianceY)
	}
	width, height := blurX.extent(b.Width), blurY.extent(b.Height)
	if int64(width+7)&^7*int64(height) > MaxSize {
		return
	}
	p := newPlane(b.Width, b.Height)
	for i, v := range b.Pix {
		p.pix[i] = int16((uint16(v)<<7 | uint16(v)>>1 + 1) >> 1)
	}
	for range blurY.level {
		p = p.shrinkRows()
	}
	for range blurX.level {
		p = p.shrinkColumns()
	}
	p = p.filterColumns(blurX.coefficients).filterRows(blurY.coefficients)
	for range blurX.level {
		p = p.expandColumns()
	}
	for range blurY.level {
		p = p.expandRows()
	}

	*b = *NewBitmap(b.Left-blurX.offset(), b.Top-blurY.offset(), p.width, p.height)
	for y := range b.Height {
		in, noise := p.pix[y*p.width:][:p.width], &dither[y&1]
		for x, out := 0, b.row(y); x < len(out); x++ {
			out[x] = byte(uint16(in[x]-in[x]>>8+noise[x&1]) >> 6)
		}
	}
}
