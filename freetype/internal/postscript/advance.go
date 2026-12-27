// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/psaux/t1decode.c of FreeType 2.14.3.

package postscript

import (
	"github.com/avsuite-go/imagelibs/freetype/internal/data"
	"github.com/avsuite-go/imagelibs/freetype/internal/fixed"
)

// advanceReader runs the start of a Type 1 program, until the operator that sets the advance.
type advanceReader struct {
	frames []frame // the programs that run. The last one is active.
	stack  []int64 // the operands in the format 16.16
	large  bool    // a number is too large for this format, and all operands are integers until the operator div
}

// Advance returns the horizontal advance of a Type 1 glyph in font units, in the format 16.16. It does not make the
// outline. The result is false if the program does not start with the advance.
//
// Parameters:
//   - code: the program of the glyph.
func (p *Program) Advance(code []byte) (int32, bool) {
	const (
		maxOperands = 256
		maxCalls    = 16
	)
	r := advanceReader{frames: []frame{{code: code}}}
	for {
		f := &r.frames[len(r.frames)-1]
		if f.next >= len(f.code) {
			return 0, false
		}
		op := int32(f.code[f.next])
		f.next++
		if op >= firstNumber {
			if !r.number(op, f) || len(r.stack) > maxOperands {
				return 0, false
			}
			continue
		}
		if op == opEscape {
			op = -1 - int32(data.Bytes(f.code).U8(f.next))
			f.next++
		}
		n := len(r.stack)
		if r.large && op != -1-escDiv {
			return 0, false
		}
		switch {
		case op == opHSBW && n >= 2:
			return int32(r.stack[n-1]), true
		case op == -1-escSBW && n >= 4:
			return int32(r.stack[n-2]), true
		case op == -1-escDiv && n >= 2:
			r.stack = append(r.stack[:n-2], fixed.Div(r.stack[n-2], r.stack[n-1]))
			r.large = false
		case op == opCallSubr && n >= 1:
			i := int(int16(r.stack[n-1] >> 16))
			if p.LocalIndex != nil {
				var ok bool
				if i, ok = p.LocalIndex[i]; !ok {
					return 0, false
				}
			}
			if i < 0 || i >= len(p.Locals) || len(r.frames) > maxCalls {
				return 0, false
			}
			r.stack = r.stack[:n-1]
			r.frames = append(r.frames, frame{code: p.Locals[i]})
		case op == opReturn && len(r.frames) > 1:
			r.frames = r.frames[:len(r.frames)-1]
		default:
			return 0, false
		}
	}
}

// number reads a number and puts it on the stack. The result is false if the number is not possible.
//
// Parameters:
//   - first: the first byte.
//   - f: the program after the first byte.
func (r *advanceReader) number(first int32, f *frame) bool {
	const largest = 32000
	rest := data.Bytes(f.code).From(f.next)
	v := int(first) - 139
	switch {
	case first == opLong:
		if !rest.Has(0, 4) {
			return false
		}
		v = rest.I32(0)
		f.next += 4
		if v > largest || v < -largest {
			if r.large {
				return false
			}
			r.large = true
		}
	case first >= firstPositiveWord:
		if !rest.Has(0, 1) {
			return false
		}
		f.next++
		if v = int(first-firstPositiveWord)<<8 + rest.U8(0) + 108; first >= firstNegativeWord {
			v = -(int(first-firstNegativeWord)<<8 + rest.U8(0) + 108)
		}
	}
	if !r.large {
		v = int(int32(v) << 16)
	}
	r.stack = append(r.stack, int64(v))
	return true
}
