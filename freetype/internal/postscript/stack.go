// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Copyright 2007-2014 Adobe Systems Incorporated.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/psaux/psfixed.h, src/psaux/psstack.c and src/psaux/psobjs.c of FreeType 2.14.3.

package postscript

import (
	"github.com/avsuite-go/imagelibs/freetype/internal/fixed"
	"github.com/avsuite-go/imagelibs/freetype/internal/outline"
)

// The programs use 16.16 numbers with 32 bits. An overflow gives the low bits, as in the C library.

// one is the number 1 in the format 16.16.
const one = 1 << 16

// toFixed returns the integer i in the format 16.16.
func toFixed(i int32) int32 { return i << 16 }

// round rounds a 16.16 number to an integer. The result keeps the format 16.16.
func round(x int32) int32 { return (x + 0x8000) &^ 0xFFFF }

// abs returns the absolute value of x.
func abs(x int32) int32 {
	if x < 0 {
		return -x
	}
	return x
}

// mul multiplies two 16.16 numbers.
func mul(a, b int32) int32 { return int32(fixed.Mul(int64(a), int64(b))) }

// div divides two 16.16 numbers.
func div(a, b int32) int32 { return int32(fixed.Div(int64(a), int64(b))) }

// point is a position with 16.16 coordinates.
type point struct{ x, y int32 }

// number is an operand of a program.
type number struct {
	value     int32 // an integer, or a 16.16 number
	isInteger bool
}

// fixed returns the operand in the format 16.16.
func (n number) fixed() int32 {
	if n.isInteger {
		return toFixed(n.value)
	}
	return n.value
}

// stack has the operands of a program.
type stack struct {
	numbers []number
	limit   int
	failed  bool // the program is not correct
}

// fail records an error of the program.
func (s *stack) fail() { s.failed = true }

// push adds an operand.
func (s *stack) push(n number) {
	if len(s.numbers) >= s.limit {
		s.fail()
		return
	}
	s.numbers = append(s.numbers, n)
}

// pushInt adds an integer.
func (s *stack) pushInt(v int32) { s.push(number{v, true}) }

// pushFixed adds a 16.16 number.
func (s *stack) pushFixed(v int32) { s.push(number{v, false}) }

// pushBool adds the integer 1 for true and 0 for false.
func (s *stack) pushBool(v bool) {
	if v {
		s.pushInt(1)
	} else {
		s.pushInt(0)
	}
}

// popInt removes the last operand, which must be an integer.
func (s *stack) popInt() int32 {
	last := len(s.numbers) - 1
	if last < 0 || !s.numbers[last].isInteger {
		s.fail()
		return 0
	}
	v := s.numbers[last].value
	s.numbers = s.numbers[:last]
	return v
}

// pop removes the last operand and returns it as a 16.16 number.
func (s *stack) pop() int32 {
	last := len(s.numbers) - 1
	if last < 0 {
		s.fail()
		return 0
	}
	v := s.numbers[last].fixed()
	s.numbers = s.numbers[:last]
	return v
}

// at returns the operand i as a 16.16 number. The first operand has the index 0.
func (s *stack) at(i int) int32 {
	if i < 0 || i >= len(s.numbers) {
		s.fail()
		return 0
	}
	return s.numbers[i].fixed()
}

// set changes the operand i to a 16.16 number.
func (s *stack) set(i int, v int32) {
	if i < 0 || i >= len(s.numbers) {
		s.fail()
		return
	}
	s.numbers[i] = number{v, false}
}

// drop removes the last n operands.
func (s *stack) drop(n int) {
	if n < 0 || n > len(s.numbers) {
		s.fail()
		return
	}
	s.numbers = s.numbers[:len(s.numbers)-n]
}

// roll moves the first count operands by shift positions. The operands that leave one end enter the other end.
func (s *stack) roll(count, shift int) {
	if count < 2 {
		return
	}
	if count > len(s.numbers) {
		s.fail()
		return
	}
	shift = (shift%count + count) % count
	if shift == 0 {
		return
	}
	old := append([]number(nil), s.numbers[:count]...)
	for i, n := range old {
		s.numbers[(i+shift)%count] = n
	}
}

// clear removes all operands.
func (s *stack) clear() { s.numbers = s.numbers[:0] }

// builder makes the outline of a glyph from lines and curves.
type builder struct {
	out  *outline.Outline
	open bool // the current contour has a first point
}

// maxPoints is the maximum number of points of an outline.
const maxPoints = 0xFFFF

// add adds a point. The outline has 6 bits after the binary point.
func (b *builder) add(p point, tag byte) {
	b.out.Points = append(b.out.Points, fixed.Vector{X: int64(p.x >> 10), Y: int64(p.y >> 10)})
	b.out.Tags = append(b.out.Tags, tag)
}

// start starts a contour at the point p, if no contour is open.
func (b *builder) start(p point) {
	if b.open {
		return
	}
	b.open = true
	o := b.out
	if n := len(o.Contours); n > 0 {
		o.Contours[n-1] = len(o.Points) - 1
	}
	o.Contours = append(o.Contours, 0)
	b.add(p, outline.TagOn)
}

// close completes the current contour. It removes a last point that is equal to the first point.
func (b *builder) close() {
	b.open = false
	o := b.out
	contours, first := len(o.Contours), 0
	if contours > 1 {
		first = o.Contours[contours-2] + 1
	}
	if contours > 0 && first == len(o.Points) {
		o.Contours = o.Contours[:contours-1]
		return
	}
	if last := len(o.Points) - 1; last > 0 && o.Points[first] == o.Points[last] && o.Tags[last] == outline.TagOn {
		b.cut(last)
	}
	if contours > 0 {
		if first == len(o.Points)-1 {
			o.Contours = o.Contours[:contours-1]
			b.cut(first)
		} else {
			o.Contours[contours-1] = len(o.Points) - 1
		}
	}
}

// cut keeps only the first n points.
func (b *builder) cut(n int) { b.out.Points, b.out.Tags = b.out.Points[:n], b.out.Tags[:n] }
