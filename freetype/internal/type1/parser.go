// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/psaux/psobjs.c and src/psaux/psconv.c of FreeType 2.14.3.

package type1

import (
	"bytes"
	"math"

	"github.com/avsuite-go/imagelibs/freetype/internal/fixed"
	"github.com/avsuite-go/imagelibs/freetype/internal/font"
)

// isSpace tells if a byte is white space in PostScript.
func isSpace(c byte) bool {
	return c == ' ' || c == '\r' || c == '\n' || c == '\t' || c == '\f' || c == 0
}

// isDelimiter tells if a byte ends a PostScript token.
func isDelimiter(c byte) bool {
	return isSpace(c) || bytes.IndexByte([]byte("/()<>[]{}%"), c) >= 0
}

// isDigit tells if a byte is a decimal digit.
func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// digit returns the value of a digit or a letter. The result is at least 36 for other bytes.
func digit(c byte) int64 {
	switch {
	case isDigit(c):
		return int64(c - '0')
	case c >= 'A' && c <= 'Z':
		return int64(c-'A') + 10
	case c >= 'a' && c <= 'z':
		return int64(c-'a') + 10
	}
	return 36
}

// kind is the type of a token.
type kind int

const (
	noToken     kind = iota
	anyToken         // a number or an operator
	stringToken      // a string in round brackets
	arrayToken       // an array or a procedure
	keyToken         // a name after a slash
)

// token is a part of a PostScript program.
type token struct {
	kind kind
	text []byte // includes the brackets or the slash
}

// parser reads the tokens of a PostScript program. It does not run the program.
type parser struct {
	b   []byte
	pos int
	err error
}

// has tells if the program continues with a text.
func (p *parser) has(text string) bool { return bytes.HasPrefix(p.b[p.pos:], []byte(text)) }

// end tells if there is no more data.
func (p *parser) end() bool { return p.pos >= len(p.b) }

// fail sets the error for a damaged font, if there is no error yet.
func (p *parser) fail() {
	if p.err == nil {
		p.err = font.ErrFont
	}
}

// skipSpaces moves to the next byte that is not white space and not a comment.
func (p *parser) skipSpaces() {
	for ; !p.end(); p.pos++ {
		if c := p.b[p.pos]; c == '%' {
			p.skipComment()
		} else if !isSpace(c) {
			return
		}
	}
	p.pos = len(p.b)
}

// skipComment moves to the end of the line.
func (p *parser) skipComment() {
	for !p.end() && p.b[p.pos] != '\r' && p.b[p.pos] != '\n' {
		p.pos++
	}
}

// skipString moves to the end of a string in round brackets.
func (p *parser) skipString() {
	depth := 0
	for !p.end() {
		c := p.b[p.pos]
		p.pos++
		switch c {
		case '\\':
			if p.end() {
				p.fail()
				return
			}
			if bytes.IndexByte([]byte(`nrtbf\()`), p.b[p.pos]) >= 0 {
				p.pos++
				continue
			}
			for i := 0; i < 3 && !p.end() && p.b[p.pos] >= '0' && p.b[p.pos] <= '7'; i++ {
				p.pos++
			}
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return
			}
		}
	}
	p.fail()
}

// skipHexString moves to the end of a string of hexadecimal digits in angle brackets.
func (p *parser) skipHexString() {
	for p.pos++; !p.end(); p.pos++ {
		if p.skipSpaces(); p.end() || digit(p.b[p.pos]) >= 16 {
			break
		}
	}
	if !p.end() && p.b[p.pos] != '>' {
		p.fail()
		return
	}
	p.pos++
}

// skipProcedure moves to the end of a procedure in curly brackets.
func (p *parser) skipProcedure() {
	depth := 0
	for ; !p.end() && p.err == nil; p.pos++ {
		switch p.b[p.pos] {
		case '{':
			depth++
		case '}':
			if depth--; depth == 0 {
				p.pos++
				return
			}
		case '(':
			p.skipString()
		case '<':
			p.skipHexString()
		case '%':
			p.skipComment()
		}
	}
	if depth != 0 {
		p.fail()
	}
}

// skipToken moves to the end of the next token. It clears the error of the previous token.
func (p *parser) skipToken() {
	p.err = nil
	start := p.pos
	p.skipSpaces()
	if p.end() {
		return
	}
	switch p.b[p.pos] {
	case '[', ']':
		p.pos++
	case '{':
		p.skipProcedure()
	case '(':
		p.skipString()
	case '<':
		if p.has("<<") {
			p.pos += 2
		} else {
			p.skipHexString()
		}
	case '>':
		if p.has(">>") {
			p.pos += 2
		} else {
			p.pos++
			p.fail()
		}
	default:
		if p.b[p.pos] == '/' {
			p.pos++
		}
		for !p.end() && !isDelimiter(p.b[p.pos]) {
			p.pos++
		}
	}
	if !p.end() && p.pos == start {
		p.fail()
	}
	p.pos = min(p.pos, len(p.b))
}

