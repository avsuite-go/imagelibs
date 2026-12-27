// Ported to Go from libjpeg-turbo 3.2.2: src/jcdctmgr.c, src/jfdctint.c, src/jfdctfst.c, src/jfdctflt.c
//
// Copyright (C) 1994-1996, Thomas G. Lane.
// Copyright (C) 1999-2006, MIYASAKA Masaru.
// Copyright 2009 Pierre Ossman <ossman@cendio.se> for Cendio AB
// Copyright (C) 2011, 2014-2015, 2022, 2024-2026, D. R. Commander.
// Copyright (C) 1991-1996, Thomas G. Lane.
// Copyright (C) 2015, 2020, 2022, D. R. Commander.
// Copyright (C) 2015, D. R. Commander.
// Go port: Copyright (C) 2026, the imagelibs authors. This file is an altered version of the originals.
// For conditions of distribution and use, see the LICENSE file.

package jpeg

import "math/bits"

// forwardDCT changes the samples of a block to quantized coefficients.
type forwardDCT[S sample] interface {
	// transform calculates one block.
	//
	// Parameters: coef gets the coefficients; src holds the samples; stride is the distance between two rows.
	transform(coef *block, src []S, stride int)
}

// newForwardDCT makes the transform for one component.
//
// Parameters: method is the algorithm; quant is the quantization table; precision is 8 or 12.
func newForwardDCT[S sample](method DCTMethod, quant *QuantTable, precision int) forwardDCT[S] {
	r := newSampleRange(precision)
	switch {
	case method == DCTFloat:
		return newFloatFDCT[S](r, quant)
	case precision == 8:
		return withVectorFDCT(newIntFDCT[S, int16](r, method, quant), quant)
	}
	return newIntFDCT[S, int32](r, method, quant)
}

// reciprocal divides by a constant with a multiplication and a shift.
type reciprocal struct {
	factor     uint32
	correction uint32
	shift      uint32
	divisor    uint32
}

// newReciprocal calculates the constants for a divisor. For the values of 8-bit samples, the result of the division is
// the same as in the C library.
//
// Parameters: divisor is the divisor.
func newReciprocal(divisor uint16) reciprocal {
	if divisor <= 1 {
		return reciprocal{factor: 1}
	}
	d := uint32(divisor)
	shift := uint32(16 + bits.Len32(d) - 1)
	factor, rest := uint32(1)<<shift/d, uint32(1)<<shift%d
	correction := d / 2
	switch {
	case rest == 0:
		factor >>= 1
		shift--
	case rest <= d/2:
		correction++
	default:
		factor++
	}
	return reciprocal{factor: factor, correction: correction, shift: shift}
}

// intFDCT contains the integer transforms. T is the type of the intermediate values.
type intFDCT[S sample, T int16 | int32] struct {
	sampleRange
	fast     bool
	inverse  [blockSize]reciprocal // for 8-bit samples
	divisors [blockSize]int        // for 12-bit samples
}

// newIntFDCT makes an intFDCT.
//
// Parameters: r holds the values for the precision; method is DCTSlow or DCTFast; quant is the quantization table.
func newIntFDCT[S sample, T int16 | int32](r sampleRange, method DCTMethod, quant *QuantTable) *intFDCT[S, T] {
	t := &intFDCT[S, T]{sampleRange: r, fast: method == DCTFast}
	for i, q := range quant {
		// The transforms give results that are 8 times too large.
		d := int(q) << 3
		if t.fast {
			const down = aanScaleBits - 3
			d = (int(q)*int(aanScales[i]) + 1<<(down-1)) >> down
		}
		t.divisors[i] = max(d, 1)
		t.inverse[i] = newReciprocal(uint16(d))
	}
	return t
}

// transform implements forwardDCT.
func (t *intFDCT[S, T]) transform(coef *block, src []S, stride int) {
	var work [blockSize]T
	for y := range dctSize {
		row := src[y*stride:][:dctSize]
		out := work[y*dctSize:][:dctSize]
		for x := range out {
			out[x] = T(int(row[x]) - t.center)
		}
	}
	if t.fast {
		fastForward(&work)
	} else {
		slowForward(&work, t.pass1Bits)
	}
	if t.bits > 8 {
		for i, v := range work {
			coef[i] = int16(divideRound(int(v), t.divisors[i]))
		}
		return
	}
	for i, v := range work {
		sign := int32(v) >> 31
		q := &t.inverse[i]
		abs := uint32((int32(v)^sign)-sign) + q.correction
		coef[i] = int16((int32(abs*q.factor>>(q.shift&31)) ^ sign) - sign)
	}
}

