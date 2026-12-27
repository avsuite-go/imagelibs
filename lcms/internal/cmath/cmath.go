// Package cmath has the functions pow, exp and log of Arm Optimized Routines. The C libraries glibc and musl use
// the same algorithms.
//
// The functions of the Go package math round some results differently from C. The results of a library can then differ
// from the C version. These functions also give the same result on all processors: an explicit conversion to float64
// prevents the fusion of a multiplication and an addition.
//
// The modules of this repository do not import each other, thus more than one of them has this package. The command
// modcheck makes sure that all copies are equal.
//
// Ported from Arm Optimized Routines v24.01: math/pow.c, math/exp.c and math/log.c, for processors without fused
// operations.
// Copyright (c) 2018-2020, Arm Limited.
// SPDX-License-Identifier: MIT
package cmath

import "math"

const (
	ln2hi = 0x1.62e42fefa3800p-1
	ln2lo = 0x1.ef35793c76730p-45

	invLn2N   = 0x1.71547652b82fep0 * (1 << tableBits)
	negLn2hiN = -0x1.62e42fefa0000p-8
	negLn2loN = -0x1.cf79abc9e3b3ap-47
	expShift  = 0x1.8p52 // Moves the integer part of a number to its lowest bits.

	mantissaBits = 52
	tableMask    = 1<<tableBits - 1
	signBit      = 1 << 63
	oneBits      = 0x3ff << mantissaBits // The bits of 1.0.
	infBits      = 0x7ff << mantissaBits // The bits of +Inf.

	// expSignBias makes the result of expTail negative.
	expSignBias = 0x800 << tableBits
)

// top12 returns the sign and the exponent of a number.
//
// Parameters:
//   - x: the number.
func top12(x float64) uint32 { return uint32(math.Float64bits(x) >> mantissaBits) }

// Pow returns x to the power of y. The special cases are the same as in C.
//
// Parameters:
//   - x: the base.
//   - y: the exponent.
func Pow(x, y float64) float64 {
	var signBias uint64
	ix, iy := math.Float64bits(x), math.Float64bits(y)
	topx, topy := top12(x), top12(y)
	if topx-0x001 >= 0x7ff-0x001 || topy&0x7ff-0x3be >= 0x43e-0x3be {
		// x is subnormal, zero, negative or not finite, or |y| is very small, very large or not finite.
		if isZeroInfNaN(iy) || isZeroInfNaN(ix) {
			return math.Pow(x, y) // These results are exact.
		}
		if ix&signBit != 0 {
			switch integerType(iy) {
			case notInteger:
				return math.NaN()
			case oddInteger:
				signBias = expSignBias
			}
			ix &^= signBit
			topx &= 0x7ff
		}
		if topy&0x7ff-0x3be >= 0x43e-0x3be {
			switch {
			case ix == oneBits:
				return 1
			case topy&0x7ff < 0x3be: // |y| < 2^-65
				if ix > oneBits {
					return 1 + y
				}
				return 1 - y
			case (ix > oneBits) == (topy < 0x800):
				return math.Inf(1)
			}
			return 0
		}
		if topx == 0 {
			// Normalize a subnormal x. Its exponent becomes negative.
			ix = math.Float64bits(x*0x1p52) &^ signBit
			ix -= 52 << mantissaBits
		}
	}
	hi, lo := logTail(ix)
	const upper = 1<<64 - 1<<27 // Without the lowest 27 bits.
	yhi := math.Float64frombits(iy & upper)
	ylo := y - yhi
	lhi := math.Float64frombits(math.Float64bits(hi) & upper)
	llo := hi - lhi + lo
	return expTail(float64(yhi*lhi), float64(ylo*lhi)+float64(y*llo), signBias)
}

// The results of integerType.
const (
	notInteger = iota
	oddInteger
	evenInteger
)

