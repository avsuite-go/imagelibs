// Copyright (c) 2002-2014, Universite catholique de Louvain (UCL), Belgium
// Copyright (c) 2002-2014, Professor Benoit Macq
// Copyright (c) 2001-2003, David Janssens
// Copyright (c) 2002-2003, Yannick Verschueren
// Copyright (c) 2003-2007, Francois-Olivier Devaux
// Copyright (c) 2003-2014, Antonin Descampe
// Copyright (c) 2005, Herve Drolon, FreeImage Team
// Copyright (c) 2007, Jonathan Ballard <dzonatas@dzonux.net>
// Copyright (c) 2007, Callum Lerwick <seg@haxxed.com>
// Copyright (c) 2017, IntoPIX SA <support@intopix.com>
// Use of this source code is governed by the BSD license in the LICENSE file.
//
// Ported from OpenJPEG 2.5.4: src/lib/openjp2/dwt.c

package openjpeg

import "iter"

// sample is the type of the coefficients: int32 for the reversible transform and
// float32 for the irreversible transform.
type sample interface{ int32 | float32 }

// A wavelet is a list of lifting steps. A row or a column of a picture has low and
// high coefficients in turn. A step changes all the low or all the high coefficients,
// each one with its two neighbours. At the ends, the signal is mirrored.
type wavelet[T sample] struct {
	forward, inverse []liftStep[T]
	// margin is the number of low and high coefficients on each side of an area that
	// can change the samples in the area.
	margin int
	// single is the special operation for a signal of one high coefficient, if there
	// is one.
	singleForward, singleInverse func(T) T
}

// liftStep is one step.
type liftStep[T sample] struct {
	high bool // The step changes the high coefficients.
	// lift changes dst with the neighbours a and b. If it is nil, the step is a
	// scale operation.
	lift  func(dst, a, b []T)
	scale func(dst []T)
}

// wavelet53 is the reversible transform.
var wavelet53 = &wavelet[int32]{
	forward: []liftStep[int32]{
		{high: true, lift: subHalf},
		{high: false, lift: addQuarter},
	},
	inverse: []liftStep[int32]{
		{high: false, lift: subQuarter},
		{high: true, lift: addHalf},
	},
	margin:        1,
	singleForward: func(v int32) int32 { return v * 2 },
	singleInverse: func(v int32) int32 { return v / 2 },
}

// Lifting constants of the irreversible transform.
const (
	alpha97  float32 = -1.586134342
	beta97   float32 = -0.052980118
	gamma97  float32 = 0.882911075
	delta97  float32 = 0.443506852
	lowGain  float32 = 1.230174105
	highGain float32 = 1.625732422 // 2/1.230174105. The bands have no gain in the decoder.
)

// invLowGain is 1/lowGain, with the rounding of the C library.
var invLowGain = float32(1 / 1.230174105)

// wavelet97 is the irreversible transform.
var wavelet97 = &wavelet[float32]{
	forward: []liftStep[float32]{
		liftScaled(true, alpha97), liftScaled(false, beta97),
		liftScaled(true, gamma97), liftScaled(false, delta97),
		scaleBy(true, lowGain), scaleBy(false, invLowGain),
	},
	inverse: []liftStep[float32]{
		scaleBy(false, lowGain), scaleBy(true, highGain),
		liftScaled(false, -delta97), liftScaled(true, -gamma97),
		liftScaled(false, -beta97), liftScaled(true, -alpha97),
	},
	margin: 2,
}

// liftScaled makes a step that adds the sum of the neighbours multiplied by a factor.
//
// Parameters:
//   - high: the step changes the high coefficients.
//   - c: the factor.
func liftScaled(high bool, c float32) liftStep[float32] {
	return liftStep[float32]{high: high, lift: func(dst, a, b []float32) { addScaled(dst, a, b, c) }}
}

// scaleBy makes a step that multiplies the coefficients by a factor.
//
// Parameters:
//   - high: the step changes the high coefficients.
//   - c: the factor.
func scaleBy(high bool, c float32) liftStep[float32] {
	return liftStep[float32]{high: high, scale: func(dst []float32) { multiply(dst, c) }}
}

// split gives the number of low and high coefficients of a signal.
//
// Parameters:
//   - n: length of the signal.
//   - odd: the signal starts at an odd position, with a high coefficient.
func split(n int, odd bool) (low, high int) {
	if odd {
		return n / 2, n - n/2
	}
	return n - n/2, n / 2
}

