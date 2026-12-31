// Ported from libass 0.17.5: ass_utils.c.
// Copyright (C) 2006 Evgeniy Stepanov <eugeni.stepanov@gmail.com>

package ass

import "math/bits"

// Color is a color with the bytes red, green, blue and transparency, from the most
// significant byte to the least. The transparency 255 is an invisible color.
type Color uint32

// Transparency returns the transparency, from 0 to 255.
func (c Color) Transparency() uint8 { return uint8(c) }

// parseColor converts a color field of a style, which starts with the
// transparency and has red at the end.
func parseColor(s string) Color { return reverseColor(parseField(s)) }

// reverseColor converts a number that has red in the last byte.
func reverseColor(v int32) Color { return Color(bits.ReverseBytes32(uint32(v))) }

// blend calculates the value between two values.
//
// Parameters:
//   - to, from: the two values.
//   - part: 1 gives the value to, and 0 gives the value from.
func blend(to, from, part float64) float64 {
	return float64((1-part)*from) + float64(to*part)
}

// blendColor changes the color toward another color. The transparency stays.
//
// Parameters:
//   - to: the other color.
//   - part: 1 replaces the color, and 0 keeps it.
func (c *Color) blendColor(to Color, part float64) {
	result := uint32(*c) & 0xFF
	for shift := 8; shift <= 24; shift += 8 {
		// The bytes keep their position in the reversed color, because this has an
		// effect on the rounding.
		mask := uint32(0xFF) << (24 - shift)
		value := toInt32(blend(float64(bits.ReverseBytes32(uint32(to))&mask), float64(bits.ReverseBytes32(uint32(*c))&mask), part))
		result |= bits.ReverseBytes32(uint32(value) & mask)
	}
	*c = Color(result)
}

// blendTransparency changes the transparency toward another value.
//
// Parameters:
//   - to: the other value.
//   - part: 1 replaces the transparency, and 0 keeps it.
func (c *Color) blendTransparency(to int32, part float64) {
	value := toInt32(blend(float64(uint32(to)), float64(c.Transparency()), part))
	*c = *c&^0xFF | Color(uint8(value))
}

// fade makes the color more transparent.
//
// Parameters:
//   - fade: the transparency of the fade. A value that is not positive has no effect.
func (c *Color) fade(fade int) {
	if fade <= 0 {
		return
	}
	a, b := uint32(c.Transparency()), uint32(fade)
	c.blendTransparency(int32(a-uint32((uint64(a)*uint64(b)+0x7F)/0xFF)+b), 1)
}
