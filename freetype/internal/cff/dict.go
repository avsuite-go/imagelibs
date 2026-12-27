// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/cff/cffparse.c and src/cff/cfftoken.h of FreeType 2.14.3.

package cff

import (
	"math"

	"github.com/avsuite-go/imagelibs/freetype/internal/data"
	"github.com/avsuite-go/imagelibs/freetype/internal/fixed"
	"github.com/avsuite-go/imagelibs/freetype/internal/font"
	"github.com/avsuite-go/imagelibs/freetype/internal/outline"
	"github.com/avsuite-go/imagelibs/freetype/internal/postscript"
)

const (
	stackSize  = 96
	stackSize2 = 513 // for CFF2 fonts
	noString   = 0xFFFF
	largest    = 0x7FFFFFFF // the result for a number that is too large
	escape     = 0x100      // the bit for operators with two bytes
)

// fontDict has the properties of a font, or of one part of a CID font.
type fontDict struct {
	fullName, familyName, weight, cidName int64
	fixedPitch                            int64
	italicAngle                           int64
	underlinePosition, underlineThickness int64
	charstringType                        int64
	hasMatrix                             bool
	matrix                                fixed.Matrix
	offset                                fixed.Vector
	unitsPerEM                            int64
	box                                   outline.Box
	charset, encoding, charstrings        int64 // positions in the file
	privateSize, private                  int64
	isCID                                 bool
	parts, partSelect                     int64
	variations                            int64
}

// newFontDict returns a fontDict with the default values.
func newFontDict() fontDict {
	return fontDict{
		fullName: noString, familyName: noString, weight: noString, cidName: noString,
		underlinePosition: -100, underlineThickness: 50, charstringType: 2, matrix: fixed.Identity,
	}
}

// privateDict has the properties of a font that the hints use.
type privateDict struct {
	postscript.Private
	seed        int64
	subroutines int64
	region      int64
	regions     []int // the number of additional values for each region index
	blended     bool
}

// operand is a number of a dictionary. The bytes start with the number, and go to the end of the dictionary.
type operand data.Bytes

// operands are the numbers before an operator.
type operands []operand

// handler processes an operator. It returns the operands that stay for the next operator.
type handler[T any] func(d *T, a operands) (operands, error)

// handlers has the functions for the operators of a dictionary.
type handlers[T any] map[int]handler[T]

// number returns a handler that stores an integer.
//
// Parameters:
//   - field: returns the variable.
func number[T any](field func(d *T) *int64) handler[T] {
	return func(d *T, a operands) (operands, error) {
		*field(d) = a[0].integer()
		return nil, nil
	}
}

// zones returns a handler that stores zones. Each number is the distance from the previous number.
//
// Parameters:
//   - field: returns the variable.
//   - limit: the maximum number of edges.
func zones(field func(d *privateDict) *postscript.Zones, limit int) handler[privateDict] {
	return func(d *privateDict, a operands) (operands, error) {
		z := field(d)
		z.Count = min(len(a), limit)
		sum := int64(0)
		for i := range z.Count {
			sum += a[i].fixed(0)
			z.Edges[i] = int32(sum)
		}
		return nil, nil
	}
}

// topHandlers has the operators of the main dictionary and of the dictionaries for the parts of a CID font.
var topHandlers = handlers[fontDict]{
	2:             number(func(d *fontDict) *int64 { return &d.fullName }),
	3:             number(func(d *fontDict) *int64 { return &d.familyName }),
	4:             number(func(d *fontDict) *int64 { return &d.weight }),
	5:             (*fontDict).setBox,
	15:            number(func(d *fontDict) *int64 { return &d.charset }),
	16:            number(func(d *fontDict) *int64 { return &d.encoding }),
	17:            number(func(d *fontDict) *int64 { return &d.charstrings }),
	18:            (*fontDict).setPrivate,
	escape | 0x01: number(func(d *fontDict) *int64 { return &d.fixedPitch }),
	escape | 0x02: number(func(d *fontDict) *int64 { return &d.italicAngle }),
	escape | 0x03: number(func(d *fontDict) *int64 { return &d.underlinePosition }),
	escape | 0x04: number(func(d *fontDict) *int64 { return &d.underlineThickness }),
	escape | 0x06: number(func(d *fontDict) *int64 { return &d.charstringType }),
	escape | 0x07: (*fontDict).setMatrix,
	escape | 0x1E: (*fontDict).setCID,
	escape | 0x24: number(func(d *fontDict) *int64 { return &d.parts }),
	escape | 0x25: number(func(d *fontDict) *int64 { return &d.partSelect }),
	escape | 0x26: number(func(d *fontDict) *int64 { return &d.cidName }),
}