// run does all the steps on lines of samples. For a horizontal transform, a line is
// one row with the low coefficients first, and the steps go along the line. For a
// vertical transform, the steps combine full lines.
//
// Parameters:
//   - steps: the steps.
//   - n: length of the signal, 2 or more.
//   - odd: the signal starts with a high coefficient.
//   - apply: does a step on some coefficients of the signal. The coefficients to
//     change start at dst, the neighbours start at a and b, and count is the number
//     of coefficients. All positions count from the first low or high coefficient.
func (w *wavelet[T]) run(steps []liftStep[T], n int, odd bool, apply func(s *liftStep[T], dst, a, b, count int)) {
	low, high := split(n, odd)
	for i := range steps {
		s := &steps[i]
		count, others := low, high
		if s.high {
			count, others = high, low
		}
		if s.lift == nil {
			apply(s, 0, 0, 0, count)
			continue
		}
		// The neighbours of coefficient k are k-1 and k if the signal starts with
		// this kind of coefficient, and k and k+1 if not.
		first, before := 0, 0
		if s.high == odd {
			first, before = 1, 1
			apply(s, 0, 0, 0, 1)
		}
		last := min(count, others+before-1)
		if last > first {
			apply(s, first, first-before, first-before+1, last-first)
		}
		if last < count && last >= first {
			apply(s, last, others-1, others-1, 1)
		}
	}
}

// transformRow does the steps on one row. The low coefficients are first in the row.
//
// Parameters:
//   - steps: the steps.
//   - row: the row, with 2 samples or more.
//   - odd: the signal starts with a high coefficient.
func (w *wavelet[T]) transformRow(steps []liftStep[T], row []T, odd bool) {
	numLow, _ := split(len(row), odd)
	low, high := row[:numLow], row[numLow:]
	w.run(steps, len(row), odd, func(s *liftStep[T], dst, a, b, count int) {
		to, from := low, high
		if s.high {
			to, from = high, low
		}
		if s.lift == nil {
			s.scale(to)
			return
		}
		s.lift(to[dst:dst+count], from[a:a+count], from[b:b+count])
	})
}

// transformColumns does the steps on a group of columns. The rows with the low
// coefficients are first.
//
// Parameters:
//   - steps: the steps.
//   - buf: the columns, as rows of width samples.
//   - n: number of rows, 2 or more.
//   - odd: the signal starts with a high coefficient.
//   - width: number of columns.
func (w *wavelet[T]) transformColumns(steps []liftStep[T], buf []T, n int, odd bool, width int) {
	numLow, _ := split(n, odd)
	low, high := buf[:numLow*width], buf[numLow*width:n*width]
	w.run(steps, n, odd, func(s *liftStep[T], dst, a, b, count int) {
		to, from := low, high
		if s.high {
			to, from = high, low
		}
		if s.lift == nil {
			s.scale(to)
			return
		}
		dst, a, b, count = dst*width, a*width, b*width, count*width
		s.lift(to[dst:dst+count], from[a:a+count], from[b:b+count])
	})
}

// columnGroup is the number of columns that the vertical transform does together. The
// group has a copy in a small buffer, so that it stays in the cache.
const columnGroup = 32

// plane is a rectangle of samples.
type plane[T any] struct {
	data   []T
	stride int // Distance between two rows.
	rect       // Position of the samples.
}

// newPlane makes a plane.
//
// Parameters:
//   - r: position of the samples.
func newPlane[T any](r rect) plane[T] {
	if r.empty() {
		return plane[T]{rect: r}
	}
	return plane[T]{data: make([]T, r.width()*r.height()), stride: r.width(), rect: r}
}

// row gives one row.
//
// Parameters:
//   - y: number of the row, from 0.
func (p *plane[T]) row(y int) []T { return p.data[y*p.stride:][:p.width()] }

// part gives a plane that uses a part of the samples.
//
// Parameters:
//   - x, y: position of the first sample, from 0.
//   - r: position that the new plane has. This also gives its size.
func (p *plane[T]) part(x, y int, r rect) plane[T] {
	if r.empty() {
		return plane[T]{rect: r}
	}
	return plane[T]{data: p.data[y*p.stride+x:], stride: p.stride, rect: r}
}

// transform2D does the wavelet transform for one level.
type transform2D[T sample] struct {
	*wavelet[T]
	plane[T]
	workers int
}

// inverse2D joins the 4 bands in a plane. The low band is at the top left.
func (t transform2D[T]) inverse2D() {
	w, h := t.width(), t.height()
	oddX, oddY := t.x0&1 != 0, t.y0&1 != 0
	parallel(t.workers, h, 32, func(rows iter.Seq[int]) {
		buf := make([]T, w)
		for y := range rows {
			row := t.row(y)
			if w == 1 {
				if oddX && t.singleInverse != nil {
					row[0] = t.singleInverse(row[0])
				}
				continue
			}
			copy(buf, row)
			t.transformRow(t.wavelet.inverse, buf, oddX)
			interleave(row, buf, oddX)
		}
	})
	t.columns(func(x, width int, buf []T) {
		numLow, _ := split(h, oddY)
		if h == 1 {
			if row := t.row(0)[x : x+width]; oddY && t.singleInverse != nil {
				for i := range row {
					row[i] = t.singleInverse(row[i])
				}
			}
			return
		}
		for y := range h {
			copy(buf[y*width:(y+1)*width], t.data[y*t.stride+x:])
		}
		t.transformColumns(t.wavelet.inverse, buf, h, oddY, width)
		for y := range h {
			copy(t.data[y*t.stride+x:][:width], buf[bandPosition(y, numLow, oddY)*width:])
		}
	})
}

