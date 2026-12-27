// Use of this source code is governed by the BSD license in the LICENSE file.

//go:build goexperiment.simd

package openjpeg

import "simd"

// The functions in this file are the versions of the functions in vector.go with
// vector instructions. The result is the number of elements that are done.

// subQuarterVector does dst -= (a+b+2)/4, rounded down, for full vectors.
//
// Parameters:
//   - dst: the coefficients to change.
//   - a, b: their neighbours.
func subQuarterVector(dst []int32, a, b []int32) int {
	two := simd.BroadcastInt32s(2)
	n := two.Len()
	a, b = a[:len(dst)], b[:len(dst)]
	i := 0
	for ; i+n <= len(dst); i += n {
		sum := simd.LoadInt32s(a[i:]).Add(simd.LoadInt32s(b[i:])).Add(two)
		simd.LoadInt32s(dst[i:]).Sub(sum.ShiftAllRight(2)).Store(dst[i:])
	}
	return i
}

// addQuarterVector does dst += (a+b+2)/4, rounded down, for full vectors.
//
// Parameters:
//   - dst: the coefficients to change.
//   - a, b: their neighbours.
func addQuarterVector(dst []int32, a, b []int32) int {
	two := simd.BroadcastInt32s(2)
	n := two.Len()
	a, b = a[:len(dst)], b[:len(dst)]
	i := 0
	for ; i+n <= len(dst); i += n {
		sum := simd.LoadInt32s(a[i:]).Add(simd.LoadInt32s(b[i:])).Add(two)
		simd.LoadInt32s(dst[i:]).Add(sum.ShiftAllRight(2)).Store(dst[i:])
	}
	return i
}

// subHalfVector does dst -= (a+b)/2, rounded down, for full vectors.
//
// Parameters:
//   - dst: the coefficients to change.
//   - a, b: their neighbours.
func subHalfVector(dst []int32, a, b []int32) int {
	n := simd.BroadcastInt32s(0).Len()
	a, b = a[:len(dst)], b[:len(dst)]
	i := 0
	for ; i+n <= len(dst); i += n {
		sum := simd.LoadInt32s(a[i:]).Add(simd.LoadInt32s(b[i:]))
		simd.LoadInt32s(dst[i:]).Sub(sum.ShiftAllRight(1)).Store(dst[i:])
	}
	return i
}

// addHalfVector does dst += (a+b)/2, rounded down, for full vectors.
//
// Parameters:
//   - dst: the coefficients to change.
//   - a, b: their neighbours.
func addHalfVector(dst []int32, a, b []int32) int {
	n := simd.BroadcastInt32s(0).Len()
	a, b = a[:len(dst)], b[:len(dst)]
	i := 0
	for ; i+n <= len(dst); i += n {
		sum := simd.LoadInt32s(a[i:]).Add(simd.LoadInt32s(b[i:]))
		simd.LoadInt32s(dst[i:]).Add(sum.ShiftAllRight(1)).Store(dst[i:])
	}
	return i
}

// addScaledVector does dst += (a+b)*c, for full vectors.
//
// Parameters:
//   - dst: the coefficients to change.
//   - a, b: their neighbours.
//   - c: the factor.
func addScaledVector(dst []float32, a, b []float32, c float32) int {
	factor := simd.BroadcastFloat32s(c)
	n := factor.Len()
	a, b = a[:len(dst)], b[:len(dst)]
	i := 0
	for ; i+n <= len(dst); i += n {
		sum := simd.LoadFloat32s(a[i:]).Add(simd.LoadFloat32s(b[i:]))
		simd.LoadFloat32s(dst[i:]).Add(sum.Mul(factor)).Store(dst[i:])
	}
	return i
}

// multiplyVector does dst *= c, for full vectors.
//
// Parameters:
//   - dst: the coefficients to change.
//   - c: the factor.
func multiplyVector(dst []float32, c float32) int {
	factor := simd.BroadcastFloat32s(c)
	n := factor.Len()
	i := 0
	for ; i+n <= len(dst); i += n {
		simd.LoadFloat32s(dst[i:]).Mul(factor).Store(dst[i:])
	}
	return i
}

// halveVector does dst = src/2, rounded to zero, for full vectors.
//
// Parameters:
//   - dst: the result.
//   - src: the values.
func halveVector(dst []int32, src []int32) int {
	n := simd.BroadcastInt32s(0).Len()
	src = src[:len(dst)]
	i := 0
	for ; i+n <= len(dst); i += n {
		x := simd.LoadInt32s(src[i:])
		x.Sub(x.ShiftAllRight(31)).ShiftAllRight(1).Store(dst[i:])
	}
	return i
}

// dequantizeVector does dst = src*step, for full vectors.
//
// Parameters:
//   - dst: the result.
//   - src: the values.
//   - step: the factor.
func dequantizeVector(dst []float32, src []int32, step float32) int {
	factor := simd.BroadcastFloat32s(step)
	n := factor.Len()
	src = src[:len(dst)]
	i := 0
	for ; i+n <= len(dst); i += n {
		simd.LoadInt32s(src[i:]).ConvertToFloat32().Mul(factor).Store(dst[i:])
	}
	return i
}

// toFloatVector does dst = src, for full vectors.
//
// Parameters:
//   - dst: the result.
//   - src: the values.
func toFloatVector(dst []float32, src []int32) int {
	n := simd.BroadcastInt32s(0).Len()
	src = src[:len(dst)]
	i := 0
	for ; i+n <= len(dst); i += n {
		simd.LoadInt32s(src[i:]).ConvertToFloat32().Store(dst[i:])
	}
	return i
}