// token reads one token.
func (p *parser) token() token {
	p.skipSpaces()
	if p.end() {
		return token{}
	}
	start := p.pos
	kind := anyToken
	before := p.err
	switch p.b[start] {
	case '(':
		kind = stringToken
		p.err = nil
		p.skipString()
	case '{':
		kind = arrayToken
		p.err = nil
		p.skipProcedure()
	case '[':
		p.pos++
		p.skipSpaces()
		if !p.skipArray() {
			return token{}
		}
		return token{arrayToken, p.b[start:p.pos]}
	default:
		if p.b[start] == '/' {
			kind = keyToken
		}
		if p.skipToken(); p.err != nil {
			return token{}
		}
		return token{kind, p.b[start:p.pos]}
	}
	// A wrong string or procedure is not a token, but it is not an error of the program.
	wrong := p.err != nil
	if p.err = before; wrong {
		return token{}
	}
	return token{kind, p.b[start:min(p.pos, len(p.b))]}
}

// skipArray moves to the end of an array. The current position is after its first bracket. The result is false if the
// array has no end.
func (p *parser) skipArray() bool {
	for depth := 1; !p.end() && p.err == nil; {
		switch p.b[p.pos] {
		case '[':
			depth++
		case ']':
			if depth--; depth == 0 {
				p.pos++
				return true
			}
		}
		p.skipToken()
		p.skipSpaces()
	}
	return false
}

// array reads an array and returns its tokens. The result is false if the next token is not an array.
func (p *parser) array() ([]token, bool) {
	t := p.token()
	if t.kind != arrayToken {
		return nil, false
	}
	inner := t.inner()
	var list []token
	for !inner.end() {
		e := inner.token()
		if e.kind == noToken {
			break
		}
		list = append(list, e)
	}
	return list, true
}

// parser returns a parser for the text of a token.
func (t token) parser() *parser { return &parser{b: t.text} }

// inner returns a parser for the text of a token without the first byte and the last byte.
func (t token) inner() *parser { return &parser{b: t.text[1 : max(len(t.text), 2)-1]} }

// digits reads digits with a sign. The position does not change if there is no digit.
//
// Parameters:
//   - base: the number of different digits.
func (p *parser) digits(base int64) int64 {
	pos, sign := p.pos, int64(1)
	if pos < len(p.b) && (p.b[pos] == '-' || p.b[pos] == '+') {
		if p.b[pos] == '-' {
			sign = -1
		}
		pos++
		if pos == len(p.b) || p.b[pos] == '-' || p.b[pos] == '+' {
			return 0
		}
	}
	if base < 2 || base > 36 || pos >= len(p.b) {
		return 0
	}
	v := int64(0)
	for ; pos < len(p.b) && digit(p.b[pos]) < base; pos++ {
		v = min(v*base+digit(p.b[pos]), math.MaxInt32)
	}
	p.pos = pos
	return v * sign
}

// integer reads an integer. A number such as "16#FF" has a different base.
func (p *parser) integer() int64 {
	p.skipSpaces()
	return p.directInteger()
}

// directInteger reads an integer that starts at the current position.
func (p *parser) directInteger() int64 {
	start := p.pos
	v := p.digits(10)
	if p.pos != start && !p.end() && p.b[p.pos] == '#' {
		p.pos++
		before := p.pos
		if v = p.digits(v); p.pos == before {
			p.pos = start
			return 0
		}
	}
	return v
}

// largest is the limit for the calculation of fixed-point numbers.
const largest = 0xCCCCCCC