// integerType tells if a number is an odd or an even integer.
//
// Parameters:
//   - iy: the bits of the number, which must be finite and not zero.
func integerType(iy uint64) int {
	e := int(iy >> mantissaBits & 0x7ff)
	switch {
	case e < 0x3ff:
		return notInteger
	case e > 0x3ff+mantissaBits:
		return evenInteger
	}
	unit := uint64(1) << (0x3ff + mantissaBits - e)
	switch {
	case iy&(unit-1) != 0:
		return notInteger
	case iy&unit != 0:
		return oddInteger
	}
	return evenInteger
}

// isZeroInfNaN tells if a number is zero, infinite or not a number.
//
// Parameters:
//   - i: the bits of the number.
func isZeroInfNaN(i uint64) bool { return 2*i-1 >= 2*uint64(infBits)-1 }

// logTail returns log(x) as the sum of a rounded value and a small tail.
//
// Parameters:
//   - ix: the bits of x. The exponent of a subnormal x uses the sign bit.
func logTail(ix uint64) (y, tail float64) {
	// x = 2^k z, where z is near the center c of an interval of the table.
	const offset = 0x3fe6955500000000
	tmp := ix - offset
	t := &powLogTable[tmp>>(mantissaBits-tableBits)&tableMask]
	kd := float64(int64(tmp) >> mantissaBits)
	iz := ix - tmp&(0xfff<<mantissaBits)
	z := math.Float64frombits(iz)

	// Split z such that rhi, rlo and rhi*rhi are exact.
	zhi := math.Float64frombits((iz + 1<<31) & (1<<64 - 1<<32))
	zlo := z - zhi
	rhi := float64(zhi*t.invc) - 1
	rlo := float64(zlo * t.invc)
	r := rhi + rlo

	// k*ln2 + log(c) + r
	t1 := float64(kd*ln2hi) + t.logc
	t2 := t1 + r
	lo1 := float64(kd*ln2lo) + t.logctail
	lo2 := t1 - t2 + r

	// The term with r*r.
	a := &powLogPoly
	ar := float64(a[0] * r)
	ar2 := float64(r * ar)
	ar3 := float64(r * ar2)
	arhi := float64(a[0] * rhi)
	arhi2 := float64(rhi * arhi)
	hi := t2 + arhi2
	lo3 := float64(rlo * (ar + arhi))
	lo4 := t2 - hi + arhi2

	// The other terms of log(1+r).
	p5 := a[5] + float64(r*a[6])
	p3 := a[3] + float64(r*a[4]) + float64(ar2*p5)
	p := float64(ar3 * (a[1] + float64(r*a[2]) + float64(ar2*p3)))
	lo := lo1 + lo2 + lo3 + lo4 + p
	y = hi + lo
	return y, hi - y + lo
}

// Exp returns e to the power of x.
//
// Parameters:
//   - x: the exponent.
func Exp(x float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return math.Exp(x)
	}
	return expTail(x, 0, 0)
}

// expTail returns exp(x+tail).
//
// Parameters:
//   - x: the exponent, which must be finite.
//   - xtail: a small addition to x.
//   - signBias: expSignBias for a negative result, or 0.
func expTail(x, xtail float64, signBias uint64) float64 {
	const minimum = 0x3c9 // The exponent of 2^-54.
	abstop := top12(x) & 0x7ff
	if abstop-minimum >= 0x408-minimum { // 512 has the exponent 0x408.
		if abstop < minimum {
			if signBias != 0 {
				return -(1 + x)
			}
			return 1 + x
		}
		if abstop >= 0x409 { // |x| >= 1024
			result := math.Inf(1)
			if x < 0 {
				result = 0
			}
			if signBias != 0 {
				result = -result
			}
			return result
		}
		abstop = 0 // The scale can be too large or too small. Refer to scaleSpecial.
	}

	// exp(x) = 2^(k/N) * exp(r), with a small r.
	kd := float64(invLn2N*x) + expShift
	ki := math.Float64bits(kd)
	kd -= expShift
	r := x + float64(kd*negLn2hiN) + float64(kd*negLn2loN)
	r += xtail
	index := 2 * (ki & tableMask)
	tail := math.Float64frombits(expTable[index])
	sbits := expTable[index+1] + (ki+signBias)<<(mantissaBits-tableBits)

	c := &expPoly
	r2 := float64(r * r)
	tmp := tail + r + float64(r2*(c[0]+float64(r*c[1]))) + float64(float64(r2*r2)*(c[2]+float64(r*c[3])))
	if abstop == 0 {
		return scaleSpecial(tmp, sbits, ki)
	}
	scale := math.Float64frombits(sbits)
	return scale + float64(scale*tmp)
}

