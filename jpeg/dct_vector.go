// Ported to Go from libjpeg-turbo 3.2.2: src/jidctint.c, src/jfdctint.c
//
// Copyright (C) 1991-1998, Thomas G. Lane.
// Modification developed 2002-2018 by Guido Vollbeding.
// Copyright (C) 2015, 2020, 2022, 2026, D. R. Commander.
// Copyright (C) 1991-1996, Thomas G. Lane.
// Copyright (C) 2015, 2020, 2022, D. R. Commander.
// Go port: Copyright (C) 2026, the imagelibs authors. This file is an altered version of the originals.
// For conditions of distribution and use, see the LICENSE file.

//go:build goexperiment.simd && (amd64 || arm64)

package jpeg

import (
	"encoding/binary"
	"runtime"
	"simd/archsimd"
)

// vectorSupport tells if the processor has the instructions for the vector code.
func vectorSupport() bool { return runtime.GOARCH == "arm64" || archsimd.X86.AVX2() }

// eightRows holds a half of a block: the vector n holds four numbers of the row (or the column) n.
type eightRows [8]archsimd.Int32x4

// vectorIDCT is the slowIDCT for 8x8 samples with 8 bits. It calculates four columns or rows at the same time.
type vectorIDCT struct {
	slowIDCT[uint8]
}

// withVectorIDCT returns a faster transform with the same results, or t.
//
// Parameters: t is the transform.
func withVectorIDCT[S sample](t *slowIDCT[S]) inverseDCT[S] {
	if slow, ok := any(t).(*slowIDCT[uint8]); ok && t.size == dctSize && t.bits == 8 && vectorSupport() {
		return any(&vectorIDCT{*slow}).(inverseDCT[S])
	}
	return t
}

// transform implements inverseDCT.
func (t *vectorIDCT) transform(coef *block, dst []uint8, stride int) {
	var left, right eightRows
	var ac archsimd.Int16x8 // all bits of the AC coefficients
	for y := range left {
		row := archsimd.LoadInt16x8(coef[y*dctSize:][:dctSize])
		if y == 0 {
			ac = row.SetElem(0, 0)
		} else {
			ac = ac.Or(row)
		}
		lo, hi := widen(row)
		left[y] = lo.Mul(archsimd.LoadInt32x4(t.quant[y*dctSize:][:4]))
		right[y] = hi.Mul(archsimd.LoadInt32x4(t.quant[y*dctSize+4:][:4]))
	}
	if isZero(ac) {
		t.fill(int(left[0].GetElem(0)), dst, stride)
		return
	}
	if !left.small() || !right.small() {
		t.slowIDCT.transform(coef, dst, stride) // damaged data can cause an overflow
		return
	}
	shift := uint64(constBits - t.pass1Bits)
	left.inverse(shift)
	right.inverse(shift)
	shift = uint64(constBits + t.pass1Bits + 3)
	for y := 0; y < dctSize; y += 4 {
		var v eightRows
		v[0], v[1], v[2], v[3] = transpose(left[y], left[y+1], left[y+2], left[y+3])
		v[4], v[5], v[6], v[7] = transpose(right[y], right[y+1], right[y+2], right[y+3])
		v.inverse(shift)
		storeRows(&v, dst[y*stride:], stride)
	}
}

// widen changes the elements to 32 bits.
//
// Parameters: v is the vector.
func widen(v archsimd.Int16x8) (lo, hi archsimd.Int32x4) {
	twice := v.InterleaveHi(v).ToBits().ReshapeToUint32s().BitsToInt32()
	return v.ExtendLo4ToInt32(), twice.ShiftAllRight(16)
}

// isZero tells if all bits are 0.
//
// Parameters: v is the vector.
func isZero(v archsimd.Int16x8) bool {
	w := v.ToBits().ReshapeToUint64s()
	return w.GetElem(0)|w.GetElem(1) == 0
}

// small tells if all numbers are from -16384 to 16383. Then the first pass has no overflow.
func (v *eightRows) small() bool {
	var all archsimd.Int32x4
	for _, x := range v {
		all = all.Or(x.Xor(x.ShiftAllRight(31)))
	}
	return isZero(all.ShiftAllRight(14).ToBits().ReshapeToUint16s().BitsToInt16())
}

// transpose exchanges the rows and the columns of 4x4 numbers.
//
// Parameters: a, b, c and d are the rows.
func transpose(a, b, c, d archsimd.Int32x4) (e, f, g, h archsimd.Int32x4) {
	ac0, ac1 := a.InterleaveLo(c), a.InterleaveHi(c)
	bd0, bd1 := b.InterleaveLo(d), b.InterleaveHi(d)
	return ac0.InterleaveLo(bd0), ac0.InterleaveHi(bd0), ac1.InterleaveLo(bd1), ac1.InterleaveHi(bd1)
}

