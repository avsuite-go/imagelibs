// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Copyright 2007-2014 Adobe Systems Incorporated.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/psaux/psintrp.c of FreeType 2.14.3.

package postscript

import "github.com/avsuite-go/imagelibs/freetype/internal/fixed"

// These are the operators with one byte. Numbers start at 32.
const (
	opHStem           = 1
	opVStem           = 3
	opVMoveTo         = 4
	opRLineTo         = 5
	opHLineTo         = 6
	opVLineTo         = 7
	opRRCurveTo       = 8
	opClosePath       = 9
	opCallSubr        = 10
	opReturn          = 11
	opEscape          = 12
	opHSBW            = 13
	opEndChar         = 14
	opVSIndex         = 15
	opBlend           = 16
	opHStemHM         = 18
	opHintMask        = 19
	opCntrMask        = 20
	opRMoveTo         = 21
	opHMoveTo         = 22
	opVStemHM         = 23
	opRCurveLine      = 24
	opRLineCurve      = 25
	opVVCurveTo       = 26
	opHHCurveTo       = 27
	opShort           = 28
	opCallGlobalSubr  = 29
	opVHCurveTo       = 30
	opHVCurveTo       = 31
	firstNumber       = 32
	firstPositiveWord = 247
	firstNegativeWord = 251
	opLong            = 255
)

// These are the operators after opEscape.
const (
	escDotSection      = 0
	escVStem3          = 1
	escHStem3          = 2
	escAnd             = 3
	escOr              = 4
	escNot             = 5
	escSeac            = 6
	escSBW             = 7
	escAbs             = 9
	escAdd             = 10
	escSub             = 11
	escDiv             = 12
	escNeg             = 14
	escEq              = 15
	escCallOtherSubr   = 16
	escPop             = 17
	escDrop            = 18
	escPut             = 20
	escGet             = 21
	escIfElse          = 22
	escRandom          = 23
	escMul             = 24
	escSqrt            = 26
	escDup             = 27
	escExch            = 28
	escIndex           = 29
	escRoll            = 30
	escSetCurrentPoint = 33
	escHFlex           = 34
	escFlex            = 35
	escHFlex1          = 36
	escFlex1           = 37
)

const (
	stackSize        = 48
	maxDepth         = 16 // the maximum number of nested subroutines
	storageSize      = 32
	instructionLimit = 20000000
)

// action tells what occurs after an operator.
type action int

const (
	clearStack action = iota
	keepStack
	stop
)

// frame is a program that runs, and the position of its next byte.
type frame struct {
	code []byte
	next int
}

// run executes one program and its subroutines.
type run struct {
	*Engine
	stack
	hints
	path
	type1State
	frames    [maxDepth + 1]frame
	depth     int
	inSeac    bool // the program is a part of a composite glyph
	at        point
	width     int32
	haveWidth bool
	storage   [storageSize]int32
	region    int
	blended   bool // the operator blend occurred
}

// execute runs a program.
//
// Parameters:
//   - e: the glyph.
//   - code: the program.
//   - at: the start point.
//   - inSeac: the program is a part of a composite glyph.
func (r *run) execute(e *Engine, code []byte, at point, inSeac bool) {
	p := e.program
	r.Engine = e
	r.stack = stack{numbers: r.numbers[:0], limit: stackSize}
	if p.Kind == CFF2 {
		r.limit = p.MaxStack
	}
	r.hints.reset(p.zones, e.hinted, at.y, p.Kind != Type1)
	r.path = path{hints: &r.hints, builder: builder{out: e.out}, scaleX: e.xScale, movePending: true}
	r.type1State = type1State{}
	r.frames[0], r.depth, r.inSeac, r.at = frame{code: code}, 0, inSeac, at
	r.width, r.haveWidth = toFixed(p.DefaultWidth), p.Kind == CFF2
	r.storage, r.region, r.blended = [storageSize]int32{}, p.Region, false

	for range instructionLimit {
		op := r.nextOperator()
		if p.Kind == Type1 && !r.checkType1(op) {
			r.clear()
			continue
		}
		if r.stack.failed || r.tooMany || len(e.out.Points) > maxPoints {
			break
		}
		switch r.operate(op) {
		case clearStack:
			r.clear()
		case stop:
			if r.stack.failed || r.tooMany {
				e.failed = true
			}
			return
		}
	}
	e.failed = true
}

