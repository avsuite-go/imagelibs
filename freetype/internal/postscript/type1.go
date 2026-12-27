// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Copyright 2007-2014 Adobe Systems Incorporated.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/psaux/psintrp.c of FreeType 2.14.3.

package postscript

const (
	maxType1Depth = 9 // the maximum number of nested subroutines in Type 1 programs
	maxResults    = 3
)

// type1State has the data that only Type 1 programs use.
//
// A Type 1 program can change its hints between contours. Thus the program runs two times. The first time, it only
// collects all stems.
type type1State struct {
	ready       bool // the program runs the second time
	largeInt    bool // a number is too large for the format 16.16. The operator div must follow.
	onStack     int  // the number of results of an "other subroutine" that are already on the stack
	results     int  // the number of results that the operator pop puts on the stack
	resultStore [maxResults]int32
	flexStore   [3]point
}

// checkType1 examines an operator before it runs. The result is false if the operator is not for the first time.
func (r *run) checkType1(op int32) bool {
	number := op >= firstNumber
	call := op == opCallSubr || op == opReturn || op == opEscape
	if !r.ready && !number && !call && op != opHStem && op != opVStem && op != opHSBW && op != opEndChar {
		return false
	}
	if !number && !call {
		r.results = 0
	}
	if !number && op != opEscape {
		r.largeInt = false
	}
	return true
}

// rewind starts the program again after the first time.
func (r *run) rewind() {
	r.moveTo(r.at)
	r.ready = true
	r.replaceHints()
	r.depth, r.frames[0].next = 0, 0
}

// replaceHints removes all stems, because new stems follow.
func (r *run) replaceHints() {
	r.hints.clear()
	r.mask.changed = true
}

// setMetrics sets the left bearing and the advance.
func (r *run) setMetrics(bearing, advance point) action {
	r.advance = advance
	r.bearing = point{r.bearing.x + bearing.x, r.bearing.y + bearing.y}
	r.haveWidth = true
	if r.ready {
		r.at = point{r.at.x + bearing.x, r.at.y + bearing.y}
	}
	return clearStack
}

// escapeType1 executes an operator with two bytes that only Type 1 programs have. The second result is false for other
// operators.
func (r *run) escapeType1(op int32) (action, bool) {
	s := &r.stack
	switch op {
	case escVStem3, escHStem3:
		// The positions of the three stems are independent. Change them to distances from the previous stem.
		v0, v1, v2 := s.at(0), s.at(2), s.at(4)
		s.set(2, v1-v0-s.at(1))
		s.set(4, v2-v1-s.at(3))
		r.addStems(op == escHStem3)
	case escSeac:
		r.seac()
		return stop, true
	case escSBW:
		y := s.pop()
		advance := point{s.pop(), y}
		y = s.pop()
		return r.setMetrics(point{s.pop(), y}, advance), true
	case escDiv:
		if !r.largeInt {
			return keepStack, false
		}
		b, a := s.popInt(), s.popInt()
		r.largeInt = false
		s.pushFixed(div(a, b))
		return keepStack, true
	case escCallOtherSubr:
		return r.callOther(), true
	case escPop:
		switch {
		case r.onStack > 0:
			r.onStack--
		case r.results == 0:
			return r.stopIf(true, stop), true
		default:
			r.results--
			s.pushFixed(r.resultStore[r.results])
		}
		return keepStack, true
	case escSetCurrentPoint:
		if r.ready {
			y := s.pop()
			r.at = point{s.pop(), y}
			r.flex = false
		}
	default:
		return keepStack, false
	}
	return clearStack, true
}

// seac makes a glyph from a letter and an accent.
func (r *run) seac() {
	s := &r.stack
	accent, letter := int(s.popInt()), int(s.popInt())
	y := s.pop()
	x := s.pop() + r.bearing.x
	x -= s.pop()
	if s.failed {
		return
	}
	// The metrics are from this program, or from the letter.
	bearing, advance := r.bearing, r.advance
	r.component(letter, point{})
	if !r.haveWidth {
		bearing, advance = r.bearing, r.advance
	}
	r.bearing = point{}
	r.component(accent, point{x, y})
	r.bearing, r.advance = bearing, advance
}

// These are the numbers of the "other subroutines", which have a fixed function.
const (
	otherFlexEnd      = 0
	otherFlexStart    = 1
	otherFlexPoint    = 2
	otherHints        = 3
	otherCounters     = 12
	otherCountersEnd  = 13
	otherBlend1       = 14
	otherBlend2       = 15
	otherBlend3       = 16
	otherBlend4       = 17
	otherBlend6       = 18
	otherStoreWeights = 19
	otherAdd          = 20
	otherSub          = 21
	otherMul          = 22
	otherDiv          = 23
	otherPut          = 24
	otherGet          = 25
	otherIfElse       = 27
	otherRandom       = 28
	flexPointCount    = 7
)

