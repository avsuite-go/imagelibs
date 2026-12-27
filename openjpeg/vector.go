// Use of this source code is governed by the BSD license in the LICENSE file.

package openjpeg

import "math"

// The functions in this file do an operation on all elements of slices with the same
// length. The version with vector instructions does the first elements, and the loops
// do the elements that remain. The explicit conversions to float32 prevent the
// compiler from the use of multiply-add instructions, which have a different rounding.

// subQuarter does dst -= (a+b+2)/4, rounded down.
//
// Parameters:
//   - dst: the coefficients to change.
//   - a, b: their neighbours.
func subQuarter(dst []int32, a, b []int32) {
	a, b = a[:len(dst)], b[:len(dst)]
	for i := subQuarterVector(dst, a, b); i < len(dst); i++ {
		dst[i] -= (a[i] + b[i] + 2) >> 2
	}
}

// addQuarter does dst += (a+b+2)/4, rounded down.
//
// Parameters:
//   - dst: the coefficients to change.
//   - a, b: their neighbours.
func addQuarter(dst []int32, a, b []int32) {
	a, b = a[:len(dst)], b[:len(dst)]
	for i := addQuarterVector(dst, a, b); i < len(dst); i++ {
		dst[i] += (a[i] + b[i] + 2) >> 2
	}
}

// subHalf does dst -= (a+b)/2, rounded down.
//
// Parameters:
//   - dst: the coefficients to change.
//   - a, b: their neighbours.
func subHalf(dst []int32, a, b []int32) {
	a, b = a[:len(dst)], b[:len(dst)]
	for i := subHalfVector(dst, a, b); i < len(dst); i++ {
		dst[i] -= (a[i] + b[i]) >> 1
	}
}

// addHalf does dst += (a+b)/2, rounded down.
//
// Parameters:
//   - dst: the coefficients to change.
//   - a, b: their neighbours.
func addHalf(dst []int32, a, b []int32) {
	a, b = a[:len(dst)], b[:len(dst)]
	for i := addHalfVector(dst, a, b); i < len(dst); i++ {
		dst[i] += (a[i] + b[i]) >> 1
	}
}

// addScaled does dst += (a+b)*c.
//
// Parameters:
//   - dst: the coefficients to change.
//   - a, b: their neighbours.
//   - c: the factor.
func addScaled(dst []float32, a, b []float32, c float32) {
	a, b = a[:len(dst)], b[:len(dst)]
	for i := addScaledVector(dst, a, b, c); i < len(dst); i++ {
		dst[i] += float32((a[i] + b[i]) * c)
	}
}

// multiply does dst *= c.
//
// Parameters:
//   - dst: the coefficients to change.
//   - c: the factor.
func multiply(dst []float32, c float32) {
	for i := multiplyVector(dst, c); i < len(dst); i++ {
		dst[i] *= c
	}
}

// halve does dst = src/2, rounded to zero.
//
// Parameters:
//   - dst: the result.
//   - src: the values.
func halve(dst []int32, src []int32) {
	src = src[:len(dst)]
	for i := halveVector(dst, src); i < len(dst); i++ {
		dst[i] = src[i] / 2
	}
}

// dequantize does dst = src*step.
//
// Parameters:
//   - dst: the result.
//   - src: the values.
//   - step: the factor.
func dequantize(dst []float32, src []int32, step float32) {
	src = src[:len(dst)]
	for i := dequantizeVector(dst, src, step); i < len(dst); i++ {
		dst[i] = float32(src[i]) * step
	}
}

// toFloat does dst = src.
//
// Parameters:
//   - dst: the result.
//   - src: the values.
func toFloat(dst []float32, src []int32) {
	src = src[:len(dst)]
	for i := toFloatVector(dst, src); i < len(dst); i++ {
		dst[i] = float32(src[i])
	}
}

// addClamp does dst = src+shift, limited to a range.
//
// Parameters:
//   - dst: the result.
//   - src: the values.
//   - shift: the number to add.
//   - lo, hi: the range.
func addClamp(dst []int32, src []int32, shift int32, lo, hi int32) {
	src = src[:len(dst)]
	for i := addClampVector(dst, src, shift, lo, hi); i < len(dst); i++ {
		dst[i] = min(max(src[i]+shift, lo), hi)
	}
}

// rctForward does the reversible component transform.
//
// Parameters:
//   - c0, c1, c2: the samples of the 3 components.
func rctForward(c0, c1, c2 []int32) {
	c1, c2 = c1[:len(c0)], c2[:len(c0)]
	for i := rctForwardVector(c0, c1, c2); i < len(c0); i++ {
		r, g, b := c0[i], c1[i], c2[i]
		c0[i] = (r + g*2 + b) >> 2
		c1[i] = b - g
		c2[i] = r - g
	}
}

// rctInverse does the opposite of rctForward.
//
// Parameters:
//   - c0, c1, c2: the samples of the 3 components.
func rctInverse(c0, c1, c2 []int32) {
	c1, c2 = c1[:len(c0)], c2[:len(c0)]
	for i := rctInverseVector(c0, c1, c2); i < len(c0); i++ {
		y, u, v := c0[i], c1[i], c2[i]
		g := y - (u+v)>>2
		c0[i] = v + g
		c1[i] = g
		c2[i] = u + g
	}
}

// ictForward does the irreversible component transform.
//
// Parameters:
//   - c0, c1, c2: the samples of the 3 components.
func ictForward(c0, c1, c2 []float32) {
	c1, c2 = c1[:len(c0)], c2[:len(c0)]
	for i := ictForwardVector(c0, c1, c2); i < len(c0); i++ {
		r, g, b := c0[i], c1[i], c2[i]
		c0[i] = float32(0.299*r) + float32(0.587*g) + float32(0.114*b)
		c1[i] = float32(-0.16875*r) - float32(0.331260*g) + float32(0.5*b)
		c2[i] = float32(0.5*r) - float32(0.41869*g) - float32(0.08131*b)
	}
}

// ictInverse does the opposite of ictForward.
//
// Parameters:
//   - c0, c1, c2: the samples of the 3 components.
func ictInverse(c0, c1, c2 []float32) {
	c1, c2 = c1[:len(c0)], c2[:len(c0)]
	for i := ictInverseVector(c0, c1, c2); i < len(c0); i++ {
		y, u, v := c0[i], c1[i], c2[i]
		c0[i] = y + float32(v*1.402)
		c1[i] = y - float32(u*0.34413) - float32(v*0.71414)
		c2[i] = y + float32(u*1.772)
	}
}

// maxVectorRound is the largest magnitude that roundClampVector can round.
const maxVectorRound = 1 << 22

// roundClamp does dst = round(src)+shift, limited to a range. Halves go to the nearest
// even number. NaN gives the lower limit.
//
// Parameters:
//   - dst: the result.
//   - src: the values.
//   - shift: the number to add.
//   - lo, hi: the range.
func roundClamp(dst []int32, src []float32, shift, lo, hi int32) {
	src = src[:len(dst)]
	i := 0
	first, last := int64(lo)-int64(shift), int64(hi)-int64(shift)
	if first >= -maxVectorRound && last <= maxVectorRound {
		i = roundClampVector(dst, src, shift, float32(first), float32(last))
	}
	for ; i < len(dst); i++ {
		switch v := src[i]; {
		case v > math.MaxInt32:
			dst[i] = hi
		case v >= math.MinInt32:
			dst[i] = int32(min(max(int64(math.RoundToEven(float64(v)))+int64(shift), int64(lo)), int64(hi)))
		default:
			dst[i] = lo
		}
	}
}