// inverse does the calculation of idct8 for four columns.
//
// Parameters: shift is the number of fraction bits to remove.
func (v *eightRows) inverse(shift uint64) {
	k := archsimd.BroadcastInt32x4
	// Even part.
	z1 := v[2].Add(v[6]).Mul(k(4433))
	tmp2 := z1.Sub(v[6].Mul(k(15137)))
	tmp3 := z1.Add(v[2].Mul(k(6270)))
	round := k(1 << (shift - 1))
	tmp0 := v[0].Add(v[4]).ShiftAllLeft(constBits).Add(round)
	tmp1 := v[0].Sub(v[4]).ShiftAllLeft(constBits).Add(round)
	tmp10, tmp13 := tmp0.Add(tmp3), tmp0.Sub(tmp3)
	tmp11, tmp12 := tmp1.Add(tmp2), tmp1.Sub(tmp2)
	// Odd part.
	z3, z4 := v[7].Add(v[3]), v[5].Add(v[1])
	z5 := z3.Add(z4).Mul(k(9633))
	z3 = z5.Sub(z3.Mul(k(16069)))
	z4 = z5.Sub(z4.Mul(k(3196)))
	z1 = v[7].Add(v[1]).Mul(k(7373))
	z2 := v[5].Add(v[3]).Mul(k(20995))
	odd0 := v[7].Mul(k(2446)).Sub(z1).Add(z3)
	odd1 := v[5].Mul(k(16819)).Sub(z2).Add(z4)
	odd2 := v[3].Mul(k(25172)).Sub(z2).Add(z3)
	odd3 := v[1].Mul(k(12299)).Sub(z1).Add(z4)
	v[0], v[7] = tmp10.Add(odd3).ShiftAllRight(shift), tmp10.Sub(odd3).ShiftAllRight(shift)
	v[1], v[6] = tmp11.Add(odd2).ShiftAllRight(shift), tmp11.Sub(odd2).ShiftAllRight(shift)
	v[2], v[5] = tmp12.Add(odd1).ShiftAllRight(shift), tmp12.Sub(odd1).ShiftAllRight(shift)
	v[3], v[4] = tmp13.Add(odd0).ShiftAllRight(shift), tmp13.Sub(odd0).ShiftAllRight(shift)
}

// storeRows changes the results of the transform to samples and stores four rows.
//
// Parameters: v holds the eight columns; dst gets the rows; stride is the distance between two rows.
func storeRows(v *eightRows, dst []uint8, stride int) {
	center, limit := archsimd.BroadcastInt32x4(128), archsimd.BroadcastInt32x4(255)
	var zero archsimd.Int32x4
	for x, s := range v {
		// Use only the low 10 bits, as sampleRange.limit does.
		v[x] = s.ShiftAllLeft(22).ShiftAllRight(22).Add(center).Max(zero).Min(limit)
	}
	// Each element of a and b has four samples of one row.
	a := v[0].Or(v[1].ShiftAllLeft(8)).Or(v[2].ShiftAllLeft(16)).Or(v[3].ShiftAllLeft(24))
	b := v[4].Or(v[5].ShiftAllLeft(8)).Or(v[6].ShiftAllLeft(16)).Or(v[7].ShiftAllLeft(24))
	top := a.InterleaveLo(b).ToBits().ReshapeToUint64s()
	bottom := a.InterleaveHi(b).ToBits().ReshapeToUint64s()
	binary.LittleEndian.PutUint64(dst, top.GetElem(0))
	binary.LittleEndian.PutUint64(dst[stride:], top.GetElem(1))
	binary.LittleEndian.PutUint64(dst[2*stride:], bottom.GetElem(0))
	binary.LittleEndian.PutUint64(dst[3*stride:], bottom.GetElem(1))
}

// vectorFDCT is the accurate forward transform for 8-bit samples. It calculates four rows or columns at the same time.
type vectorFDCT struct {
	half, divisor [blockSize]float32
}

// withVectorFDCT returns a faster transform with the same results, or t.
//
// Parameters: t is the transform; quant is the quantization table.
func withVectorFDCT[S sample](t *intFDCT[S, int16], quant *QuantTable) forwardDCT[S] {
	if t.fast || !vectorSupport() {
		return t
	}
	v := new(vectorFDCT)
	for i, q := range quant {
		if q >= 1<<13 {
			return t // the C library has only 16 bits for the divisor
		}
		v.half[i], v.divisor[i] = float32(q<<2), float32(q<<3)
	}
	if v, ok := any(v).(forwardDCT[S]); ok {
		return v
	}
	return t
}

// transform implements forwardDCT.
func (t *vectorFDCT) transform(coef *block, src []uint8, stride int) {
	var left, right eightRows
	for y := 0; y < dctSize; y += 4 {
		v := loadColumns(src[y*stride:], stride)
		v.forward(constBits-2, 0, 2)
		left[y], left[y+1], left[y+2], left[y+3] = transpose(v[0], v[1], v[2], v[3])
		right[y], right[y+1], right[y+2], right[y+3] = transpose(v[4], v[5], v[6], v[7])
	}
	left.forward(constBits+2, 2, 0)
	right.forward(constBits+2, 2, 0)
	for y := range dctSize {
		i := y * dctSize
		lo := quantize(left[y], t.half[i:][:4], t.divisor[i:][:4])
		hi := quantize(right[y], t.half[i+4:][:4], t.divisor[i+4:][:4])
		narrow(lo, hi).Store(coef[i:][:dctSize])
	}
}