// topHandlers2 has the operators of the main dictionary of a CFF2 font.
var topHandlers2 = handlers[fontDict]{
	17:            topHandlers[17],
	24:            number(func(d *fontDict) *int64 { return &d.variations }),
	escape | 0x07: topHandlers[escape|0x07],
	escape | 0x24: topHandlers[escape|0x24],
	escape | 0x25: topHandlers[escape|0x25],
}

// partHandlers2 has the operators of the dictionary for a part of a CFF2 font.
var partHandlers2 = handlers[fontDict]{18: topHandlers[18], escape | 0x07: topHandlers[escape|0x07]}

// privateHandlers has the operators that the hints use.
var privateHandlers = handlers[privateDict]{
	6:  zones(func(d *privateDict) *postscript.Zones { return &d.BlueValues }, 14),
	7:  zones(func(d *privateDict) *postscript.Zones { return &d.OtherBlues }, 10),
	8:  zones(func(d *privateDict) *postscript.Zones { return &d.FamilyBlues }, 14),
	9:  zones(func(d *privateDict) *postscript.Zones { return &d.FamilyOtherBlues }, 10),
	19: number(func(d *privateDict) *int64 { return &d.subroutines }),
	escape | 0x09: func(d *privateDict, a operands) (operands, error) {
		d.BlueScale = a[0].fixed(3)
		return nil, nil
	},
	escape | 0x0A: func(d *privateDict, a operands) (operands, error) {
		d.BlueShift = smallOr(a[0].integer(), 7)
		return nil, nil
	},
	escape | 0x0B: func(d *privateDict, a operands) (operands, error) {
		d.BlueFuzz = smallOr(a[0].integer(), 1)
		return nil, nil
	},
	escape | 0x11: func(d *privateDict, a operands) (operands, error) {
		d.LanguageGroup = int(a[0].integer())
		return nil, nil
	},
}

// privateHandlers1 has the additional operators of CFF fonts.
var privateHandlers1 = handlers[privateDict]{
	20: func(d *privateDict, a operands) (operands, error) {
		d.DefaultWidth = int32(a[0].integer())
		return nil, nil
	},
	21: func(d *privateDict, a operands) (operands, error) {
		d.NominalWidth = int32(a[0].integer())
		return nil, nil
	},
	escape | 0x13: number(func(d *privateDict) *int64 { return &d.seed }),
}.with(privateHandlers)

// privateHandlers2 has the additional operators of CFF2 fonts.
var privateHandlers2 = handlers[privateDict]{22: (*privateDict).setRegion, 23: (*privateDict).blend}.with(privateHandlers)

// with adds the handlers of more to h.
func (h handlers[T]) with(more handlers[T]) handlers[T] {
	for op, f := range more {
		h[op] = f
	}
	return h
}

// smallOr returns v, or other if v is not in the range from 0 to 1000.
func smallOr(v, other int64) int32 {
	if v < 0 || v > 1000 {
		return int32(other)
	}
	return int32(v)
}

// parse reads a dictionary.
//
// Parameters:
//   - d: receives the values.
//   - b: the dictionary.
//   - limit: the maximum number of operands.
func (h handlers[T]) parse(d *T, b data.Bytes, limit int) error {
	var stack operands
	for p := 0; p < len(b); p++ {
		op := int(b[p])
		if len(stack) >= limit {
			return font.ErrFont
		}
		if op >= 27 && op != 31 && op != 255 {
			stack = append(stack, operand(b[p:]))
			switch {
			case op == 30:
				for p++; p < len(b) && b[p]>>4 != 15 && b[p]&15 != 15; p++ {
				}
				if p >= len(b) {
					return nil
				}
			case op == 28:
				p += 2
			case op == 29:
				p += 4
			case op > 246:
				p++
			}
			continue
		}
		if op == 12 {
			p++
			if p >= len(b) {
				return font.ErrFont
			}
			op = escape | int(b[p])
		}
		f := h[op]
		if f == nil {
			stack = stack[:0]
			continue
		}
		if len(stack) == 0 && (op < 6 || op > 9) {
			return font.ErrFont
		}
		rest, err := f(d, stack)
		if err != nil {
			return err
		}
		stack = rest
	}
	return nil
}

