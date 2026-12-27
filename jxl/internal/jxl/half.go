package jxl

import "math"

// HalfToFloat converts the bits of an IEEE half precision number to single precision. The result is exact.
func HalfToFloat(h uint16) float32 {
	sign := uint32(h&0x8000) << 16
	magnitude := uint32(h & 0x7fff)
	switch {
	case magnitude >= 0x7c00: // infinity or NaN
		return math.Float32frombits(sign | 0x7f800000 | magnitude&0x3ff<<13)
	case magnitude < 0x400: // zero or a subnormal number
		return math.Float32frombits(sign | math.Float32bits(float32(magnitude)*(1.0/(1<<24))))
	}
	return math.Float32frombits(sign | magnitude<<13 + (127-15)<<23)
}

// FloatToHalf converts a single precision number to the bits of the nearest IEEE half precision number. A number that
// is too large becomes infinity.
func FloatToHalf(f float32) uint16 {
	bits := math.Float32bits(f)
	sign := uint16(bits >> 16 & 0x8000)
	magnitude := bits & 0x7fffffff
	switch {
	case magnitude > 0x7f800000: // NaN
		return sign | 0x7e00
	case magnitude >= 0x477ff000: // rounds to a number above the largest half
		return sign | 0x7c00
	case magnitude < 0x38800000: // zero or a subnormal half: the unit is 2^-24
		scaled := float64(math.Float32frombits(magnitude)) * (1 << 24)
		return sign | uint16(math.RoundToEven(scaled))
	}
	// Remove 13 bits and round to the nearest even number. A carry moves to the exponent correctly.
	rounded := magnitude - (127-15)<<23
	rounded += 0xfff + rounded>>13&1
	return sign | uint16(rounded>>13)
}