// forward2D separates a plane into 4 bands. The low band is at the top left.
func (t transform2D[T]) forward2D() {
	if t.empty() {
		return
	}
	w, h := t.width(), t.height()
	oddX, oddY := t.x0&1 != 0, t.y0&1 != 0
	t.columns(func(x, width int, buf []T) {
		numLow, _ := split(h, oddY)
		if h == 1 {
			if row := t.row(0)[x : x+width]; oddY && t.singleForward != nil {
				for i := range row {
					row[i] = t.singleForward(row[i])
				}
			}
			return
		}
		for y := range h {
			copy(buf[bandPosition(y, numLow, oddY)*width:][:width], t.data[y*t.stride+x:])
		}
		t.transformColumns(t.wavelet.forward, buf, h, oddY, width)
		for y := range h {
			copy(t.data[y*t.stride+x:][:width], buf[y*width:])
		}
	})
	parallel(t.workers, h, 32, func(rows iter.Seq[int]) {
		buf := make([]T, w)
		for y := range rows {
			row := t.row(y)
			if w == 1 {
				if oddX && t.singleForward != nil {
					row[0] = t.singleForward(row[0])
				}
				continue
			}
			deinterleave(buf, row, oddX)
			t.transformRow(t.wavelet.forward, buf, oddX)
			copy(row, buf)
		}
	})
}

// columns calls a function for each group of columns.
//
// Parameters:
//   - f: the function. It gets the first column, the number of columns, and a buffer
//     with space for all the samples of the group.
func (t transform2D[T]) columns(f func(x, width int, buf []T)) {
	w, h := t.width(), t.height()
	parallel(t.workers, ceilDiv(w, columnGroup), 1, func(groups iter.Seq[int]) {
		buf := make([]T, min(w, columnGroup)*h)
		for g := range groups {
			x := g * columnGroup
			f(x, min(columnGroup, w-x), buf)
		}
	})
}

// bandPosition finds a sample in a signal with the low coefficients first.
//
// Parameters:
//   - i: position in the signal.
//   - numLow: number of low coefficients.
//   - odd: the signal starts with a high coefficient.
func bandPosition(i, numLow int, odd bool) int {
	if (i&1 != 0) != odd {
		return numLow + i/2
	}
	return i / 2
}

// interleave puts the low and the high coefficients in turn.
//
// Parameters:
//   - dst: the result.
//   - src: the low coefficients, then the high coefficients.
//   - odd: the result starts with a high coefficient.
func interleave[T sample](dst, src []T, odd bool) {
	numLow, _ := split(len(src), odd)
	first, second := src[:numLow], src[numLow:]
	if odd {
		first, second = second, first
	}
	// The signal starts with an element of first. It can have one element more.
	first = first[:len(first):len(first)]
	dst = dst[:len(src)]
	for i, v := range second {
		d := dst[2*i : 2*i+2 : 2*i+2]
		d[0], d[1] = first[i], v
	}
	if len(first) > len(second) {
		dst[len(dst)-1] = first[len(first)-1]
	}
}

// deinterleave is the opposite of interleave.
//
// Parameters:
//   - dst: the low coefficients, then the high coefficients.
//   - src: the signal.
//   - odd: the signal starts with a high coefficient.
func deinterleave[T sample](dst, src []T, odd bool) {
	numLow, _ := split(len(src), odd)
	first, second := dst[:numLow], dst[numLow:len(src)]
	if odd {
		first, second = second, first
	}
	for i := range second {
		s := src[2*i : 2*i+2 : 2*i+2]
		first[i], second[i] = s[0], s[1]
	}
	if len(first) > len(second) {
		first[len(first)-1] = src[len(src)-1]
	}
}

// Norms of the bands of the two transforms for each level.
var (
	norms53 = [4][]float64{
		{1.000, 1.500, 2.750, 5.375, 10.68, 21.34, 42.67, 85.33, 170.7, 341.3},
		{1.038, 1.592, 2.919, 5.703, 11.33, 22.64, 45.25, 90.48, 180.9},
		{1.038, 1.592, 2.919, 5.703, 11.33, 22.64, 45.25, 90.48, 180.9},
		{.7186, .9218, 1.586, 3.043, 6.019, 12.01, 24.00, 47.97, 95.93},
	}
	norms97 = [4][]float64{
		{1.000, 1.965, 4.177, 8.403, 16.90, 33.84, 67.69, 135.3, 270.6, 540.9},
		{2.022, 3.989, 8.355, 17.04, 34.27, 68.63, 137.3, 274.6, 549.0},
		{2.022, 3.989, 8.355, 17.04, 34.27, 68.63, 137.3, 274.6, 549.0},
		{2.080, 3.865, 8.307, 17.18, 34.71, 69.59, 139.3, 278.6, 557.2},
	}
)

// bandNorm gives the norm of a band.
//
// Parameters:
//   - reversible: selects the transform.
//   - level: number of decomposition levels.
//   - num: the band number.
func bandNorm(reversible bool, level, num int) float64 {
	n := norms97[num]
	if reversible {
		n = norms53[num]
	}
	return n[min(level, len(n)-1)]
}