// scaleSpecial returns scale*(1+tmp) if the exponent of the result can be too large or too small.
//
// Parameters:
//   - tmp: the value to multiply the scale by, minus 1.
//   - sbits: the bits of the scale. Its exponent can have an overflow into the sign.
//   - ki: the integer part of the exponent. Its sign tells which limit is near.
func scaleSpecial(tmp float64, sbits, ki uint64) float64 {
	if ki&0x80000000 == 0 {
		scale := math.Float64frombits(sbits - 1009<<mantissaBits)
		return 0x1p1009 * (scale + float64(scale*tmp))
	}
	sbits += 1022 << mantissaBits
	scale := math.Float64frombits(sbits)
	y := scale + float64(scale*tmp)
	if math.Abs(y) < 1 {
		// Round y to the precision of the subnormal result, so that there is only one rounding.
		one := math.Copysign(1, y)
		lo := scale - y + float64(scale*tmp)
		hi := one + y
		lo = one - hi + y + lo
		y = hi + lo - one
		if y == 0 {
			y = math.Float64frombits(sbits & signBit)
		}
	}
	return 0x1p-1022 * y
}

// Log returns the natural logarithm of x.
//
// Parameters:
//   - x: the number.
func Log(x float64) float64 {
	const (
		nearOneLow  = 1 - 0x1p-4
		nearOneHigh = 1 + 0x1.09p-4
	)
	if x >= nearOneLow && x < nearOneHigh {
		return logNearOne(x - 1)
	}
	ix := math.Float64bits(x)
	if ix-0x0010<<48 >= (0x7ff0-0x0010)<<48 {
		if x <= 0 || math.IsNaN(x) || math.IsInf(x, 1) {
			return math.Log(x)
		}
		ix = math.Float64bits(x * 0x1p52) // Normalize a subnormal number.
		ix -= 52 << mantissaBits
	}

	// x = 2^k z, where z is near the center c of an interval of the table.
	const offset = 0x3fe6000000000000
	tmp := ix - offset
	t := &logTable[tmp>>(mantissaBits-tableBits)&tableMask]
	kd := float64(int64(tmp) >> mantissaBits)
	z := math.Float64frombits(ix - tmp&(0xfff<<mantissaBits))
	r := float64((z - t.chi - t.clo) * t.invc)

	w := float64(kd*ln2hi) + t.logc
	hi := w + r
	lo := w - hi + r + float64(kd*ln2lo)
	a := &logPoly
	r2 := float64(r * r)
	p := a[1] + float64(r*a[2]) + float64(r2*(a[3]+float64(r*a[4])))
	return lo + float64(r2*a[0]) + float64(float64(r*r2)*p) + hi
}

// logNearOne returns log(1+r) for a small r.
//
// Parameters:
//   - r: the difference from 1.
func logNearOne(r float64) float64 {
	b := &logPoly1
	r2 := float64(r * r)
	r3 := float64(r * r2)
	p7 := b[7] + float64(r*b[8]) + float64(r2*b[9]) + float64(r3*b[10])
	p4 := b[4] + float64(r*b[5]) + float64(r2*b[6]) + float64(r3*p7)
	y := float64(r3 * (b[1] + float64(r*b[2]) + float64(r2*b[3]) + float64(r3*p4)))

	// Calculate r - r*r/2 in two parts.
	w := float64(r * 0x1p27)
	rhi := r + w - w
	rlo := r - rhi
	w = float64(float64(rhi*rhi) * b[0])
	hi := r + w
	lo := r - hi + w
	lo += float64(float64(b[0]*rlo) * (rhi + r))
	return y + lo + hi
}
