// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) Contributors to the OpenEXR Project.
//
// Ported from OpenEXR 3.5.5: external/Imath (half.h), src/lib/OpenEXRCore/internal_coding.h

package openexr

import (
	"encoding/binary"
	"math"
)

// Half is a floating-point number with 16 bits: 1 bit for the sign, 5 bits for the exponent and 10 bits for the fraction.
type Half uint16

const (
	halfExponent = 0x7c00 // The bits of the exponent. They are all set for infinity and NaN.
	halfFraction = 0x03ff
	halfSign     = 0x8000

	// maxHalf is the largest finite value.
	maxHalf = 65504
)

// HalfOf returns the nearest Half. A value in the middle of two numbers goes to the number whose last bit is zero.
func HalfOf(f float32) Half {
	b := math.Float32bits(f)
	sign := Half(b >> 16 & halfSign)
	b &= 0x7fffffff
	switch {
	case b >= 0x7f800000: // Infinity and NaN. A NaN keeps the start of its fraction.
		fraction := Half(b >> 13 & halfFraction)
		if b > 0x7f800000 && fraction == 0 {
			fraction = 1
		}
		return sign | halfExponent | fraction
	case b >= 0x477ff000: // Too large.
		return sign | halfExponent
	case b >= 0x38800000: // Usual numbers. The addend rounds to the nearest number, and to an even number in the middle.
		b -= 0x38000000
		return sign | Half((b+0x0fff+b>>13&1)>>13)
	case b < 0x33000001: // Too small.
		return sign
	}
	// Numbers without a leading one.
	shift := 126 - b>>23
	fraction := b&0x7fffff | 0x800000
	result := fraction >> shift
	rest := fraction << (32 - shift)
	if rest > 1<<31 || rest == 1<<31 && result&1 == 1 {
		result++
	}
	return sign | Half(result)
}

// Float32 returns the same number with 32 bits.
func (h Half) Float32() float32 {
	sign, b := uint32(h&halfSign)<<16, uint32(h&^halfSign)
	switch {
	case b >= halfExponent:
		b = b<<13 | 0x7f800000
	case b >= 0x0400:
		b = b<<13 + 0x38000000
	case b != 0:
		// Numbers without a leading one are multiples of the smallest number. This product is exact.
		b = math.Float32bits(float32(b) * 0x1p-24)
	}
	return math.Float32frombits(sign | b)
}

// isFinite tells if the number is not infinity or NaN.
func (h Half) isFinite() bool { return h&halfExponent != halfExponent }

// round keeps only the first bits of the fraction.
//
// Parameters:
//   - n: the number of bits, less than 10.
func (h Half) round(n uint) Half {
	e := h &^ halfSign >> (9 - n)
	e = (e + e&1) << (9 - n)
	if e >= halfExponent {
		// Do not increase a large number to infinity.
		e = h &^ halfSign >> (10 - n) << (10 - n)
	}
	return h&halfSign | e
}

// getHalf reads a number from a byte slice.
func getHalf(b []byte) Half { return Half(binary.LittleEndian.Uint16(b)) }

// putHalf writes a number to a byte slice.
func putHalf(b []byte, h Half) { binary.LittleEndian.PutUint16(b, uint16(h)) }
