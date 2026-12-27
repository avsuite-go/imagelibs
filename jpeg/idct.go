// Ported to Go from libjpeg-turbo 3.2.2: src/jddctmgr.c, src/jidctint.c, src/jidctfst.c, src/jidctflt.c
//
// Copyright (C) 1994-1996, Thomas G. Lane.
// Modified 2002-2010 by Guido Vollbeding.
// Copyright 2009 Pierre Ossman <ossman@cendio.se> for Cendio AB
// Copyright (C) 2010, 2015, 2022, 2025-2026, D. R. Commander.
// Copyright (C) 1991-1998, Thomas G. Lane.
// Modification developed 2002-2018 by Guido Vollbeding.
// Copyright (C) 2015, 2020, 2022, 2026, D. R. Commander.
// Copyright (C) 1994-1998, Thomas G. Lane.
// Copyright (C) 2015, 2022, 2026, D. R. Commander.
// Modified 2010 by Guido Vollbeding.
// Copyright (C) 2014, 2022, 2026, D. R. Commander.
// Go port: Copyright (C) 2026, the imagelibs authors. This file is an altered version of the originals.
// For conditions of distribution and use, see the LICENSE file.

package jpeg

const (
	constBits     = 13 // number of fraction bits of the constants in the accurate transform
	fastConstBits = 8  // number of fraction bits of the constants in the fast transform
	aanScaleBits  = 14 // number of fraction bits of aanScales
)

// aanScales holds the scale factors of the fast transforms as multiples of 1/16384.
var aanScales = [blockSize]uint16{
	16384, 22725, 21407, 19266, 16384, 12873, 8867, 4520,
	22725, 31521, 29692, 26722, 22725, 17855, 12299, 6270,
	21407, 29692, 27969, 25172, 21407, 16819, 11585, 5906,
	19266, 26722, 25172, 22654, 19266, 15137, 10426, 5315,
	16384, 22725, 21407, 19266, 16384, 12873, 8867, 4520,
	12873, 17855, 16819, 15137, 12873, 10114, 6967, 3552,
	8867, 12299, 11585, 10426, 8867, 6967, 4799, 2446,
	4520, 6270, 5906, 5315, 4520, 3552, 2446, 1247,
}

// aanFactors holds the scale factors of one row or column for the floating-point transform.
var aanFactors = [dctSize]float64{
	1.0, 1.387039845, 1.306562965, 1.175875602,
	1.0, 0.785694958, 0.541196100, 0.275899379,
}

// inverseDCT changes the coefficients of a block to samples.
type inverseDCT[S sample] interface {
	// transform writes the samples of one block.
	//
	// Parameters: coef holds the coefficients; dst gets the samples; stride is the distance between two rows.
	transform(coef *block, dst []S, stride int)
}

// sampleRange holds the values that depend on the sample precision. The transforms embed it.
type sampleRange struct {
	bits      uint // precision, 8 or 12
	pass1Bits uint // number of fraction bits after the first pass
	center    int  // middle sample value
	max       int  // largest sample value
}

// newSampleRange returns the values for a precision.
//
// Parameters: precision is 8 or 12.
func newSampleRange(precision int) sampleRange {
	r := sampleRange{bits: uint(precision), pass1Bits: 2, center: 1 << (precision - 1), max: 1<<precision - 1}
	if precision > 8 {
		r.pass1Bits = 1
	}
	return r
}

// limit makes a sample of a transform result. As the table of the C library does, it uses only the low bits of the
// value. This is important only for damaged data.
//
// Parameters: v is the result of the transform, where 0 is the middle value.
func (r *sampleRange) limit(v int) int {
	shift := 62 - r.bits
	return min(max(int(int64(v)<<shift>>shift)+r.center, 0), r.max)
}