// otherOperands has the number of operands of the "other subroutines".
var otherOperands = map[int32]int{
	otherFlexEnd: 3, otherFlexStart: 0, otherFlexPoint: 0, otherHints: 1, otherStoreWeights: 1,
	otherAdd: 2, otherSub: 2, otherMul: 2, otherDiv: 2, otherPut: 2, otherGet: 1, otherIfElse: 4, otherRandom: 0,
}

// callOther executes an "other subroutine". In a PostScript printer, these are PostScript procedures.
func (r *run) callOther() action {
	s := &r.stack
	index, operands := s.popInt(), int(s.popInt())
	if operands < 0 || operands > len(s.numbers) {
		return r.stopIf(true, stop)
	}
	r.onStack, r.results = 0, 0
	if want, ok := otherOperands[index]; ok && want != operands {
		return r.stopIf(true, stop)
	}
	blend := r.program.Blend
	switch index {
	case otherFlexEnd:
		if r.ready && (!r.flex || r.flexPoints != flexPointCount) {
			return r.stopIf(true, stop)
		}
		s.pushFixed(r.at.x)
		s.pushFixed(r.at.y)
		r.onStack = 2
	case otherFlexStart:
		if r.ready {
			r.flex, r.flexPoints = true, 0
		}
	case otherFlexPoint:
		if r.ready {
			return r.stopIf(!r.addFlexPoint(), keepStack)
		}
	case otherHints:
		if r.ready {
			r.replaceHints()
		}
		r.onStack = 1
	case otherCounters, otherCountersEnd:
		r.clear()
	case otherBlend1, otherBlend2, otherBlend3, otherBlend4, otherBlend6:
		return r.stopIf(!r.blendDesigns(index, operands), keepStack)
	case otherStoreWeights:
		i := s.popInt()
		if blend == nil || i < 0 || int(i)+len(blend.Weights) > len(blend.BuildChar) {
			return r.stopIf(true, stop)
		}
		copy(blend.BuildChar[i:], blend.Weights)
	case otherAdd, otherSub, otherMul, otherDiv:
		b, a := s.pop(), s.pop()
		if index == otherDiv && b == 0 {
			return r.stopIf(true, stop)
		}
		op := map[int32]int32{otherAdd: escAdd, otherSub: escSub, otherMul: escMul, otherDiv: escDiv}[index]
		s.pushFixed(calculate(op, a, b))
		r.onStack = 1
	case otherPut, otherGet:
		i := s.popInt()
		if blend == nil || i < 0 || int(i) >= len(blend.BuildChar) {
			return r.stopIf(true, stop)
		}
		if index == otherPut {
			blend.BuildChar[i] = s.pop()
		} else {
			s.pushFixed(blend.BuildChar[i])
			r.onStack = 1
		}
	case otherIfElse:
		r.pushChoice()
		r.onStack = 1
	case otherRandom:
		s.pushFixed(r.program.random())
		r.onStack = 1
	default:
		if index < 0 {
			return r.stopIf(true, stop)
		}
		// Keep the operands. The operator pop puts them on the stack again.
		r.results = min(operands, maxResults)
		for i := r.results - 1; i >= 0; i-- {
			r.resultStore[i] = s.pop()
		}
	}
	return keepStack
}

// addFlexPoint adds the current point to a flex, which has a reference point and two curves. The result is false if no
// flex started.
func (r *run) addFlexPoint() bool {
	if !r.flex {
		return false
	}
	i := r.flexPoints
	r.flexPoints++
	if i > 0 && i < flexPointCount {
		r.flexStore[(i-1)%3] = r.at
		if i%3 == 0 {
			r.curveTo(r.flexStore[0], r.flexStore[1], r.flexStore[2])
		}
	}
	return true
}

// blendDesigns calculates numbers from the numbers of all master designs. The result is false if the program is wrong.
//
// Parameters:
//   - index: the number of the "other subroutine".
//   - operands: the number of operands.
func (r *run) blendDesigns(index int32, operands int) bool {
	blend := r.program.Blend
	count := int(index) - otherCountersEnd
	if index == otherBlend6 {
		count++
	}
	if blend == nil || operands != count*len(blend.Weights) {
		return false
	}
	s := &r.stack
	first := len(s.numbers) - operands
	delta := first + count
	for i := first; i < first+count; i++ {
		v := s.at(i)
		for _, weight := range blend.Weights[1:] {
			v += mul(s.at(delta), weight)
			delta++
		}
		s.set(i, v)
	}
	s.drop(operands - count)
	r.onStack = count
	return true
}