// clear removes all operands.
func (r *run) clear() { r.stack.clear() }

// nextByte returns the next byte of the program.
func (r *run) nextByte() int32 {
	f := &r.frames[r.depth]
	if f.next >= len(f.code) {
		r.fail()
		return 0
	}
	f.next++
	return int32(f.code[f.next-1])
}

// nextOperator returns the next operator, or the first byte of a number. A program can have no operator at its end.
func (r *run) nextOperator() int32 {
	if f := &r.frames[r.depth]; f.next >= len(f.code) {
		if r.depth > 0 {
			return opReturn
		}
		return opEndChar
	}
	op := r.nextByte()
	if r.program.Kind == CFF2 && (op == opReturn || op == opEndChar) {
		return 0
	}
	return op
}

// stopIf returns stop if the program is wrong.
func (r *run) stopIf(wrong bool, next action) action {
	if wrong {
		r.fail()
		return stop
	}
	return next
}

// takeWidth reads the width, which is an additional first operand of the first operator that clears the stack.
//
// Parameters:
//   - extra: the stack has more operands than the operator uses.
func (r *run) takeWidth(extra bool) {
	if extra && !r.haveWidth {
		r.width = r.stack.at(0) + toFixed(r.program.NominalWidth)
	}
	r.haveWidth = true
}

// lineBy adds a line to the point with the distance x, y.
func (r *run) lineBy(x, y int32) {
	r.at = point{r.at.x + x, r.at.y + y}
	r.lineTo(r.at)
}

// curveBy adds a curve. Each distance is from the previous point.
func (r *run) curveBy(x1, y1, x2, y2, x3, y3 int32) {
	p1 := point{r.at.x + x1, r.at.y + y1}
	p2 := point{p1.x + x2, p1.y + y2}
	r.at = point{p2.x + x3, p2.y + y3}
	r.curveTo(p1, p2, r.at)
}

// curveFrom adds a curve with six operands that start at the index i.
func (r *run) curveFrom(i int) {
	s := &r.stack
	r.curveBy(s.at(i), s.at(i+1), s.at(i+2), s.at(i+3), s.at(i+4), s.at(i+5))
}

// moveBy starts a contour at the point with the distance x, y.
func (r *run) moveBy(x, y int32) {
	r.at = point{r.at.x + x, r.at.y + y}
	if !r.flex {
		r.moveTo(r.at)
	}
}

