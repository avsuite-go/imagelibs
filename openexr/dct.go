// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) DreamWorks Animation LLC and Contributors of the OpenEXR Project.
//
// Ported from OpenEXR 3.5.5: src/lib/OpenEXRCore/internal_dwa_simd.h

package openexr

// This file has the cosine transform of blocks with 8×8 samples. The order of the operations is the same as in the C library with AVX.
// Thus the results have the same bits. The conversions to float32 prevent fused operations, which round differently.

// block is 8 rows with 8 samples.
type block [64]float32

// zigzag gives the position of a coefficient in the file. The coefficients with low frequencies come first.
var zigzag = [64]uint8{
	0, 1, 5, 6, 14, 15, 27, 28, 2, 4, 7, 13, 16, 26, 29, 42,
	3, 8, 12, 17, 25, 30, 41, 43, 9, 11, 18, 24, 31, 40, 44, 53,
	10, 19, 23, 32, 39, 45, 52, 54, 20, 22, 33, 38, 46, 51, 55, 60,
	21, 34, 37, 47, 50, 56, 59, 61, 35, 36, 48, 49, 57, 58, 62, 63,
}

// The factors of the inverse transform: 0.5·cos(n·π/16).
const (
	cos1 float32 = 4.903927e-01
	cos2 float32 = 4.619398e-01
	cos3 float32 = 4.157349e-01
	cos4 float32 = 3.535536e-01
	cos5 float32 = 2.777855e-01
	cos6 float32 = 1.913422e-01
	cos7 float32 = 9.754573e-02
)

// usedRows returns the number of rows that can have a coefficient which is not zero.
//
// Parameters:
//   - last: the position in the file of the last coefficient that is not zero.
func usedRows(last int) int {
	for i, end := range [...]int{2, 3, 9, 10, 20, 21, 35} {
		if last < end {
			return i + 1
		}
	}
	return 8
}

// inverse calculates the samples from the coefficients.
//
// Parameters:
//   - last: the position in the file of the last coefficient that is not zero. A small number makes the function faster.
func (b *block) inverse(last int) {
	if last == 0 {
		b.fill(b[0] * cos4 * cos4)
		return
	}
	rows := usedRows(last)
	for i := range rows {
		inverseRow((*[8]float32)(b[8*i:]))
	}
	if rows == 1 {
		for x := range 8 {
			v := b[x] * cos4
			for y := range 8 {
				b[8*y+x] = v
			}
		}
		return
	}
	for x := range 8 {
		inverseColumn((*[57]float32)(b[x:]))
	}
}

// fill sets all samples to one value.
func (b *block) fill(v float32) {
	for i := range b {
		b[i] = v
	}
}

// inverseRow transforms one row.
func inverseRow(r *[8]float32) {
	// The conversions prevent instructions that do a multiplication and an addition with one rounding.
	x0, x4 := float32(r[0]*cos4), float32(r[4]*cos4)
	c2, f2 := float32(r[2]*cos2), float32(r[2]*cos6)
	c6, f6 := float32(r[6]*cos2), float32(r[6]*cos6)
	x1, x3, x5, x7 := r[1], r[3], r[5], r[7]

	even0 := float32(x0+c2) + float32(x4+f6)
	even1 := float32(x0+f2) - float32(x4+c6)
	even2 := float32(x0-f2) - float32(x4-c6)
	even3 := float32(x0-c2) + float32(x4-f6)

	odd0 := float32(float32(x1*cos1)+float32(x3*cos3)) + float32(float32(x5*cos5)+float32(x7*cos7))
	odd1 := float32(float32(x1*cos3)-float32(x3*cos7)) - float32(float32(x5*cos1)+float32(x7*cos5))
	odd2 := float32(float32(x1*cos5)-float32(x3*cos1)) + float32(float32(x5*cos7)+float32(x7*cos3))
	odd3 := float32(float32(x1*cos7)-float32(x3*cos5)) + float32(float32(x5*cos3)-float32(x7*cos1))

	r[0], r[7] = even0+odd0, even0-odd0
	r[1], r[6] = even1+odd1, even1-odd1
	r[2], r[5] = even2+odd2, even2-odd2
	r[3], r[4] = even3+odd3, even3-odd3
}