// real reads a number and returns it in the format 16.16. The position does not change if there is no number.
//
// Parameters:
//   - power: multiply the number by 10 to this power.
func (p *parser) real(power int64) int64 {
	start := p.pos
	none := func() int64 {
		p.pos = start
		return 0
	}
	if p.end() {
		return 0
	}
	negative := p.b[p.pos] == '-'
	if negative || p.b[p.pos] == '+' {
		p.pos++
		if p.end() || p.b[p.pos] == '-' || p.b[p.pos] == '+' {
			return none()
		}
	}
	whole, tooLarge := int64(0), false
	if p.b[p.pos] != '.' {
		before := p.pos
		if whole = p.directInteger(); p.pos == before {
			return none()
		}
		if tooLarge = whole > 0x7FFF; !tooLarge {
			whole = int64(uint32(whole) << 16)
		}
	}
	decimal, divider := int64(0), int64(1)
	if !p.end() && p.b[p.pos] == '.' {
		for p.pos++; !p.end() && isDigit(p.b[p.pos]); p.pos++ {
			if divider >= largest || decimal >= largest {
				continue
			}
			decimal = decimal*10 + int64(p.b[p.pos]-'0')
			if whole == 0 && power > 0 {
				power--
			} else {
				divider *= 10
			}
		}
	}
	if p.pos+1 < len(p.b) && p.b[p.pos]|0x20 == 'e' {
		p.pos++
		before := p.pos
		exponent := p.directInteger()
		if p.pos == before {
			return none()
		}
		tooLarge = tooLarge || exponent > 1000
		power += exponent
	}
	if whole == 0 && decimal == 0 || !tooLarge && power < -1000 {
		return 0
	}
	v := int64(math.MaxInt32)
	if !tooLarge {
		v = scale(whole, decimal, divider, power)
	}
	if negative {
		return -v
	}
	return v
}

// scale multiplies a number by a power of 10. The result has the format 16.16.
//
// Parameters:
//   - whole: the integer part in the format 16.16.
//   - decimal, divider: the other part is decimal/divider.
//   - power: the power.
func scale(whole, decimal, divider, power int64) int64 {
	for ; power > 0; power-- {
		if whole >= largest || decimal >= largest && divider == 1 {
			return math.MaxInt32
		}
		whole *= 10
		if decimal >= largest {
			divider /= 10
		} else {
			decimal *= 10
		}
	}
	for ; power < 0; power++ {
		whole /= 10
		if divider < largest {
			divider *= 10
		} else {
			decimal /= 10
		}
		if whole == 0 && decimal == 0 {
			return 0
		}
	}
	if decimal != 0 {
		whole += fixed.Div(decimal, divider)
	}
	return whole
}

// reals reads an array of numbers in the format 16.16. It stops after limit numbers. The result is nil if the array has
// something that is not a number.
//
// Parameters:
//   - limit: the maximum number of numbers.
//   - power: multiply the numbers by 10 to this power.
func (p *parser) reals(limit int, power int64) []int64 {
	p.skipSpaces()
	if p.end() {
		return nil
	}
	last := map[byte]byte{'[': ']', '{': '}'}[p.b[p.pos]]
	if last != 0 {
		p.pos++
	}
	var list []int64
	for !p.end() {
		if p.skipSpaces(); p.end() {
			break
		}
		if last != 0 && p.b[p.pos] == last {
			p.pos++
			break
		}
		if len(list) >= limit {
			break
		}
		before := p.pos
		v := p.real(power)
		if p.pos == before {
			return nil
		}
		if list = append(list, v); last == 0 {
			break
		}
	}
	return list
}

// binary reads binary data, which follows its length and one operator. The result is false if the data is not complete.
func (p *parser) binary() ([]byte, bool) {
	p.skipSpaces()
	if !p.end() && isDigit(p.b[p.pos]) {
		size := int(p.integer())
		p.skipToken()
		start := p.pos + 1
		if size >= 0 && size < len(p.b)-start {
			p.pos = start + size
			return p.b[start:p.pos], p.err == nil
		}
	}
	p.err = font.ErrFont
	return nil, false
}

// decodeHex converts hexadecimal digits to bytes. It stops at a byte that is not a digit and not white space.
func decodeHex(b []byte) []byte {
	out := make([]byte, 0, len(b)/2+1)
	value, count := byte(0), 0
	for _, c := range b {
		if isSpace(c) {
			continue
		}
		d := digit(c)
		if d >= 16 {
			break
		}
		value = value<<4 | byte(d)
		if count++; count == 2 {
			out = append(out, value)
			count = 0
		}
	}
	if count == 1 {
		out = append(out, value<<4)
	}
	return out
}

// These are the start values for decrypt.
const (
	fileKey    = 55665
	programKey = 4330
)

// decrypt returns the clear data of an encrypted part of a font.
//
// Parameters:
//   - b: the data.
//   - key: the start value.
func decrypt(b []byte, key uint16) []byte {
	out := make([]byte, len(b))
	for i, c := range b {
		out[i] = c ^ byte(key>>8)
		key = (uint16(c)+key)*52845 + 22719
	}
	return out
}