// operate executes an operator or adds a number to the stack.
func (r *run) operate(op int32) action {
	s := &r.stack
	count := len(s.numbers)
	switch op {
	case opVSIndex:
		if r.program.Kind == CFF2 {
			if r.blended {
				return r.stopIf(true, stop)
			}
			if i := s.popInt(); i >= 0 {
				r.region = int(i)
			}
		}
	case opBlend:
		if r.program.Kind == CFF2 {
			return r.blend()
		}
	case opHStem, opHStemHM:
		if r.program.Kind == Type1 || !r.mask.valid {
			r.addStems(true)
		}
	case opVStem, opVStemHM:
		if r.program.Kind == Type1 || !r.mask.valid {
			r.addStems(false)
		}
	case opHintMask, opCntrMask:
		if count > 1 && r.mask.valid {
			break
		}
		r.addStems(false)
		if op == opHintMask {
			r.readMask(&r.mask)
			break
		}
		// The stems of a counter mask get their position before all other stems.
		var mask hintMask
		var m hintMap
		m.reset(r.hinted, r.yScale)
		r.readMask(&mask)
		r.build(&m, &mask, 0, false)

	case opRMoveTo:
		r.takeWidth(count > 2)
		y := s.pop()
		r.moveBy(s.pop(), y)
	case opHMoveTo:
		r.takeWidth(count > 1)
		r.moveBy(s.pop(), 0)
	case opVMoveTo:
		r.takeWidth(count > 1)
		r.moveBy(0, s.pop())
	case opRLineTo:
		for i := 0; i < count; i += 2 {
			r.lineBy(s.at(i), s.at(i+1))
		}
	case opHLineTo, opVLineTo:
		horizontal := op == opHLineTo
		for i := range count {
			if horizontal {
				r.lineBy(s.at(i), 0)
			} else {
				r.lineBy(0, s.at(i))
			}
			horizontal = !horizontal
		}
	case opRRCurveTo, opRCurveLine:
		i := 0
		for ; i+6 <= count; i += 6 {
			r.curveFrom(i)
		}
		if op == opRCurveLine {
			r.lineBy(s.at(i), s.at(i+1))
		}
	case opRLineCurve:
		i := 0
		for ; i+6 < count; i += 2 {
			r.lineBy(s.at(i), s.at(i+1))
		}
		for ; i < count; i += 6 {
			r.curveFrom(i)
		}
	case opVVCurveTo, opHHCurveTo:
		r.parallelCurves(op == opHHCurveTo)
	case opVHCurveTo, opHVCurveTo:
		r.alternateCurves(op == opHVCurveTo)
	case opClosePath:
		if r.program.Kind == Type1 {
			r.closePath()
			r.haveWidth = true
		}

	case opCallSubr, opCallGlobalSubr:
		return r.call(op == opCallGlobalSubr)
	case opReturn:
		if r.depth < 1 {
			return r.stopIf(true, stop)
		}
		r.depth--
		return keepStack
	case opHSBW:
		if r.program.Kind == Type1 {
			width := s.pop()
			return r.setMetrics(point{s.pop(), 0}, point{width, 0})
		}
	case opEndChar:
		return r.endChar()
	case opEscape:
		return r.escape(r.nextByte())
	case opShort:
		high := r.nextByte()
		s.pushInt(int32(int16(high<<8 | r.nextByte())))
		return keepStack
	case opLong:
		v := r.nextByte() << 24
		v |= r.nextByte() << 16
		v |= r.nextByte() << 8
		v |= r.nextByte()
		if r.program.Kind != Type1 {
			s.pushFixed(v)
			return keepStack
		}
		if v > 32000 || v < -32000 {
			r.largeInt = true
		}
		s.pushInt(v)
		return keepStack
	default:
		switch {
		case op >= firstNegativeWord:
			s.pushInt(-(op-firstNegativeWord)*256 - r.nextByte() - 108)
			return keepStack
		case op >= firstPositiveWord:
			s.pushInt((op-firstPositiveWord)*256 + r.nextByte() + 108)
			return keepStack
		case op >= firstNumber:
			s.pushInt(op - 139)
			return keepStack
		}
	}
	return clearStack
}

// addStems reads stems from the stack.
//
// Parameters:
//   - horizontal: the stems are horizontal.
func (r *run) addStems(horizontal bool) {
	count := len(r.numbers)
	odd := count & 1
	r.takeWidth(odd != 0 && r.program.Kind != Type1)
	if horizontal {
		position := r.bearing.y
		for i := odd; i < count; i += 2 {
			low := position + r.stack.at(i)
			position = low + r.stack.at(i+1)
			r.addStem(low, position)
		}
	} else {
		r.vertical += count / 2
	}
	r.clear()
}

// readMask reads a mask with one bit for each stem.
func (r *run) readMask(m *hintMask) {
	if !m.setCount(len(r.stems) + r.vertical) {
		r.fail()
		return
	}
	for i := range (m.count + 7) / 8 {
		m.bits[i] = byte(r.nextByte())
	}
}

// blend uses the values of the default design of a variable font, and removes the differences of the other designs.
func (r *run) blend() action {
	if r.region >= len(r.program.Regions) {
		return r.stopIf(true, stop)
	}
	r.blended = true
	values, regions := int(r.stack.popInt()), r.program.Regions[r.region]
	if values < 0 || values*(regions+1) > len(r.numbers) {
		return r.stopIf(true, stop)
	}
	r.drop(values * regions)
	return keepStack
}

