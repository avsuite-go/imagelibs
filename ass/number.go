// Ported from libass 0.17.5: ass_strtod.c, ass_string.c and ass_utils.c. LICENSE has
// the special licence of the first file.
// Copyright (c) 1988-1993 The Regents of the University of California.
// Copyright (c) 1994 Sun Microsystems, Inc.
// Copyright (c) 2016 Oleg Oshmyan <chortos@inbox.lv>
// Copyright (C) 2006 Evgeniy Stepanov <eugeni.stepanov@gmail.com>
// Copyright (C) 2009-2015 Grigori Goronzy <greg@chown.ath.cx>

package ass

import (
	"math"
	"strings"
)

// isSpace tells if c is a white space character of the C language.
func isSpace(c byte) bool { return c == ' ' || c >= '\t' && c <= '\r' }

// isDigit tells if c is a decimal digit.
func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// at returns the byte at a position of a text, or 0 after its end.
func at(s string, i int) byte {
	if i < len(s) {
		return s[i]
	}
	return 0
}

// lower returns the small letter for a capital letter of ASCII.
func lower(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

// lowerASCII replaces the capital letters of ASCII in a text with small letters.
func lowerASCII(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

// equalFold tells if two texts are equal when the case of ASCII letters has no
// effect.
func equalFold(a, b string) bool { return len(a) == len(b) && hasPrefixFold(a, b) }

// hasPrefixFold tells if a text starts with prefix when the case of ASCII letters
// has no effect.
func hasPrefixFold(s, prefix string) bool {
	if len(s) < len(prefix) {
		return false
	}
	for i := range len(prefix) {
		if lower(s[i]) != lower(prefix[i]) {
			return false
		}
	}
	return true
}

// blanks are the characters that the format ignores around a value.
const blanks = " \t"

// powersOf10 has the values 10 to the power of 1, 2, 4 and so on.
var powersOf10 = [...]float64{10, 100, 1e4, 1e8, 1e16, 1e32, 1e64, 1e128, 1e256}

// negativePowersOf10 has the values 10 to the power of -1, -2, -4 and so on.
var negativePowersOf10 = [...]float64{0.1, 0.01, 1e-4, 1e-8, 1e-16, 1e-32, 1e-64, 1e-128, 1e-256}

// power multiplies the powers in a table that the bits of an exponent select.
func power(table *[9]float64, exponent int) float64 {
	result := 1.0
	for i := 0; exponent != 0; i, exponent = i+1, exponent>>1 {
		if exponent&1 != 0 {
			result *= table[i]
		}
	}
	return result
}

// parseSign reads white space and a sign.
//
// Parameters:
//   - s: the text.
//
// Results: the position after the sign, and true for a minus sign.
func parseSign(s string) (pos int, negative bool) {
	for isSpace(at(s, pos)) {
		pos++
	}
	if c := at(s, pos); c == '-' || c == '+' {
		return pos + 1, c == '-'
	}
	return pos, false
}

// parseFloat converts the number at the start of a text. The result is 0 if there
// is no number.
//
// The function uses the algorithm of the original, which does not always give the
// nearest number. strconv.ParseFloat is thus not equal.
//
// Parameters:
//   - s: the text.
func parseFloat(s string) float64 {
	value, _ := scanFloat(s)
	return value
}

// scanFloat is parseFloat with a second result: the position after the number, or 0 if
// there is no number.
func scanFloat(s string) (value float64, next int) {
	const (
		maxExponent    = 511 // A larger exponent always gives 0 or infinity.
		limit          = 1e8 // The digits before the exponent cannot compensate a larger one.
		maxDigits      = 18  // More digits have no effect.
		largestDecimal = 308 // The largest exponent of a float64.
	)
	pos, negative := parseSign(s)

	// Find the first digit that is not zero, and the decimal point.
	start, size, point, zeros := pos, 0, -1, -1
	for ; ; size++ {
		if c := at(s, start+size); c == '.' && point < 0 {
			point = size
		} else if !isDigit(c) {
			break
		} else if c != '0' && zeros < 0 {
			zeros = size
		}
	}
	end := start + size
	if zeros < 0 {
		zeros = size
	}
	digits := s[start+zeros : end]
	if point < 0 {
		point = size
	} else {
		size--
		if point < zeros {
			zeros--
		}
	}
	size = min(size, zeros+maxDigits)
	if size == 0 {
		return 0, 0
	}
	exponent := point - size
	size -= zeros

	// Two integers of 9 digits contain the number.
	var parts [2]int
	for i, left := 0, size; left > 0; i++ {
		if digits[i] == '.' {
			continue
		}
		part := &parts[1]
		if left > 9 {
			part = &parts[0]
		}
		*part = *part*10 + int(digits[i]-'0')
		left--
	}
	fraction := float64(1e9*float64(parts[0])) + float64(parts[1])

	if c := at(s, end); c == 'e' || c == 'E' {
		end++
		sign := 1
		if c := at(s, end); c == '-' || c == '+' {
			end++
			if c == '-' {
				sign = -1
			}
		}
		written := 0
		for ; isDigit(at(s, end)); end++ {
			written = min(written*10+int(s[end]-'0'), limit)
		}
		exponent += sign * written
	}
	exponent = min(max(exponent, -maxExponent), maxExponent)
	switch {
	case exponent >= 0:
		fraction *= power(&powersOf10, exponent)
	case exponent >= -largestDecimal:
		fraction /= power(&powersOf10, -exponent)
	default:
		// Make the fraction smaller than 1 first, because the power can be too small.
		fraction /= power(&powersOf10, size)
		fraction *= power(&negativePowersOf10, -exponent-size)
	}
	if negative {
		return -fraction, end
	}
	return fraction, end
}

// digit returns the value of a digit, or a large number if c is not a digit.
func digit(c byte) uint32 {
	switch c = lower(c); {
	case isDigit(c):
		return uint32(c - '0')
	case c >= 'a' && c <= 'z':
		return uint32(c-'a') + 10
	}
	return math.MaxUint32
}

// parseInt converts the whole number at the start of a text. It has the rules of
// the C function strtoll. The result is 0 if there is no number.
//
// Parameters:
//   - s: the text.
//   - base: 10 or 16. With 16, the number can have the prefix "0x".
//
// Results: the number, and the position after it.
func parseInt(s string, base uint32) (value int64, end int) {
	pos, negative := parseSign(s)
	if base == 16 && at(s, pos) == '0' && lower(at(s, pos+1)) == 'x' && digit(at(s, pos+2)) < base {
		pos += 2
	}
	if digit(at(s, pos)) >= base {
		return 0, 0
	}
	overflow := false
	for ; digit(at(s, pos)) < base; pos++ {
		d := int64(digit(s[pos]))
		if overflow || value > (math.MaxInt64-d)/int64(base) {
			overflow = true
			continue
		}
		value = value*int64(base) + d
	}
	switch {
	case overflow && negative:
		return math.MinInt64, pos
	case overflow:
		return math.MaxInt64, pos
	case negative:
		return -value, pos
	}
	return value, pos
}

// parseInt32 converts the whole number at the start of a text and limits it to 32
// bits.
//
// Parameters:
//   - s: the text.
//   - base: 10 or 16.
func parseInt32(s string, base uint32) int32 {
	value, _ := parseInt(s, base)
	return int32(min(max(value, math.MinInt32), math.MaxInt32))
}

// parseField converts the number in a field of a script. If the number is too large,
// the result has only its last 32 bits.
//
// Parameters:
//   - s: the field. The prefix "&H" or "0x" marks a hexadecimal number.
func parseField(s string) int32 {
	base := uint32(10)
	if hasPrefixFold(s, "&h") || hasPrefixFold(s, "0x") {
		s, base = s[2:], 16
	}
	s = strings.TrimLeft(s, blanks)
	negative := at(s, 0) == '-'
	if negative || at(s, 0) == '+' {
		s = s[1:]
	}
	if base == 16 && hasPrefixFold(s, "0x") {
		s = s[2:]
	}
	value := uint32(0)
	for i := 0; digit(at(s, i)) < base; i++ {
		value = value*base + digit(s[i])
	}
	if negative {
		value = -value
	}
	return int32(value)
}

// parseBool converts a field that is "yes" or a number. A number larger than 0 is
// true.
func parseBool(s string) bool {
	s = strings.TrimLeft(s, blanks)
	value, _ := parseInt(s, 10)
	return hasPrefixFold(s, "yes") || value > 0
}

// parseTime converts a time in the format "h:mm:ss.cc" to milliseconds. The result
// is 0 if the format is wrong.
func parseTime(s string) int64 {
	var fields [4]int64
	for i, separator := range [...]byte{0, ':', ':', '.'} {
		if separator != 0 {
			if at(s, 0) != separator {
				return 0
			}
			s = s[1:]
		}
		value, end := parseInt(s, 10)
		if end == 0 {
			return 0
		}
		fields[i], s = int64(int32(value)), s[end:]
	}
	return ((fields[0]*60+fields[1])*60+fields[2])*1000 + fields[3]*10
}

// toInt32 converts a number as an x86 processor does: a number that has no int32
// value gives the smallest one.
func toInt32(v float64) int32 {
	if v > math.MinInt32 && v < math.MaxInt32+1 {
		return int32(v)
	}
	return math.MinInt32 // Also if v is not a number.
}