// newInverseDCT makes the transform for one component.
//
// Parameters: size is the width and height of the output; method is the algorithm for blocks with the usual size;
// quant is the quantization table or nil if it is missing; precision is 8 or 12.
func newInverseDCT[S sample](size int, method DCTMethod, quant *QuantTable, precision int) inverseDCT[S] {
	if quant == nil {
		quant = new(QuantTable) // the component has no data and becomes gray
	}
	r := newSampleRange(precision)
	if size == dctSize && method == DCTFast {
		if precision == 8 {
			return newFastIDCT[S, int16](r, quant, 2)
		}
		return newFastIDCT[S, int64](r, quant, 13)
	}
	if size == dctSize && method == DCTFloat {
		return newFloatIDCT[S](r, quant)
	}
	return withVectorIDCT(newSlowIDCT[S](r, quant, size))
}

// zeroAC tells if a column has only a DC coefficient.
//
// Parameters: c is the block; x is the number of the column.
func (c *block) zeroAC(x int) bool {
	x &= 7
	return c[x+8]|c[x+16]|c[x+24]|c[x+32]|c[x+40]|c[x+48]|c[x+56] == 0
}

// idctKernel transforms one row or column. See the functions idct2 to idct16.
type idctKernel func(in *[8]int, out *[16]int)

// slowIDCT is the accurate integer transform for all output sizes from 1 to 16.
type slowIDCT[S sample] struct {
	sampleRange
	quant  [blockSize]int32
	size   int
	extra  uint // number of additional fraction bits of the kernel
	kernel idctKernel
	in     [8]int  // input of the kernel
	out    [16]int // output of the kernel
}

// newSlowIDCT makes a slowIDCT.
//
// Parameters: r holds the values for the precision; quant is the quantization table; size is the output size.
func newSlowIDCT[S sample](r sampleRange, quant *QuantTable, size int) *slowIDCT[S] {
	kernels := [...]idctKernel{
		nil, idct1, idct2, idct3, idct4, idct5, idct6, idct7, idct8,
		idct9, idct10, idct11, idct12, idct13, idct14, idct15, idct16,
	}
	t := &slowIDCT[S]{sampleRange: r, size: size, kernel: kernels[size]}
	switch size {
	case 2:
		t.extra = 2
	case 4:
		t.extra = 1
	}
	for i, q := range quant {
		t.quant[i] = int32(q)
		if r.bits == 8 {
			t.quant[i] = int32(int16(q)) // the C library has 16-bit factors
		}
	}
	return t
}

// fill makes the samples of a block that has only a DC coefficient.
//
// Parameters: dc is the coefficient; dst and stride are the same as for transform.
func (t *slowIDCT[S]) fill(dc int, dst []S, stride int) {
	v := S(t.limit((dc + 4) >> 3))
	for y := range t.size {
		row := dst[y*stride:][:t.size]
		for x := range row {
			row[x] = v
		}
	}
}

// transform implements inverseDCT.
func (t *slowIDCT[S]) transform(coef *block, dst []S, stride int) {
	in, out := &t.in, &t.out
	var work [16][8]int32
	cols := dctSize
	if t.extra == 0 {
		cols = min(t.size, dctSize) // the kernels for 2 and 4 samples use all 8 coefficients
	}
	shift := constBits - t.pass1Bits + t.extra
	flat := true // only the DC coefficient is not zero
	for x := range cols {
		if coef.zeroAC(x) {
			dc := int32(coef[x]) * t.quant[x] << t.pass1Bits
			flat = flat && (x == 0 || dc == 0)
			for y := range t.size {
				work[y&15][x&7] = dc
			}
			continue
		}
		flat = false
		for y := range cols {
			in[y&7] = int(coef[(y*8+x)&63]) * int(t.quant[(y*8+x)&63])
		}
		in[0] = in[0]<<constBits + 1<<(constBits-t.pass1Bits-1)
		t.kernel(in, out)
		for y := range t.size {
			work[y&15][x&7] = int32(out[y&15] >> shift)
		}
	}
	round := 1 << (t.pass1Bits + 2)
	if flat {
		t.fill(int(coef[0])*int(t.quant[0]), dst, stride)
		return
	}
	shift = constBits + t.pass1Bits + 3 + t.extra
	for y := range t.size {
		w := &work[y&15]
		*in = [8]int{
			(int(w[0]) + round) << constBits, int(w[1]), int(w[2]), int(w[3]), int(w[4]), int(w[5]), int(w[6]), int(w[7]),
		}
		t.kernel(in, out)
		row := dst[y*stride:][:t.size]
		for x := range row {
			row[x] = S(t.limit(out[x&15] >> shift))
		}
	}
}