// parallelCurves adds curves that start and end in the same direction.
//
// Parameters:
//   - horizontal: the direction is horizontal.
func (r *run) parallelCurves(horizontal bool) {
	s := &r.stack
	count := len(s.numbers) &^ 2
	for i := len(s.numbers) - count; i < count; i += 4 {
		side := int32(0)
		if (count-i)&1 != 0 {
			side = s.at(i)
			i++
		}
		if horizontal {
			r.curveBy(s.at(i), side, s.at(i+1), s.at(i+2), s.at(i+3), 0)
		} else {
			r.curveBy(side, s.at(i), s.at(i+1), s.at(i+2), 0, s.at(i+3))
		}
	}
}

// alternateCurves adds curves that start in one direction and end in the other direction.
//
// Parameters:
//   - horizontal: the first curve starts in the horizontal direction.
func (r *run) alternateCurves(horizontal bool) {
	s := &r.stack
	count := len(s.numbers) &^ 2
	for i := len(s.numbers) - count; i < count; i += 4 {
		last := int32(0)
		if count-i == 5 {
			last = s.at(i + 4)
		}
		if horizontal {
			r.curveBy(s.at(i), 0, s.at(i+1), s.at(i+2), last, s.at(i+3))
		} else {
			r.curveBy(0, s.at(i), s.at(i+1), s.at(i+2), s.at(i+3), last)
		}
		if count-i == 5 {
			i++
		}
		horizontal = !horizontal
	}
}

// call starts a subroutine.
//
// Parameters:
//   - global: use the subroutines that all parts of the font share.
func (r *run) call(global bool) action {
	p := r.program
	deepest := maxDepth
	if p.Kind == Type1 {
		deepest = maxType1Depth
	}
	index := int(r.stack.popInt())
	if r.depth >= deepest {
		return r.stopIf(true, stop)
	}
	list, bias := p.Locals, p.LocalBias
	if global {
		list, bias = p.Globals, p.GlobalBias
	} else if p.LocalIndex != nil {
		i, ok := p.LocalIndex[index]
		if !ok {
			i = -1
		}
		index = i
	}
	index += bias
	if index < 0 || index >= len(list) {
		return r.stopIf(true, stop)
	}
	r.depth++
	r.frames[r.depth] = frame{code: list[index]}
	return keepStack
}

// endChar completes the glyph.
func (r *run) endChar() action {
	if r.program.Kind == Type1 && !r.ready {
		r.rewind()
		return clearStack
	}
	s := &r.stack
	count := len(s.numbers)
	r.takeWidth(count == 1 || count == 5)
	r.closePath()
	if r.program.Kind != CFF || count < 2 {
		return stop
	}
	// Four operands describe a letter with an accent.
	accent, letter := int(s.popInt()), int(s.popInt())
	y := s.pop()
	at := point{s.pop(), y}
	r.component(accent, at)
	r.component(letter, point{})
	return stop
}

// component runs the program of a different glyph.
//
// Parameters:
//   - code: the character in the standard encoding of Adobe.
//   - at: the position of the glyph.
func (r *run) component(code int, at point) {
	if r.inSeac || r.stack.failed || r.Engine.failed {
		r.fail()
		return
	}
	program, ok := r.program.Component(code)
	if !ok {
		r.fail()
		return
	}
	r.runs[1].execute(r.Engine, program, at, true)
}

// flexPatterns has the operands that each flex operator reads. The coordinates have the sequence x, y. A coordinate
// without an operand stays the same.
var flexPatterns = map[int32][12]bool{
	escHFlex:  {true, false, true, true, true, false, true, false, true, false, true, false},
	escFlex:   {true, true, true, true, true, true, true, true, true, true, true, true},
	escHFlex1: {true, true, true, true, true, false, true, false, true, true, true, false},
	escFlex1:  {true, true, true, true, true, true, true, true, true, true, false, false},
}

