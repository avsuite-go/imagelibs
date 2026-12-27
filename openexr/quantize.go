// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) DreamWorks Animation LLC and Contributors of the OpenEXR Project.
//
// Ported from OpenEXR 3.5.5: src/lib/OpenEXRCore/internal_dwa_encoder.h

package openexr

import "math/bits"

// This file selects simple numbers for the coefficients. A number is simple if few bits in it are set. Such numbers occur more
// frequently, thus the next step compresses them better.

// candidate finds the simplest number near a value.
type candidate struct {
	value     float32 // The absolute value of the coefficient.
	tolerance float32 // The error must be less than this.
	best      uint32  // The best number at this time.
	bits      int     // The number of bits that are set in it.
	delta     float32 // Its error.
}

// newCandidate starts with the initial number.
func newCandidate(source uint32, tolerance, value float32) candidate {
	return candidate{value: value, tolerance: tolerance, best: source, bits: bits.OnesCount32(source), delta: tolerance}
}

// below returns the error of a number that is not larger than the value.
func (c *candidate) below(n uint32) float32 { return c.value - Half(n).Float32() }

// above returns the error of a number that is larger than the value.
func (c *candidate) above(n uint32) float32 { return Half(n).Float32() - c.value }

// try uses a number if it is simpler than the best number, or equally simple and more accurate.
//
// Parameters:
//   - n: the number.
//   - delta: its error.
func (c *candidate) try(n uint32, delta float32) {
	count := bits.OnesCount32(n)
	if count < c.bits && delta < c.tolerance || count == c.bits && delta < c.delta {
		c.best, c.bits, c.delta = n, count, delta
	}
}

// tryBelow uses the best of some smaller numbers.
func (c *candidate) tryBelow(numbers ...uint32) {
	for _, n := range numbers {
		c.try(n, c.below(n))
	}
}

// masks has the bits that stay in a number.
//
// Parameters of [newMasks]:
//   - source: the number.
//   - power: the lowest bit that can stay.
//   - significant: the tolerance as a fraction of the number.
type masks struct {
	power uint32
	mask  uint32 // The bits from power to the highest bit.
	mask2 uint32 // The same without the bit power.
	mask3 uint32 // The same without the next higher bit, or with the next lower bit.
	extra bool   // The bits below power are less than the tolerance.
	rest  uint32 // The bits below power.
}

func newMasks(source, power, significant uint32) masks {
	m := masks{power: power, mask: -power, rest: source & (power - 1)}
	m.mask2 = m.mask ^ power
	m.extra = significant > m.rest
	if m.extra {
		m.mask3 = m.mask2 ^ power<<1
	} else {
		m.mask3 = m.mask2 ^ power>>1
	}
	return m
}

// quantize returns a simple number near a coefficient.
//
// Parameters:
//   - source: the coefficient.
//   - halfTolerance, tolerance: the largest permitted error, as two types.
func quantize(source, halfTolerance Half, tolerance float32) Half {
	sign, number := source&halfSign, uint32(source&^halfSign)
	exponent, toleranceExponent := number&halfExponent, uint32(halfTolerance&halfExponent)
	if exponent == halfExponent {
		return source
	}
	value := Half(number).Float32()
	if value < tolerance {
		return 0
	}
	difference := (exponent - toleranceExponent) >> 10
	significant := uint32(halfTolerance & halfFraction)
	if toleranceExponent == 0 {
		// The tolerance does not have a leading one.
		if significant == 0 {
			return source
		}
		c := newCandidate(number, tolerance, value)
		if difference <= 1 {
			c.nearZero(significant)
		} else {
			c.smallTolerance(max(significant>>difference, 1))
		}
		return sign | Half(c.best)
	}
	significant = (significant | 1<<10) >> difference
	if significant == 0 {
		return source
	}
	c := newCandidate(number, tolerance, value)
	switch {
	case difference > 1 || exponent == 0:
		return sign | Half(c.usual(significant))
	case difference == 0:
		c.equalExponent(significant)
	default:
		c.nextExponent(significant)
	}
	return sign | Half(c.best)
}