// divideRound divides and rounds to the nearest number.
//
// Parameters: v is the dividend; d is the divisor.
func divideRound(v, d int) int {
	if v < 0 {
		return -((-v + d>>1) / d)
	}
	return (v + d>>1) / d
}

// slowForward is the accurate transform. The results are 8 times too large.
//
// Parameters: v holds the samples and gets the coefficients; pass1Bits is the number of fraction bits after the first
// pass.
func slowForward[T int16 | int32](v *[blockSize]T, pass1Bits uint) {
	for y := 0; y < blockSize; y += dctSize {
		slowForward1D(v, y, 1, constBits-pass1Bits, pass1Bits, 0)
	}
	for x := range dctSize {
		slowForward1D(v, x, dctSize, constBits+pass1Bits, 0, pass1Bits)
	}
}

// slowForward1D transforms one row or column.
//
// Parameters: v holds the values; i is the position of the first value; step is the distance between two values; down is
// the number of fraction bits to remove from products; up and shift are the numbers of bits to add to and to remove
// from sums.
func slowForward1D[T int16 | int32](v *[blockSize]T, i, step int, down, up, shift uint) {
	at := func(n int) int { return int(v[(i+n*step)&63]) }
	v0, v1, v2, v3, v4, v5, v6, v7 := at(0), at(1), at(2), at(3), at(4), at(5), at(6), at(7)
	tmp0, tmp7 := v0+v7, v0-v7
	tmp1, tmp6 := v1+v6, v1-v6
	tmp2, tmp5 := v2+v5, v2-v5
	tmp3, tmp4 := v3+v4, v3-v4
	half := 1 << (down - 1)
	// Even part.
	tmp10, tmp13 := tmp0+tmp3, tmp0-tmp3
	tmp11, tmp12 := tmp1+tmp2, tmp1-tmp2
	round := 1 << shift >> 1
	v[i&63] = T(((tmp10+tmp11)<<up + round) >> shift)
	v[(i+4*step)&63] = T(((tmp10-tmp11)<<up + round) >> shift)
	z1 := (tmp12+tmp13)*4433 + half
	v[(i+2*step)&63] = T((z1 + tmp13*6270) >> down)
	v[(i+6*step)&63] = T((z1 - tmp12*15137) >> down)
	// Odd part.
	z1 = (tmp4+tmp7)*-7373 + half
	z2 := (tmp5+tmp6)*-20995 + half
	z3, z4 := tmp4+tmp6, tmp5+tmp7
	z5 := (z3 + z4) * 9633
	z3 = z3*-16069 + z5
	z4 = z4*-3196 + z5
	v[(i+7*step)&63] = T((tmp4*2446 + z1 + z3) >> down)
	v[(i+5*step)&63] = T((tmp5*16819 + z2 + z4) >> down)
	v[(i+3*step)&63] = T((tmp6*25172 + z2 + z3) >> down)
	v[(i+step)&63] = T((tmp7*12299 + z1 + z4) >> down)
}

// fastForward is the transform with less accuracy. The quantization table contains the missing scale factors.
//
// Parameters: v holds the samples and gets the coefficients.
func fastForward[T int16 | int32](v *[blockSize]T) {
	for y := 0; y < blockSize; y += dctSize {
		fastForward1D(v, y, 1)
	}
	for x := range dctSize {
		fastForward1D(v, x, dctSize)
	}
}

// fastScale multiplies a value by a constant of the fast transform.
//
// Parameters: v is the value; c is the constant as a multiple of 1/256.
func fastScale[T int16 | int32](v T, c int) T { return T(int(v) * c >> fastConstBits) }

