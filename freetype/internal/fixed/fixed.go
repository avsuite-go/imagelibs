// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/base/ftcalc.c of FreeType 2.14.3.

// Package fixed has the arithmetic with fixed-point numbers that all parts of the library use.
//
// The numbers have 64 bits, as in the C library on a 64-bit system. The names of the formats tell the number of bits
// before and after the binary point: 16.16 for scales and matrices, 26.6 for positions in pixels.
package fixed

import "math/bits"

// One is the value 1 in the format 16.16.
const One = 0x10000

// overflow is the result of a division by zero.
const overflow = 0x7FFFFFFF

// Abs returns the absolute value of x.
func Abs(x int64) int64 {
	if x < 0 {
		return -x
	}
	return x
}

// split returns the absolute value of x, and the sign s multiplied by the sign of x.
func split(x, s int64) (uint64, int64) {
	if x < 0 {
		return -uint64(x), -s
	}
	return uint64(x), s
}

// MulDiv returns a*b/c, rounded to the nearest integer.
func MulDiv(a, b, c int64) int64 {
	ua, s := split(a, 1)
	ub, s := split(b, s)
	uc, s := split(c, s)
	if uc == 0 {
		return s * overflow
	}
	return s * int64((ua*ub+uc>>1)/uc)
}

// MulDivFloor returns a*b/c, rounded to zero.
func MulDivFloor(a, b, c int64) int64 {
	ua, s := split(a, 1)
	ub, s := split(b, s)
	uc, s := split(c, s)
	if uc == 0 {
		return s * overflow
	}
	return s * int64(ua*ub/uc)
}

// Mul multiplies a by the 16.16 number b. The result has the format of a.
func Mul(a, b int64) int64 {
	ab := a * b
	return (ab + 0x8000 + ab>>63) >> 16
}

// Div divides a by b. The result has the format 16.16 if a and b have the same format.
func Div(a, b int64) int64 {
	ua, s := split(a, 1)
	ub, s := split(b, s)
	if ub == 0 {
		return s * overflow
	}
	return s * int64((ua<<16+ub>>1)/ub)
}

// Round rounds a 16.16 number to an integer. The result keeps the format 16.16.
func Round(a int64) int64 {
	if a < 0 {
		return (a + 0x7FFF) &^ 0xFFFF
	}
	return (a + 0x8000) &^ 0xFFFF
}

// PixFloor rounds a 26.6 number down to a full pixel.
func PixFloor(x int64) int64 { return x &^ 63 }

// PixRound rounds a 26.6 number to the nearest full pixel.
func PixRound(x int64) int64 { return (x + 32) &^ 63 }

// PixCeil rounds a 26.6 number up to a full pixel.
func PixCeil(x int64) int64 { return (x + 63) &^ 63 }

// PadRound rounds x to the nearest multiple of n. The number n is a power of two.
func PadRound(x, n int64) int64 { return (x + n/2) &^ (n - 1) }

// MSB returns the index of the highest bit of z that is set.
func MSB(z uint32) int {
	return 31 - bits.LeadingZeros32(z)
}

// Sqrt returns the square root of a 16.16 number in the same format.
func Sqrt(v uint32) uint32 {
	if v == 0 {
		return 0
	}
	r := uint64(v)<<16 - 1
	q := uint32(1) << ((17 + MSB(v)) >> 1)
	for {
		t := q
		q = (t + uint32(r/uint64(t)) + 1) >> 1
		if q == t {
			return q
		}
	}
}

// roughLength returns an approximate length of the vector (x, y).
func roughLength(x, y int64) int64 {
	x, y = Abs(x), Abs(y)
	if x > y {
		return x + 3*y>>3
	}
	return y + 3*x>>3
}

// CornerIsFlat tells if the direction almost does not change between two vectors.
//
// Parameters:
//   - inX, inY: the vector before the corner.
//   - outX, outY: the vector after the corner.
func CornerIsFlat(inX, inY, outX, outY int64) bool {
	sum := roughLength(inX+outX, inY+outY)
	return roughLength(inX, inY)+roughLength(outX, outY)-sum < sum>>4
}