// idct1 transforms a DC coefficient to one sample.
//
// Parameters: in and out are the same as for idct2.
func idct1(in *[8]int, out *[16]int) { out[0] = in[0] }

// idct8 transforms coefficients to 8 samples.
//
// Parameters: in and out are the same as for idct2.
func idct8(in *[8]int, out *[16]int) {
	// Even part.
	z1 := (in[2] + in[6]) * 4433
	tmp2 := z1 - in[6]*15137
	tmp3 := z1 + in[2]*6270
	tmp0 := in[0] + in[4]<<constBits
	tmp1 := in[0] - in[4]<<constBits
	tmp10, tmp13 := tmp0+tmp3, tmp0-tmp3
	tmp11, tmp12 := tmp1+tmp2, tmp1-tmp2
	// Odd part.
	tmp0, tmp1, tmp2, tmp3 = in[7], in[5], in[3], in[1]
	z1 = (tmp0 + tmp3) * -7373
	z2 := (tmp1 + tmp2) * -20995
	z3 := tmp0 + tmp2
	z4 := tmp1 + tmp3
	z5 := (z3 + z4) * 9633
	z3 = z3*-16069 + z5
	z4 = z4*-3196 + z5
	tmp0 = tmp0*2446 + z1 + z3
	tmp1 = tmp1*16819 + z2 + z4
	tmp2 = tmp2*25172 + z2 + z3
	tmp3 = tmp3*12299 + z1 + z4
	out[0], out[7] = tmp10+tmp3, tmp10-tmp3
	out[1], out[6] = tmp11+tmp2, tmp11-tmp2
	out[2], out[5] = tmp12+tmp1, tmp12-tmp1
	out[3], out[4] = tmp13+tmp0, tmp13-tmp0
}

// fastIDCT is the integer transform with less accuracy. T is the type of the intermediate values. For 8-bit samples,
// the values of damaged data overflow in the same way as in the C library.
type fastIDCT[S sample, T int16 | int64] struct {
	sampleRange
	quant [blockSize]T
	shift uint // number of extra fraction bits of quant
}

// newFastIDCT makes a fastIDCT.
//
// Parameters: r holds the values for the precision; quant is the quantization table; scaleBits is the number of
// fraction bits of the factors.
func newFastIDCT[S sample, T int16 | int64](r sampleRange, quant *QuantTable, scaleBits uint) inverseDCT[S] {
	t := &fastIDCT[S, T]{sampleRange: r, shift: scaleBits - r.pass1Bits}
	down := aanScaleBits - scaleBits
	for i, q := range quant {
		t.quant[i] = T((int(q)*int(aanScales[i]) + 1<<(down-1)) >> down)
	}
	return t
}

// fastMul multiplies a value by a constant of the fast transform.
//
// Parameters: v is the value; c is the constant as a multiple of 1/256.
func fastMul[T int16 | int64](v T, c int) T { return T(int(v) * c >> fastConstBits) }

// fastKernel transforms one row or column.
//
// Parameters: v holds the coefficients and gets the samples.
func fastKernel[T int16 | int64](v *[8]T) {
	// Even part.
	tmp10, tmp11 := v[0]+v[4], v[0]-v[4]
	tmp13 := v[2] + v[6]
	tmp12 := fastMul(v[2]-v[6], 362) - tmp13
	tmp0, tmp3 := tmp10+tmp13, tmp10-tmp13
	tmp1, tmp2 := tmp11+tmp12, tmp11-tmp12
	// Odd part.
	z13, z10 := v[5]+v[3], v[5]-v[3]
	z11, z12 := v[1]+v[7], v[1]-v[7]
	tmp7 := z11 + z13
	tmp11 = fastMul(z11-z13, 362)
	z5 := fastMul(z10+z12, 473)
	tmp10 = fastMul(z12, 277) - z5
	tmp12 = fastMul(z10, -669) + z5
	tmp6 := tmp12 - tmp7
	tmp5 := tmp11 - tmp6
	tmp4 := tmp10 + tmp5
	v[0], v[7] = tmp0+tmp7, tmp0-tmp7
	v[1], v[6] = tmp1+tmp6, tmp1-tmp6
	v[2], v[5] = tmp2+tmp5, tmp2-tmp5
	v[4], v[3] = tmp3+tmp4, tmp3-tmp4
}