// inverseColumn transforms one column. The next row is 8 elements after a row.
func inverseColumn(c *[57]float32) {
	x0, x4 := float32(c[0]*cos4), float32(c[32]*cos4)
	x1, x2, x3, x5, x6, x7 := c[8], c[16], c[24], c[40], c[48], c[56]

	odd0 := float32(float32(x1*cos1)+float32(x3*cos3)) + float32(float32(x5*cos5)+float32(x7*cos7))
	odd1 := float32(float32(x1*cos3)-float32(float32(x3*cos7)+float32(x5*cos1))) - float32(x7*cos5)
	odd2 := float32(float32(float32(x1*cos5)-float32(x3*cos1))+float32(x5*cos7)) + float32(x7*cos3)
	odd3 := float32(float32(x1*cos7)+float32(x5*cos3)) - float32(float32(x3*cos5)+float32(x7*cos1))

	sum, difference := x0+x4, x0-x4
	a := float32(x2*cos2) + float32(x6*cos6)
	b := float32(x2*cos6) - float32(x6*cos2)
	even0, even3 := sum+a, sum-a
	even1, even2 := difference+b, difference-b

	c[0], c[56] = even0+odd0, even0-odd0
	c[8], c[48] = even1+odd1, even1-odd1
	c[16], c[40] = even2+odd2, even2-odd2
	c[24], c[32] = even3+odd3, even3-odd3
}

// forward calculates the coefficients from the samples.
func (b *block) forward() {
	for x := range 8 {
		forwardStep(b, x, 8)
	}
	for y := range 8 {
		forwardStep(b, 8*y, 1)
	}
}

// forwardStep transforms one row or one column.
//
// Parameters:
//   - start: the position of the first value.
//   - step: the distance between two values.
func forwardStep(b *block, start, step int) {
	const (
		cos4 float32 = .70710678
		cos1 float32 = .490392640
		cos2 float32 = .461939770
		cos3 float32 = .415734810
		cos5 float32 = .277785120
		cos6 float32 = .191341720
		cos7 float32 = .097545161
	)
	var v [8]float32
	for i := range &v {
		v[i] = b[start+i*step]
	}
	a0, a7 := v[0]+v[7], v[0]-v[7]
	a1, a2 := v[1]+v[2], v[1]-v[2]
	a3, a4 := v[3]+v[4], v[3]-v[4]
	a5, a6 := v[5]+v[6], v[5]-v[6]

	k0, k1 := float32(cos4*float32(a0+a3)), float32(cos4*float32(a1+a5))
	v[0], v[4] = float32(k0+k1)*0.5, float32(k0-k1)*0.5

	k0, k1 = a2-a6, a0-a3
	v[2] = float32(cos6*k0) + float32(cos2*k1)
	v[6] = float32(cos6*k1) - float32(cos2*k0)

	k0, k1 = float32(float32(a1-a5)*cos4), float32(float32(a2+a6)*-cos4)
	x, y := a7-k0, a4+k1
	v[3] = float32(cos3*x) - float32(cos5*y)
	v[5] = float32(cos5*x) + float32(cos3*y)
	x, y = a7+k0, k1-a4
	v[1] = float32(cos1*x) - float32(cos7*y)
	v[7] = float32(cos7*x) + float32(cos1*y)

	for i := range &v {
		b[start+i*step] = v[i]
	}
}

// toLuma changes red, green and blue to a brightness and two color differences.
func toLuma(r, g, b *block) {
	for i := range r {
		x, y, z := r[i], g[i], b[i]
		r[i] = float32(float32(0.2126*x)+float32(0.7152*y)) + float32(0.0722*z)
		g[i] = float32(float32(-0.1146*x)-float32(0.3854*y)) + float32(0.5000*z)
		b[i] = float32(float32(0.5000*x)-float32(0.4542*y)) - float32(0.0458*z)
	}
}

// fromLuma is the opposite of [toLuma].
func fromLuma(r, g, b *block) {
	for i := range r {
		x, y, z := r[i], g[i], b[i]
		r[i] = x + float32(1.5747*z)
		g[i] = float32(x-float32(0.1873*y)) - float32(0.4682*z)
		b[i] = x + float32(1.8556*y)
	}
}