// integer returns the operand as an integer.
func (o operand) integer() int64 {
	if o[0] == 30 {
		return o.real(0) >> 16
	}
	b := data.Bytes(o)
	switch v := int64(o[0]); {
	case v == 28:
		return int64(b.I16(1))
	case v == 29:
		return int64(b.I32(1))
	case v < 247:
		return v - 139
	case v < 251:
		return (v-247)*256 + int64(b.U8(1)) + 108
	default:
		return -(v-251)*256 - int64(b.U8(1)) - 108
	}
}

// powers has the powers of ten.
var powers = [10]int64{1, 1e1, 1e2, 1e3, 1e4, 1e5, 1e6, 1e7, 1e8, 1e9}

// clamp returns v in the format 16.16, or the largest number if v is too large.
func clamp(v int64) int64 {
	switch {
	case v > 0x7FFF:
		return largest
	case v < -0x7FFF:
		return -largest
	}
	return v << 16
}

// fixed returns the operand in the format 16.16, multiplied by the power of ten.
func (o operand) fixed(power int) int64 {
	if o[0] == 30 {
		return o.real(power)
	}
	return clamp(o.integer() * powers[power])
}

// decimal is a number with decimal digits. Its value is digits * 10^exponent / 10^fraction.
type decimal struct {
	digits            int64
	integer, fraction int // the number of digits before and after the decimal point
	exponent          int
	negative          bool
}

// readDecimal reads a number with decimal digits. The result is false if the number has an error or is 0.
func (o operand) readDecimal() (decimal, bool) {
	var d decimal
	const full = 0xCCCCCCC // more digits are not useful
	position := 2
	next := func() (int, bool) {
		if position/2 >= len(o) {
			return 0, false
		}
		digit := int(o[position/2]>>(4-position%2*4)) & 15
		position++
		return digit, true
	}
	shift, digit, ok := 0, 0, true
	for {
		if digit, ok = next(); !ok {
			return d, false
		}
		if digit == 14 {
			d.negative = true
		} else if digit > 9 {
			break
		} else if d.digits >= full {
			shift++
		} else if digit != 0 || d.digits != 0 {
			d.integer++
			d.digits = d.digits*10 + int64(digit)
		}
	}
	if digit == 10 {
		for {
			if digit, ok = next(); !ok {
				return d, false
			}
			if digit >= 10 {
				break
			}
			if digit == 0 && d.digits == 0 {
				shift--
			} else if d.digits < full && d.fraction < 9 {
				d.fraction++
				d.digits = d.digits*10 + int64(digit)
			}
		}
	}
	if digit == 11 || digit == 12 {
		sign := 1
		if digit == 12 {
			sign = -1
		}
		for {
			if digit, ok = next(); !ok {
				return d, false
			}
			if digit >= 10 {
				break
			}
			d.exponent = min(d.exponent*10+digit, 100000)
		}
		d.exponent *= sign
	}
	d.exponent += shift
	return d, d.digits != 0
}

// signed returns v with the sign of the number.
func (d *decimal) signed(v int64) int64 {
	if d.negative {
		return -v
	}
	return v
}

// real returns an operand with decimal digits in the format 16.16, multiplied by the power of ten.
func (o operand) real(power int) int64 {
	d, ok := o.readDecimal()
	if !ok {
		return 0
	}
	exponent := d.exponent + power
	integer, fraction := d.integer+exponent, d.fraction-exponent
	if integer > 5 {
		return d.signed(largest)
	}
	if integer < -5 {
		return 0
	}
	if integer < 0 {
		d.digits /= powers[-integer]
		fraction += integer
	}
	if fraction == 10 {
		d.digits /= 10
		fraction--
	}
	if fraction > 0 {
		if d.digits/powers[fraction] > 0x7FFF {
			return 0
		}
		return d.signed(fixed.Div(d.digits, powers[fraction]))
	}
	return d.signed(clamp(d.digits * powers[-fraction]))
}