// addClampVector does dst = src+shift, limited to a range, for full vectors.
//
// Parameters:
//   - dst: the result.
//   - src: the values.
//   - shift: the number to add.
//   - lo, hi: the range.
func addClampVector(dst []int32, src []int32, shift int32, lo, hi int32) int {
	add, low, high := simd.BroadcastInt32s(shift), simd.BroadcastInt32s(lo), simd.BroadcastInt32s(hi)
	n := add.Len()
	src = src[:len(dst)]
	i := 0
	for ; i+n <= len(dst); i += n {
		simd.LoadInt32s(src[i:]).Add(add).Max(low).Min(high).Store(dst[i:])
	}
	return i
}

// rctForwardVector does the reversible component transform, for full vectors.
//
// Parameters:
//   - c0, c1, c2: the samples of the 3 components.
func rctForwardVector(c0, c1, c2 []int32) int {
	n := simd.BroadcastInt32s(0).Len()
	c1, c2 = c1[:len(c0)], c2[:len(c0)]
	i := 0
	for ; i+n <= len(c0); i += n {
		r, g, b := simd.LoadInt32s(c0[i:]), simd.LoadInt32s(c1[i:]), simd.LoadInt32s(c2[i:])
		r.Add(g).Add(g).Add(b).ShiftAllRight(2).Store(c0[i:])
		b.Sub(g).Store(c1[i:])
		r.Sub(g).Store(c2[i:])
	}
	return i
}

// rctInverseVector does the opposite of rctForward, for full vectors.
//
// Parameters:
//   - c0, c1, c2: the samples of the 3 components.
func rctInverseVector(c0, c1, c2 []int32) int {
	n := simd.BroadcastInt32s(0).Len()
	c1, c2 = c1[:len(c0)], c2[:len(c0)]
	i := 0
	for ; i+n <= len(c0); i += n {
		y, u, v := simd.LoadInt32s(c0[i:]), simd.LoadInt32s(c1[i:]), simd.LoadInt32s(c2[i:])
		g := y.Sub(u.Add(v).ShiftAllRight(2))
		v.Add(g).Store(c0[i:])
		g.Store(c1[i:])
		u.Add(g).Store(c2[i:])
	}
	return i
}

// ictForwardVector does the irreversible component transform, for full vectors.
//
// Parameters:
//   - c0, c1, c2: the samples of the 3 components.
func ictForwardVector(c0, c1, c2 []float32) int {
	yr, yg, yb := simd.BroadcastFloat32s(0.299), simd.BroadcastFloat32s(0.587), simd.BroadcastFloat32s(0.114)
	ur, ug := simd.BroadcastFloat32s(-0.16875), simd.BroadcastFloat32s(0.331260)
	vg, vb := simd.BroadcastFloat32s(0.41869), simd.BroadcastFloat32s(0.08131)
	half := simd.BroadcastFloat32s(0.5)
	n := half.Len()
	c1, c2 = c1[:len(c0)], c2[:len(c0)]
	i := 0
	for ; i+n <= len(c0); i += n {
		r, g, b := simd.LoadFloat32s(c0[i:]), simd.LoadFloat32s(c1[i:]), simd.LoadFloat32s(c2[i:])
		r.Mul(yr).Add(g.Mul(yg)).Add(b.Mul(yb)).Store(c0[i:])
		r.Mul(ur).Sub(g.Mul(ug)).Add(b.Mul(half)).Store(c1[i:])
		r.Mul(half).Sub(g.Mul(vg)).Sub(b.Mul(vb)).Store(c2[i:])
	}
	return i
}

// ictInverseVector does the opposite of ictForward, for full vectors.
//
// Parameters:
//   - c0, c1, c2: the samples of the 3 components.
func ictInverseVector(c0, c1, c2 []float32) int {
	rv, gu := simd.BroadcastFloat32s(1.402), simd.BroadcastFloat32s(0.34413)
	gv, bu := simd.BroadcastFloat32s(0.71414), simd.BroadcastFloat32s(1.772)
	n := rv.Len()
	c1, c2 = c1[:len(c0)], c2[:len(c0)]
	i := 0
	for ; i+n <= len(c0); i += n {
		y, u, v := simd.LoadFloat32s(c0[i:]), simd.LoadFloat32s(c1[i:]), simd.LoadFloat32s(c2[i:])
		y.Add(v.Mul(rv)).Store(c0[i:])
		y.Sub(u.Mul(gu)).Sub(v.Mul(gv)).Store(c1[i:])
		y.Add(u.Mul(bu)).Store(c2[i:])
	}
	return i
}

// roundClampVector does dst = round(src)+shift for full vectors, and limits the
// rounded number to a range.
//
// Parameters:
//   - dst: the result.
//   - src: the values, without NaN.
//   - shift: the number to add.
//   - lo, hi: the range before the addition. The magnitudes are not more than
//     maxVectorRound.
func roundClampVector(dst []int32, src []float32, shift int32, lo, hi float32) int {
	// In this range, numbers have no fraction bits. Thus the addition rounds.
	magic := simd.BroadcastFloat32s(3 * maxVectorRound)
	add, low, high := simd.BroadcastInt32s(shift), simd.BroadcastFloat32s(lo), simd.BroadcastFloat32s(hi)
	n := magic.Len()
	src = src[:len(dst)]
	i := 0
	for ; i+n <= len(dst); i += n {
		x := simd.LoadFloat32s(src[i:]).Max(low).Min(high)
		x.Add(magic).Sub(magic).ConvertToInt32().Add(add).Store(dst[i:])
	}
	return i
}