// fastForward1D transforms one row or column.
//
// Parameters: v holds the values; i is the position of the first value; step is the distance between two values.
func fastForward1D[T int16 | int32](v *[blockSize]T, i, step int) {
	p := [8]*T{}
	for n := range p {
		p[n] = &v[(i+n*step)&63]
	}
	tmp0, tmp7 := *p[0]+*p[7], *p[0]-*p[7]
	tmp1, tmp6 := *p[1]+*p[6], *p[1]-*p[6]
	tmp2, tmp5 := *p[2]+*p[5], *p[2]-*p[5]
	tmp3, tmp4 := *p[3]+*p[4], *p[3]-*p[4]
	// Even part.
	tmp10, tmp13 := tmp0+tmp3, tmp0-tmp3
	tmp11, tmp12 := tmp1+tmp2, tmp1-tmp2
	*p[0], *p[4] = tmp10+tmp11, tmp10-tmp11
	z1 := fastScale(tmp12+tmp13, 181)
	*p[2], *p[6] = tmp13+z1, tmp13-z1
	// Odd part.
	tmp10, tmp11, tmp12 = tmp4+tmp5, tmp5+tmp6, tmp6+tmp7
	z5 := fastScale(tmp10-tmp12, 98)
	z2 := fastScale(tmp10, 139) + z5
	z4 := fastScale(tmp12, 334) + z5
	z3 := fastScale(tmp11, 181)
	z11, z13 := tmp7+z3, tmp7-z3
	*p[5], *p[3] = z13+z2, z13-z2
	*p[1], *p[7] = z11+z4, z11-z4
}

// floatFDCT is the floating-point transform. The explicit conversions of all products to float32 prevent a fused
// multiply-add, which gives different results on some processors.
type floatFDCT[S sample] struct {
	sampleRange
	factors [blockSize]float32
}

// newFloatFDCT makes a floatFDCT.
//
// Parameters: r holds the values for the precision; quant is the quantization table.
func newFloatFDCT[S sample](r sampleRange, quant *QuantTable) forwardDCT[S] {
	t := &floatFDCT[S]{sampleRange: r}
	for i, q := range quant {
		t.factors[i] = float32(1 / (float64(q) * aanFactors[i>>3] * aanFactors[i&7] * 8))
	}
	return t
}

// transform implements forwardDCT.
func (t *floatFDCT[S]) transform(coef *block, src []S, stride int) {
	var work [blockSize]float32
	for y := range dctSize {
		row := src[y*stride:][:dctSize]
		out := work[y*dctSize:][:dctSize]
		for x := range out {
			out[x] = float32(int(row[x]) - t.center)
		}
	}
	for y := 0; y < blockSize; y += dctSize {
		floatForward1D(&work, y, 1)
	}
	for x := range dctSize {
		floatForward1D(&work, x, dctSize)
	}
	for i, v := range work {
		// The addition makes the value positive, thus the conversion rounds to the nearest number.
		coef[i] = int16(int(float32(v*t.factors[i])+16384.5) - 16384)
	}
}

// floatForward1D transforms one row or column.
//
// Parameters: v holds the values; i is the position of the first value; step is the distance between two values.
func floatForward1D(v *[blockSize]float32, i, step int) {
	p := [8]*float32{}
	for n := range p {
		p[n] = &v[(i+n*step)&63]
	}
	tmp0, tmp7 := *p[0]+*p[7], *p[0]-*p[7]
	tmp1, tmp6 := *p[1]+*p[6], *p[1]-*p[6]
	tmp2, tmp5 := *p[2]+*p[5], *p[2]-*p[5]
	tmp3, tmp4 := *p[3]+*p[4], *p[3]-*p[4]
	// Even part.
	tmp10, tmp13 := tmp0+tmp3, tmp0-tmp3
	tmp11, tmp12 := tmp1+tmp2, tmp1-tmp2
	*p[0], *p[4] = tmp10+tmp11, tmp10-tmp11
	z1 := float32((tmp12 + tmp13) * 0.707106781)
	*p[2], *p[6] = tmp13+z1, tmp13-z1
	// Odd part.
	tmp10, tmp11, tmp12 = tmp4+tmp5, tmp5+tmp6, tmp6+tmp7
	z5 := float32((tmp10 - tmp12) * 0.382683433)
	z2 := float32(0.541196100*tmp10) + z5
	z4 := float32(1.306562965*tmp12) + z5
	z3 := float32(tmp11 * 0.707106781)
	z11, z13 := tmp7+z3, tmp7-z3
	*p[5], *p[3] = z13+z2, z13-z2
	*p[1], *p[7] = z11+z4, z11-z4
}