// scaled returns the operand as a 16.16 number and an exponent of ten. The number has the best precision.
func (o operand) scaled() (value int64, exponent int) {
	if o[0] != 30 {
		v := o.integer()
		if v <= 0x7FFF {
			return v << 16, 0
		}
		digits := 5
		for digits < len(powers) && v >= powers[digits] {
			digits++
		}
		return divideScaled(v, digits, 0)
	}
	d, ok := o.readDecimal()
	if !ok {
		return 0, 0
	}
	digits, exponent := d.fraction+d.integer, d.exponent+d.integer
	if digits > 5 {
		value, exponent = divideScaled(d.digits, digits, exponent-digits)
		return d.signed(value), exponent
	}
	if d.digits > 0x7FFF {
		return d.signed(fixed.Div(d.digits, 10)), exponent - digits + 1
	}
	if shift := min(exponent, 5) - digits; exponent > 0 && shift > 0 {
		exponent -= shift + digits
		d.digits *= powers[shift]
		if d.digits > 0x7FFF {
			d.digits /= 10
			exponent++
		}
	} else {
		exponent -= digits
	}
	return d.signed(d.digits << 16), exponent
}

// divideScaled returns v with four or five digits before the binary point, and the exponent of ten.
//
// Parameters:
//   - v: the number.
//   - digits: the number of digits of v.
//   - exponent: the exponent of v.
func divideScaled(v int64, digits, exponent int) (int64, int) {
	shift := digits - 5
	if v/powers[shift] > 0x7FFF {
		shift++
	}
	return fixed.Div(v, powers[shift]), exponent + shift
}

// setMatrix reads the matrix from font units to the em square.
func (d *fontDict) setMatrix(a operands) (operands, error) {
	if len(a) < 6 {
		return nil, font.ErrFont
	}
	d.hasMatrix = true
	d.matrix, d.offset, d.unitsPerEM = fixed.Identity, fixed.Vector{}, 1
	var values [6]int64
	var exponents [6]int
	low, high := math.MaxInt, math.MinInt
	for i := range values {
		values[i], exponents[i] = a[i].scaled()
		if values[i] != 0 {
			low, high = min(low, exponents[i]), max(high, exponents[i])
		}
	}
	if high < -9 || high > 0 || high-low < 0 || high-low > 9 {
		return nil, nil
	}
	for i, v := range values {
		if v == 0 {
			continue
		}
		divisor := powers[high-exponents[i]]
		if v < 0 {
			values[i] = (v - divisor>>1) / divisor
		} else {
			values[i] = (v + divisor>>1) / divisor
		}
	}
	m := fixed.Matrix{XX: values[0], YX: values[1], XY: values[2], YY: values[3]}
	if m.Valid() {
		d.matrix, d.offset, d.unitsPerEM = m, fixed.Vector{X: values[4], Y: values[5]}, powers[-high]
	}
	return nil, nil
}

// setBox reads the box of all glyphs.
func (d *fontDict) setBox(a operands) (operands, error) {
	if len(a) < 4 {
		return nil, font.ErrFont
	}
	edge := func(i int) int64 { return fixed.Round(a[i].fixed(0)) }
	d.box = outline.Box{XMin: edge(0), YMin: edge(1), XMax: edge(2), YMax: edge(3)}
	return nil, nil
}

// setPrivate reads the position of the private dictionary.
func (d *fontDict) setPrivate(a operands) (operands, error) {
	if len(a) < 2 || a[0].integer() < 0 || a[1].integer() < 0 {
		return nil, font.ErrFont
	}
	d.privateSize, d.private = a[0].integer(), a[1].integer()
	return nil, nil
}

// setCID marks a font that has numbers instead of glyph names.
func (d *fontDict) setCID(a operands) (operands, error) {
	if len(a) < 3 {
		return nil, font.ErrFont
	}
	d.isCID = a[0].integer() != noString
	return nil, nil
}

// setRegion selects the number of additional values for blend.
func (d *privateDict) setRegion(a operands) (operands, error) {
	if d.blended {
		return nil, font.ErrFont
	}
	d.region = a[0].integer()
	return nil, nil
}

// blend keeps the values of the default design, and removes the differences of the other designs.
func (d *privateDict) blend(a operands) (operands, error) {
	last := len(a) - 1
	count := a[last].integer()
	if d.region < 0 || d.region >= int64(len(d.regions)) || count < 0 || count > stackSize2 {
		return nil, font.ErrFont
	}
	differences := int(count) * d.regions[d.region]
	if int(count)+differences > last {
		return nil, font.ErrFont
	}
	d.blended = true
	return a[:last-differences], nil
}