// transform implements inverseDCT.
func (t *fastIDCT[S, T]) transform(coef *block, dst []S, stride int) {
	var work [8][8]T
	var v [8]T
	for x := range dctSize {
		if coef.zeroAC(x) {
			dc := T(int(coef[x]) * int(t.quant[x]) >> t.shift)
			for y := range work {
				work[y][x] = dc
			}
			continue
		}
		for y := range v {
			v[y] = T(int(coef[(y*8+x)&63]) * int(t.quant[(y*8+x)&63]) >> t.shift)
		}
		fastKernel(&v)
		for y := range work {
			work[y][x] = v[y]
		}
	}
	for y := range work {
		fastKernel(&work[y])
		row := dst[y*stride:][:dctSize]
		for x, v := range work[y] {
			row[x] = S(t.limit(int(v >> (t.pass1Bits + 3))))
		}
	}
}

// floatIDCT is the floating-point transform. The explicit conversions of all products to float32 prevent a fused
// multiply-add, which gives different results on some processors.
type floatIDCT[S sample] struct {
	sampleRange
	quant [blockSize]float32
}

// newFloatIDCT makes a floatIDCT.
//
// Parameters: r holds the values for the precision; quant is the quantization table.
func newFloatIDCT[S sample](r sampleRange, quant *QuantTable) inverseDCT[S] {
	t := &floatIDCT[S]{sampleRange: r}
	for i, q := range quant {
		t.quant[i] = float32(float64(q)*aanFactors[i>>3]*aanFactors[i&7]) * 0.125
	}
	return t
}

// floatKernel transforms one row or column.
//
// Parameters: v holds the coefficients and gets the samples.
func floatKernel(v *[8]float32) {
	// Even part.
	tmp10, tmp11 := v[0]+v[4], v[0]-v[4]
	tmp13 := v[2] + v[6]
	tmp12 := float32((v[2]-v[6])*1.414213562) - tmp13
	tmp0, tmp3 := tmp10+tmp13, tmp10-tmp13
	tmp1, tmp2 := tmp11+tmp12, tmp11-tmp12
	// Odd part.
	z13, z10 := v[5]+v[3], v[5]-v[3]
	z11, z12 := v[1]+v[7], v[1]-v[7]
	tmp7 := z11 + z13
	tmp11 = float32((z11 - z13) * 1.414213562)
	z5 := float32((z10 + z12) * 1.847759065)
	tmp10 = z5 - float32(z12*1.082392200)
	tmp12 = z5 - float32(z10*2.613125930)
	tmp6 := tmp12 - tmp7
	tmp5 := tmp11 - tmp6
	tmp4 := tmp10 - tmp5
	v[0], v[7] = tmp0+tmp7, tmp0-tmp7
	v[1], v[6] = tmp1+tmp6, tmp1-tmp6
	v[2], v[5] = tmp2+tmp5, tmp2-tmp5
	v[3], v[4] = tmp3+tmp4, tmp3-tmp4
}

// transform implements inverseDCT.
func (t *floatIDCT[S]) transform(coef *block, dst []S, stride int) {
	var work [8][8]float32
	var v [8]float32
	for x := range dctSize {
		if coef.zeroAC(x) {
			dc := float32(coef[x]) * t.quant[x]
			for y := range work {
				work[y][x] = dc
			}
			continue
		}
		for y := range v {
			v[y] = float32(coef[(y*8+x)&63]) * t.quant[(y*8+x)&63]
		}
		floatKernel(&v)
		for y := range work {
			work[y][x] = v[y]
		}
	}
	for y := range work {
		work[y][0] += float32(t.center) + 0.5
		floatKernel(&work[y])
		row := dst[y*stride:][:dctSize]
		for x, v := range work[y] {
			// The center is already a part of the value.
			row[x] = S(t.limit(int(v) - t.center))
		}
	}
}