// smallTolerance handles a tolerance without a leading one and a much larger number.
func (c *candidate) smallTolerance(significant uint32) {
	source := c.best
	m := newMasks(source, 1<<codeLength(significant), significant)
	c.tryBelow(source&m.mask2, source&m.mask)
	for _, n := range [2]uint32{(source + m.power) & m.mask, (source + m.power<<1) & m.mask} {
		c.try(n, c.above(n))
	}
}

// nearZero handles a tolerance without a leading one and a number with almost the same exponent.
func (c *candidate) nearZero(significant uint32) {
	source := c.best
	m := newMasks(source, 1<<codeLength(significant), significant)
	switch {
	case m.extra:
		c.tryBelow(source&m.mask3, source&m.mask2, source&m.mask)
	case source&m.power != 0:
		c.tryBelow(source&m.mask2, source&m.mask3, source&m.mask)
	default:
		c.tryBelow(source&m.mask2, source&m.mask, source&m.mask3)
	}
	n := (source + m.power) & m.mask
	c.try(n, c.above(n))
}

// equalExponent handles a number and a tolerance with the same exponent.
func (c *candidate) equalExponent(significant uint32) {
	source := c.best
	m := newMasks(source, 0x0800, significant)
	if m.rest == source {
		c.tryBelow(source & m.mask3)
	} else {
		first, second := source&m.mask2, source&m.mask
		if first == second {
			first = source & m.mask3
		}
		c.tryBelow(first, second)
	}
	n := (source + m.power) & m.mask
	c.try(n, c.above(n))
}

// nextExponent handles a number whose exponent is 1 higher than that of the tolerance.
func (c *candidate) nextExponent(significant uint32) {
	source := c.best
	m := newMasks(source, 0x0400, significant)
	var first, second uint32
	switch {
	case source&m.power == 0 && m.extra:
		first, second = source&m.mask3, source&m.mask
	case source&m.power == 0:
		first, second = source&m.mask, source&m.mask3
	case m.extra:
		first, second = source&m.mask3, source&m.mask2
		if c.below(second) >= c.tolerance {
			second = source & m.mask
		}
	default:
		first, second = source&m.mask2, source&m.mask3
		if c.below(first) >= c.tolerance {
			first = source & m.mask
		}
	}
	c.tryBelow(first, second)
	n := (source + m.power) & m.mask
	c.try(n, c.above(n))
}

// usual handles the frequent case, a number that is much larger than the tolerance. It returns the best number.
func (c *candidate) usual(significant uint32) uint32 {
	source := c.best
	power := uint32(1) << codeLength(significant)
	mask, rest := -power, source&(power-1)
	below, above := source&mask, (source+power)&mask
	wide := source & (mask ^ (power | power>>1))
	if rest > significant {
		below = wide
	} else if rest == significant {
		return c.middle(below, wide, above)
	}

	belowBits, aboveBits := bits.OnesCount32(below), bits.OnesCount32(above)
	belowDelta, aboveDelta := c.below(below), c.above(above)
	switch {
	case aboveBits < belowBits:
		if aboveDelta < c.tolerance {
			return above
		} else if belowDelta < c.tolerance {
			return below
		}
	case aboveBits == belowBits:
		if belowDelta < c.tolerance {
			if aboveDelta < belowDelta {
				return above
			}
			return below
		} else if aboveDelta < c.tolerance {
			return above
		}
	default:
		if belowDelta < c.tolerance {
			return below
		} else if aboveBits < c.bits && aboveDelta < c.tolerance {
			return above
		}
	}
	return source
}

// middle handles a number whose low bits are equal to the tolerance.
//
// Parameters:
//   - below, wide: two smaller numbers. The second is for the case that the first is not accurate.
//   - above: a larger number.
func (c *candidate) middle(below, wide, above uint32) uint32 {
	aboveBits, aboveDelta := bits.OnesCount32(above), c.above(above)
	belowDelta := c.below(below)
	if belowDelta >= c.tolerance {
		below, belowDelta = wide, c.below(wide)
		if belowDelta >= c.tolerance {
			if aboveDelta < c.tolerance && aboveBits < c.bits {
				return above
			}
			return c.best
		}
	}
	belowBits := bits.OnesCount32(below)
	if aboveBits < belowBits && aboveDelta < c.tolerance || aboveBits == belowBits && aboveDelta < belowDelta {
		return above
	}
	return below
}