// addFlex adds two curves that are almost a line.
func (r *run) addFlex(op int32) {
	pattern := flexPatterns[op]
	next := 0
	read := func() int32 {
		next++
		return r.stack.at(next - 1)
	}
	// The coordinates of the current point are at the start.
	v := [14]int32{r.at.x, r.at.y}
	for i := range 10 {
		v[i+2] = v[i]
		if pattern[i] {
			v[i+2] += read()
		}
	}
	if !pattern[9] {
		v[11] = r.at.y
	}
	v[12], v[13] = r.at.x, r.at.y
	switch {
	case op == escFlex1 && abs(v[10]-r.at.x) > abs(v[11]-r.at.y):
		v[12] = v[10] + read()
	case op == escFlex1:
		v[13] = v[11] + read()
	default:
		v[12] = v[10] + read()
		if pattern[11] {
			v[13] = v[11] + read()
		}
	}
	for i := 2; i < 14; i += 6 {
		r.curveTo(point{v[i], v[i+1]}, point{v[i+2], v[i+3]}, point{v[i+4], v[i+5]})
	}
	r.at = point{v[12], v[13]}
}

// escape executes an operator with two bytes.
func (r *run) escape(op int32) action {
	s := &r.stack
	if _, ok := flexPatterns[op]; ok {
		r.addFlex(op)
		return clearStack
	}
	if r.program.Kind == CFF2 || op > escFlex1 {
		return clearStack
	}
	if r.program.Kind == Type1 {
		if r.results > 0 && op != escPop {
			r.results = 0
			return clearStack
		}
		if next, ok := r.escapeType1(op); ok {
			return next
		}
	}
	switch op {
	case escAnd:
		b, a := s.pop(), s.pop()
		s.pushBool(a != 0 && b != 0)
	case escOr:
		b, a := s.pop(), s.pop()
		s.pushBool(a != 0 || b != 0)
	case escNot:
		s.pushBool(s.pop() == 0)
	case escEq:
		s.pushBool(s.pop() == s.pop())
	case escAbs, escNeg:
		v := s.pop()
		switch {
		case v == -1<<31:
			v = 1<<31 - 1
		case op == escNeg || v < 0:
			v = -v
		}
		s.pushFixed(v)
	case escAdd, escSub, escMul, escDiv:
		b, a := s.pop(), s.pop()
		s.pushFixed(calculate(op, a, b))
	case escDrop:
		s.pop()
	case escPut:
		if i, v := s.popInt(), s.pop(); i >= 0 && i < storageSize {
			r.storage[i] = v
		}
	case escGet:
		if i := s.popInt(); i >= 0 && i < storageSize {
			s.pushFixed(r.storage[i])
		}
	case escIfElse:
		r.pushChoice()
	case escRandom:
		s.pushFixed(r.program.random())
	case escSqrt:
		v := max(s.pop(), 0)
		s.pushFixed(int32(fixed.Sqrt(uint32(v))))
	case escDup:
		v := s.pop()
		s.pushFixed(v)
		s.pushFixed(v)
	case escExch:
		b, a := s.pop(), s.pop()
		s.pushFixed(b)
		s.pushFixed(a)
	case escIndex:
		i := int(s.popInt())
		if last := len(s.numbers) - 1; last >= 0 {
			s.pushFixed(s.at(last - min(max(i, 0), last)))
		}
	case escRoll:
		shift, count := s.popInt(), s.popInt()
		s.roll(int(count), int(shift))
	case escCallOtherSubr, escPop:
	default:
		return clearStack
	}
	return keepStack
}

// calculate returns the result of an arithmetic operator.
func calculate(op, a, b int32) int32 {
	switch op {
	case escAdd:
		return a + b
	case escSub:
		return a - b
	case escMul:
		return mul(a, b)
	}
	return div(a, b)
}

// pushChoice replaces the operands a, b, x and y with a if x is not more than y. Otherwise, it replaces them with b.
func (r *run) pushChoice() {
	s := &r.stack
	y, x, b, a := s.pop(), s.pop(), s.pop(), s.pop()
	if x <= y {
		s.pushFixed(a)
	} else {
		s.pushFixed(b)
	}
}