// loadColumns loads four rows and subtracts the middle sample value. The vector n holds the column n.
//
// Parameters: src starts with the first row; stride is the distance between two rows.
func loadColumns(src []uint8, stride int) (v eightRows) {
	row := func(y int) uint64 { return binary.LittleEndian.Uint64(src[y*stride:]) }
	top := archsimd.BroadcastUint64x2(row(0)).SetElem(1, row(1)).ReshapeToUint32s()
	bottom := archsimd.BroadcastUint64x2(row(2)).SetElem(1, row(3)).ReshapeToUint32s()
	// Exchange the numbers, so that each vector has four bytes of each row.
	a, b := top.InterleaveLo(bottom), top.InterleaveHi(bottom)
	mask, center := archsimd.BroadcastUint32x4(255), archsimd.BroadcastInt32x4(128)
	for i, w := range [2]archsimd.Uint32x4{a.InterleaveLo(b), a.InterleaveHi(b)} {
		for x := range 4 {
			v[4*i+x] = w.ShiftAllRight(uint64(8 * x)).And(mask).BitsToInt32().Sub(center)
		}
	}
	return v
}

// quantize divides four coefficients and rounds the results. The numbers are so small that the division of the
// floating-point unit always gives the correct integer part.
//
// Parameters: v holds the coefficients; half holds one half of each divisor; divisor holds the divisors.
func quantize(v archsimd.Int32x4, half, divisor []float32) archsimd.Int32x4 {
	sign := v.ShiftAllRight(31)
	abs := v.Xor(sign).Sub(sign).ConvertToFloat32()
	q := abs.Add(archsimd.LoadFloat32x4(half)).Div(archsimd.LoadFloat32x4(divisor)).ConvertToInt32()
	return q.Xor(sign).Sub(sign)
}

// narrow changes eight numbers to 16 bits. The usual instruction for this needs AVX-512, but AVX2 is sufficient for
// these steps.
//
// Parameters: lo and hi hold the numbers.
func narrow(lo, hi archsimd.Int32x4) archsimd.Int16x8 {
	a, b := lo.ToBits().ReshapeToUint16s(), hi.ToBits().ReshapeToUint16s()
	c, d := a.InterleaveLo(b), a.InterleaveHi(b)
	return c.InterleaveLo(d).InterleaveLo(c.InterleaveHi(d)).BitsToInt16()
}

// forward does the calculation of slowForward1D for four rows.
//
// Parameters: down is the number of bits to remove from the products; shift is the same for the other values, which
// first move up by the number of bits in up.
func (v *eightRows) forward(down, shift, up uint64) {
	k := archsimd.BroadcastInt32x4
	tmp0, tmp7 := v[0].Add(v[7]), v[0].Sub(v[7])
	tmp1, tmp6 := v[1].Add(v[6]), v[1].Sub(v[6])
	tmp2, tmp5 := v[2].Add(v[5]), v[2].Sub(v[5])
	tmp3, tmp4 := v[3].Add(v[4]), v[3].Sub(v[4])
	half, round := k(1<<(down-1)), k(1<<shift>>1)
	// Even part.
	tmp10, tmp13 := tmp0.Add(tmp3), tmp0.Sub(tmp3)
	tmp11, tmp12 := tmp1.Add(tmp2), tmp1.Sub(tmp2)
	v[0] = tmp10.Add(tmp11).ShiftAllLeft(up).Add(round).ShiftAllRight(shift)
	v[4] = tmp10.Sub(tmp11).ShiftAllLeft(up).Add(round).ShiftAllRight(shift)
	z1 := tmp12.Add(tmp13).Mul(k(4433)).Add(half)
	v[2] = z1.Add(tmp13.Mul(k(6270))).ShiftAllRight(down)
	v[6] = z1.Sub(tmp12.Mul(k(15137))).ShiftAllRight(down)
	// Odd part.
	z1 = half.Sub(tmp4.Add(tmp7).Mul(k(7373)))
	z2 := half.Sub(tmp5.Add(tmp6).Mul(k(20995)))
	z3, z4 := tmp4.Add(tmp6), tmp5.Add(tmp7)
	z5 := z3.Add(z4).Mul(k(9633))
	z3 = z5.Sub(z3.Mul(k(16069)))
	z4 = z5.Sub(z4.Mul(k(3196)))
	v[7] = tmp4.Mul(k(2446)).Add(z1).Add(z3).ShiftAllRight(down)
	v[5] = tmp5.Mul(k(16819)).Add(z2).Add(z4).ShiftAllRight(down)
	v[3] = tmp6.Mul(k(25172)).Add(z2).Add(z3).ShiftAllRight(down)
	v[1] = tmp7.Mul(k(12299)).Add(z1).Add(z4).ShiftAllRight(down)
}
