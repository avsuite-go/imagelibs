// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/truetype/ttinterp.c of FreeType 2.14.3.

package truetype

import (
	"github.com/avsuite-go/imagelibs/freetype/internal/data"
	"github.com/avsuite-go/imagelibs/freetype/internal/fixed"
	"github.com/avsuite-go/imagelibs/freetype/internal/font"
	"github.com/avsuite-go/imagelibs/freetype/internal/outline"
)

const (
	maxInstructions = 1000000 // the maximum number of instructions in one run
	maxCalls        = 32      // the maximum depth of function calls
	unit14          = 0x4000  // the value 1 in the format 2.14
	interpVersion   = 40      // the version of the interpreter that programs can read

	touchX = 0x08 // a tag of points that an instruction moved in the x direction
	touchY = 0x10
)

// program is one of the three parts of the hinting code.
type program int

const (
	fontProgram program = iota
	sizeProgram
	glyphProgram
)

// These bits stop the movement of points, because gray level pictures look better without it. All horizontal movements
// have no effect. After both IUP instructions, vertical movements also have no effect.
const (
	keepX   = 4
	keepAll = 7
)

// zone is a set of points. The index of the first point in the contours is first.
type zone struct {
	org, cur, orus []fixed.Vector // the scaled points, the points after the movements, and the points in font units
	tags           []byte
	contours       []int
	first          int
}

// contourEnd returns the index of the last point of a contour.
func (z *zone) contourEnd(contour int) int { return z.contours[contour] - z.first }

// unitVector is a direction. The format of the coordinates is 2.14.
type unitVector struct{ x, y int64 }

// mul14 multiplies a by the 2.14 number b.
func mul14(a, b int64) int64 {
	ab := a * b
	return (ab + 0x2000 + ab>>63) >> 14
}

// project returns the length of the vector (x, y) in the direction v.
func (v unitVector) project(x, y int64) int64 {
	switch {
	case v.x == unit14:
		return x
	case v.y == unit14:
		return y
	}
	c := x*v.x + y*v.y
	return (c + 0x2000 + c>>63) >> 14
}

// distance returns the length of the vector from b to a in the direction v.
func (v unitVector) distance(a, b *fixed.Vector) int64 { return v.project(a.X-b.X, a.Y-b.Y) }

// set gives v the direction of the vector (x, y). It does nothing for the zero vector.
func (v *unitVector) set(x, y int64) {
	if x == 0 && y == 0 {
		return
	}
	n, _ := fixed.Vector{X: x, Y: y}.Normalize()
	v.x, v.y = n.X/4, n.Y/4
}

// roundMode is a method to round distances.
type roundMode int

const (
	roundToHalfGrid roundMode = iota
	roundToGrid
	roundToDoubleGrid
	roundDownToGrid
	roundUpToGrid
	roundOff
	roundSuper
	roundSuper45
)

// graphicsState has the values that instructions set and read.
type graphicsState struct {
	rp            [3]int // the reference points
	dual, proj    unitVector
	free          unitVector
	loop          int64
	minDistance   int64
	round         roundMode
	autoFlip      bool
	cvtCutIn      int64
	singleCutIn   int64
	singleValue   int64
	deltaBase     int64
	deltaShift    int64
	control       int
	gep           [3]int // the numbers of the zones
	period, phase int64  // the values for roundSuper
	threshold     int64
}

// defaultState is the graphics state at the start of the size program.
var defaultState = graphicsState{
	dual: unitVector{x: unit14}, proj: unitVector{x: unit14}, free: unitVector{x: unit14},
	loop: 1, minDistance: 64, round: roundToGrid, autoFlip: true, cvtCutIn: 68, deltaBase: 9, deltaShift: 3,
	gep: [3]int{1, 1, 1},
}

// definition is a function or an instruction that a program defined.
type definition struct {
	number     int64
	in         program
	start, end int
}

// findDefinition returns the definition with a number, or nil.
func findDefinition(list []definition, number int64) *definition {
	if number >= 0 && number < int64(len(list)) && list[number].number == number {
		return &list[number]
	}
	for i := range list {
		if list[i].number == number {
			return &list[i]
		}
	}
	return nil
}

// call is an entry of the call stack.
type call struct {
	in    program // the position after the call
	ip    int
	count int64
	def   *definition
}

// limits has the values of the table "maxp" for the interpreter.
type limits struct{ twilight, storage, functions, instructions, stack int }

// interp is the interpreter for the hinting programs of a font at one size.
type interp struct {
	limits
	glyphs int
	// The font has the values in cvtUnits. The size program scales them.
	cvtUnits data.Bytes

	// The size metrics.
	metrics        font.SizeMetrics
	scale, ppem    int64
	xRatio, yRatio int64
	pointSize      int64

	// The state that the font program and the size program leave.
	saved                  graphicsState
	functions, definitions []definition
	savedCVT, savedStorage []int64
	savedTwilight          zone

	// The state of the current program.
	graphicsState
	code       [3]data.Bytes
	run, in    program // the program that started, and the program of the current instruction
	ip, length int
	opcode     int
	stack      []int64
	top        int
	args       int // the position of the first argument in the stack
	newTop     int
	calls      []call
	cvt        []int64
	storage    []int64
	glyphCVT   []int64 // a copy of the values, because a glyph program must not change them for other glyphs
	glyphStore []int64
	ownCVT     bool
	ownStorage bool
	pts        zone
	twilight   zone
	zp         [3]*zone
	move       fixed.Vector // the freedom vector divided by its projection
	xScale     int64        // the scale from orus to org
	yScale     int64
	keep       int
	gray       bool // the glyph becomes a picture with gray levels
	composite  bool
	loopCalls  int64
	jumps      int
	maxLoops   int64
	err        error
}

// newInterp makes an interpreter.
//
// Parameters:
//   - l: the limits from the font.
//   - glyphs: the number of glyphs.
//   - cvt: the control values in font units.
//   - fontCode, sizeCode: the programs from the tables "fpgm" and "prep".
func newInterp(l limits, glyphs int, cvt, fontCode, sizeCode data.Bytes) *interp {
	m := &interp{limits: l, glyphs: glyphs, cvtUnits: cvt, saved: defaultState, code: [3]data.Bytes{fontCode, sizeCode}}
	m.stack = make([]int64, l.stack+max(l.stack/2, 128))
	m.savedCVT = make([]int64, len(cvt)/2)
	m.savedStorage = make([]int64, l.storage)
	n := l.twilight + 4
	points := make([]fixed.Vector, 3*n)
	m.savedTwilight = zone{org: points[:n], cur: points[n : 2*n], orus: points[2*n:], tags: make([]byte, n)}
	return m
}

// load prepares the interpreter for a program.
func (m *interp) load() {
	m.cvt, m.storage, m.twilight = m.savedCVT, m.savedStorage, m.savedTwilight
	m.ownCVT, m.ownStorage = false, false
	m.xScale, m.yScale = m.metrics.XScale, m.metrics.YScale
}

// save keeps the values of the graphics state that the glyph programs use.
func (m *interp) save() {
	s := defaultState
	g := &m.graphicsState
	s.minDistance, s.cvtCutIn, s.singleCutIn, s.singleValue = g.minDistance, g.cvtCutIn, g.singleCutIn, g.singleValue
	s.deltaBase, s.deltaShift, s.autoFlip, s.control = g.deltaBase, g.deltaShift, g.autoFlip, g.control
	m.saved = s
}

// runFontProgram runs the program that defines the functions.
func (m *interp) runFontProgram() error {
	m.load()
	if err := m.start(fontProgram); err != nil {
		return err
	}
	m.save()
	return nil
}

// runSizeProgram scales the control values and runs the program for the size.
func (m *interp) runSizeProgram() error {
	m.saved = defaultState
	clear(m.savedTwilight.org)
	clear(m.savedTwilight.cur)
	m.load()
	clear(m.storage)
	for i := range m.cvt {
		m.cvt[i] = fixed.Mul(int64(m.cvtUnits.I16(2*i)), m.scale)
	}
	if err := m.start(sizeProgram); err != nil {
		return err
	}
	m.save()
	return nil
}

// runGlyphProgram runs the program of a glyph. An error keeps the movements before the error.
//
// Parameters:
//   - code: the program.
//   - z: the points of the glyph.
//   - composite: the glyph consists of other glyphs.
func (m *interp) runGlyphProgram(code data.Bytes, z zone, composite bool) {
	m.code[glyphProgram] = code
	m.pts, m.composite = z, composite
	_ = m.start(glyphProgram)
	m.pts = zone{}
}

// start runs a program from its first instruction.
func (m *interp) start(p program) error {
	if len(m.code[p]) == 0 {
		return nil
	}
	m.run, m.in, m.ip = p, p, 0
	m.zp = [3]*zone{&m.pts, &m.pts, &m.pts}
	points, values := len(m.pts.cur), len(m.cvt)
	if n := min(max(30, 2*(points+values)), 0xFFFF); len(m.twilight.cur) > n {
		t := &m.twilight
		t.org, t.cur, t.orus, t.tags = t.org[:n], t.cur[:n], t.orus[:n], t.tags[:n]
	}
	m.loopCalls, m.jumps = 0, 0
	m.maxLoops = int64(300 + 22*values)
	if points > 0 {
		m.maxLoops = int64(max(50, 10*points) + max(50, values/10))
	}
	m.maxLoops = min(m.maxLoops, 100*int64(m.glyphs))
	m.graphicsState = m.saved
	m.updateMove()
	m.keep &^= 3
	m.top, m.calls, m.err = 0, m.calls[:0], nil
	return m.execute()
}

// updateMove calculates the vector for a movement of the length 1.
func (m *interp) updateMove() {
	dot := (m.proj.x*m.free.x + m.proj.y*m.free.y + 0x2000) >> 14
	switch {
	case dot >= 0x3FFE:
		m.move = fixed.Vector{X: m.free.x * 4, Y: m.free.y * 4}
	case -0x400 < dot && dot < 0x400:
		m.move = fixed.Vector{}
	default:
		m.move = fixed.Vector{X: m.free.x * fixed.One / dot, Y: m.free.y * fixed.One / dot}
	}
}

// movePoint moves a point until its projection changed by a distance.
//
// Parameters:
//   - z: the zone of the point.
//   - p: the point.
//   - distance: the distance.
func (m *interp) movePoint(z *zone, p int, distance int64) {
	if m.move.X != 0 {
		if m.keep == 0 {
			z.cur[p].X += fixed.Mul(distance, m.move.X)
		}
		z.tags[p] |= touchX
	}
	if m.move.Y != 0 {
		if m.keep != keepAll {
			z.cur[p].Y += fixed.Mul(distance, m.move.Y)
		}
		z.tags[p] |= touchY
	}
}

// shiftPoint moves a point of the third zone.
//
// Parameters:
//   - p: the point.
//   - dx, dy: the distance.
//   - touch: mark the point as moved.
func (m *interp) shiftPoint(p int, dx, dy int64, touch bool) {
	z := m.zp[2]
	if m.free.x != 0 {
		if m.keep == 0 {
			z.cur[p].X += dx
		}
		if touch {
			z.tags[p] |= touchX
		}
	}
	if m.free.y != 0 {
		if m.keep != keepAll {
			z.cur[p].Y += dy
		}
		if touch {
			z.tags[p] |= touchY
		}
	}
}

// roundDistance rounds a distance. The sign does not change.
func (m *interp) roundDistance(d int64) int64 {
	if d < 0 {
		return -m.roundPositive(-d)
	}
	return m.roundPositive(d)
}

// roundPositive rounds a distance that is not negative.
func (m *interp) roundPositive(d int64) int64 {
	switch m.round {
	case roundToHalfGrid:
		return fixed.PixFloor(d) + 32
	case roundToGrid:
		return fixed.PixRound(d)
	case roundToDoubleGrid:
		return fixed.PadRound(d, 32)
	case roundDownToGrid:
		return fixed.PixFloor(d)
	case roundUpToGrid:
		return fixed.PixCeil(d)
	case roundSuper:
		d = (d+m.threshold-m.phase)&-m.period + m.phase
	case roundSuper45:
		d = (d+m.threshold-m.phase)/m.period*m.period + m.phase
	}
	if d < 0 {
		return m.phase
	}
	return d
}

// setSuperRound sets the values for roundSuper and roundSuper45.
//
// Parameters:
//   - mode: the method.
//   - grid: the period of the grid.
//   - selector: the argument of the instruction.
func (m *interp) setSuperRound(mode roundMode, grid, selector int64) {
	m.round = mode
	switch selector & 0xC0 {
	case 0:
		m.period = grid / 2
	case 0x80:
		m.period = grid * 2
	default:
		m.period = grid
	}
	m.phase = m.period * (selector >> 4 & 3) / 4
	if selector&15 == 0 {
		m.threshold = m.period - 1
	} else {
		m.threshold = (selector&15 - 4) * m.period / 8
	}
	m.period >>= 8
	m.phase >>= 8
	m.threshold >>= 8
}

// stretched tells if the horizontal and the vertical size are different.
func (m *interp) stretched() bool { return m.metrics.XPPEM != m.metrics.YPPEM }

// ratio returns the relation between the size in the direction of the projection and the larger size.
func (m *interp) ratio() int64 {
	switch {
	case m.proj.y == 0:
		return m.xRatio
	case m.proj.x == 0:
		return m.yRatio
	}
	return fixed.Vector{X: mul14(m.xRatio, m.proj.x), Y: mul14(m.yRatio, m.proj.y)}.Length()
}

// currentPPEM returns the size in the direction of the projection.
func (m *interp) currentPPEM() int64 {
	if m.stretched() {
		return fixed.Mul(m.ppem, m.ratio())
	}
	return m.ppem
}

// readCVT returns a control value.
func (m *interp) readCVT(i int64) int64 {
	if m.stretched() {
		return fixed.Mul(m.cvt[i], m.ratio())
	}
	return m.cvt[i]
}

// changeCVT sets a control value or adds to it.
//
// Parameters:
//   - i: the index of the value.
//   - value: the new value, or the difference.
//   - add: add the value.
func (m *interp) changeCVT(i, value int64, add bool) {
	if m.run == glyphProgram && !m.ownCVT {
		m.glyphCVT = append(m.glyphCVT[:0], m.cvt...)
		m.cvt, m.ownCVT = m.glyphCVT, true
	}
	if m.stretched() {
		value = fixed.Div(value, m.ratio())
	}
	if add {
		value += m.cvt[i]
	}
	m.cvt[i] = value
}

// store writes a value to the storage area.
func (m *interp) store(i, value int64) {
	if m.run == glyphProgram && !m.ownStorage {
		m.glyphStore = append(m.glyphStore[:0], m.storage...)
		m.storage, m.ownStorage = m.glyphStore, true
	}
	m.storage[i] = value
}

// fail stops the program.
func (m *interp) fail() { m.err = font.ErrHints }

// jumpTo continues at a position of a program.
func (m *interp) jumpTo(p program, ip int) {
	if ip > len(m.code[p]) {
		m.fail()
		return
	}
	m.in, m.ip, m.length = p, ip, 0
}

// jump continues at a distance from the current instruction.
func (m *interp) jump(offset int64) {
	if offset == 0 && m.args == 0 {
		m.fail()
		return
	}
	ip := int64(m.ip) + offset
	if ip < 0 || ip > int64(len(m.code[m.in])) && len(m.calls) > 0 ||
		len(m.calls) > 0 && ip > int64(m.calls[len(m.calls)-1].def.end) {
		m.fail()
		return
	}
	m.ip, m.length = int(min(ip, int64(len(m.code[m.in])))), 0
	if offset < 0 {
		if m.jumps++; int64(m.jumps) > m.maxLoops {
			m.fail()
		}
	}
}

// skip goes to the next instruction and does not execute it. The result is false at the end of the program.
func (m *interp) skip() bool {
	code := m.code[m.in]
	m.ip += m.length
	if m.ip < len(code) {
		m.opcode = int(code[m.ip])
		m.length = 1
		switch op := m.opcode; {
		case op == 0x40 || op == 0x41:
			if m.ip+1 >= len(code) {
				m.fail()
				return false
			}
			m.length = 2 + (op-0x3F)*int(code[m.ip+1])
		case op >= 0xB0 && op < 0xB8:
			m.length = 2 + op - 0xB0
		case op >= 0xB8 && op < 0xC0:
			m.length = 3 + 2*(op-0xB8)
		}
		return true
	}
	m.fail()
	return false
}

// skipBranch skips the instructions to the end of an IF block.
//
// Parameters:
//   - toElse: stop also at the ELSE instruction of the block.
func (m *interp) skipBranch(toElse bool) {
	for depth := 1; depth > 0 && m.skip(); {
		switch m.opcode {
		case 0x58: // IF
			depth++
		case 0x1B: // ELSE
			if toElse && depth == 1 {
				return
			}
		case 0x59: // EIF
			depth--
		}
	}
}

// define adds a function or an instruction, and skips its code.
//
// Parameters:
//   - list: the list of the definitions.
//   - limit: the maximum length of the list.
//   - number: the number of the function or the instruction.
//   - maxNumber: the maximum for the number.
func (m *interp) define(list *[]definition, limit int, number, maxNumber int64) {
	if m.run == glyphProgram || number < 0 || number > maxNumber {
		m.fail()
		return
	}
	def := findDefinition(*list, number)
	if def == nil {
		if len(*list) >= limit {
			m.fail()
			return
		}
		*list = append(*list, definition{})
		def = &(*list)[len(*list)-1]
	}
	*def = definition{number: number, in: m.in, start: m.ip + 1, end: def.end}
	for m.skip() {
		switch m.opcode {
		case 0x89, 0x2C: // IDEF, FDEF
			m.fail()
			return
		case 0x2D: // ENDF
			def.end = m.ip
			return
		}
	}
}

// call runs a function.
//
// Parameters:
//   - def: the function.
//   - count: the number of repetitions.
func (m *interp) call(def *definition, count int64) {
	if def == nil || len(m.calls) >= maxCalls {
		m.fail()
		return
	}
	if count <= 0 {
		return
	}
	m.calls = append(m.calls, call{in: m.in, ip: m.ip + 1, count: count, def: def})
	m.jumpTo(def.in, def.start)
}

// endFunction repeats a function or returns to the caller.
func (m *interp) endFunction() {
	if len(m.calls) == 0 {
		m.fail()
		return
	}
	c := &m.calls[len(m.calls)-1]
	c.count--
	if c.count > 0 {
		m.ip, m.length = c.def.start, 0
		return
	}
	m.calls = m.calls[:len(m.calls)-1]
	m.jumpTo(c.in, c.ip)
}

// push copies numbers from the program to the stack.
//
// Parameters:
//   - n: the number of values.
//   - words: the values have 16 bits.
//   - ip: the position before the first value.
func (m *interp) push(n int, words bool, ip int) {
	code := m.code[m.in]
	size := 1
	if words {
		size = 2
	}
	if ip+size*n >= len(code) || n > len(m.stack)-m.args {
		m.fail()
		return
	}
	values := code[ip+1:]
	for i := range n {
		if words {
			m.stack[m.args+i] = int64(values.I16(2 * i))
		} else {
			m.stack[m.args+i] = int64(values[i])
		}
	}
	m.newTop = m.args + n
	m.ip = ip + size*n
}

// popPoints calls f for each of the points that a loop instruction takes from the stack.
func (m *interp) popPoints(f func(p int)) {
	loop := m.loop
	m.loop = 1
	if int64(m.newTop) < loop {
		return
	}
	m.newTop -= int(loop)
	for i := m.args - 1; i >= m.args-int(loop); i-- {
		f(int(uint16(m.stack[i])))
	}
}

// execute runs instructions until the end of the program.
func (m *interp) execute() error {
	for range maxInstructions {
		op := int(m.code[m.in][m.ip])
		m.opcode, m.length = op, 1
		pops := int(popCount[op])
		m.args = m.top - pops
		if m.args < 0 {
			clear(m.stack[:pops])
			m.args = 0
		}
		m.newTop = m.args + int(pushCount[op])
		if m.newTop > len(m.stack) {
			return font.ErrHints
		}
		m.instruction(op, m.stack[m.args:])
		if m.err != nil {
			return m.err
		}
		m.top = m.newTop
		m.ip += m.length
		if m.ip >= len(m.code[m.in]) {
			if len(m.calls) > 0 {
				return font.ErrHints
			}
			return nil
		}
	}
	return font.ErrHints
}

// truth returns 1 for true and 0 for false.
func truth(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// instruction runs one instruction.
//
// Parameters:
//   - op: the instruction.
//   - a: the arguments on the stack. The results replace them.
func (m *interp) instruction(op int, a []int64) {
	switch op {
	case 0x00, 0x01, 0x02, 0x03, 0x04, 0x05: // SVTCA, SPVTCA, SFVTCA
		v := unitVector{y: unit14}
		if op&1 != 0 {
			v = unitVector{x: unit14}
		}
		if op < 4 {
			m.proj, m.dual = v, v
		}
		if op&2 == 0 {
			m.free = v
		}
		m.updateMove()
	case 0x06, 0x07: // SPVTL
		if m.lineVector(a, (*zone).current, &m.proj) {
			m.dual = m.proj
			m.updateMove()
		}
	case 0x08, 0x09: // SFVTL
		if m.lineVector(a, (*zone).current, &m.free) {
			m.updateMove()
		}
	case 0x0A: // SPVFS
		m.proj.set(int64(int16(a[0])), int64(int16(a[1])))
		m.dual = m.proj
		m.updateMove()
	case 0x0B: // SFVFS
		m.free.set(int64(int16(a[0])), int64(int16(a[1])))
		m.updateMove()
	case 0x0C: // GPV
		a[0], a[1] = m.proj.x, m.proj.y
	case 0x0D: // GFV
		a[0], a[1] = m.free.x, m.free.y
	case 0x0E: // SFVTPV
		m.free = m.proj
		m.updateMove()
	case 0x0F: // ISECT
		m.intersect(a)
	case 0x10, 0x11, 0x12: // SRP0, SRP1, SRP2
		m.rp[op-0x10] = int(uint16(a[0]))
	case 0x13, 0x14, 0x15: // SZP0, SZP1, SZP2
		m.setZone(a[0], op-0x13, op-0x13)
	case 0x16: // SZPS
		m.setZone(a[0], 0, 2)
	case 0x17: // SLOOP
		if a[0] < 0 {
			m.fail()
			return
		}
		m.loop = min(a[0], 0xFFFF)
	case 0x18: // RTG
		m.round = roundToGrid
	case 0x19: // RTHG
		m.round = roundToHalfGrid
	case 0x1A: // SMD
		m.minDistance = a[0]
	case 0x1B: // ELSE
		m.skipBranch(false)
	case 0x1C: // JMPR
		m.jump(a[0])
	case 0x1D: // SCVTCI
		m.cvtCutIn = a[0]
	case 0x1E: // SSWCI
		m.singleCutIn = a[0]
	case 0x1F: // SSW
		m.singleValue = fixed.Mul(a[0], m.scale)
	case 0x20: // DUP
		a[1] = a[0]
	case 0x21: // POP
	case 0x22: // CLEAR
		m.newTop = 0
	case 0x23: // SWAP
		a[0], a[1] = a[1], a[0]
	case 0x24: // DEPTH
		a[0] = int64(m.top)
	case 0x25: // CINDEX
		if n := a[0]; n <= 0 || n > int64(m.args) {
			a[0] = 0
		} else {
			a[0] = m.stack[m.args-int(n)]
		}
	case 0x26: // MINDEX
		if n := a[0]; n > 0 && n <= int64(m.args) {
			s := m.stack[m.args-int(n) : m.args]
			first := s[0]
			copy(s, s[1:])
			s[n-1] = first
		}
	case 0x27: // ALIGNPTS
		p1, p2 := int(uint16(a[0])), int(uint16(a[1]))
		if p1 < len(m.zp[1].cur) && p2 < len(m.zp[0].cur) {
			d := m.proj.distance(&m.zp[0].cur[p2], &m.zp[1].cur[p1]) / 2
			m.movePoint(m.zp[1], p1, d)
			m.movePoint(m.zp[0], p2, -d)
		}
	case 0x29: // UTP
		if p := int(uint16(a[0])); p < len(m.zp[0].cur) {
			if m.free.x != 0 {
				m.zp[0].tags[p] &^= touchX
			}
			if m.free.y != 0 {
				m.zp[0].tags[p] &^= touchY
			}
		}
	case 0x2A: // LOOPCALL
		m.call(findDefinition(m.functions, a[1]), a[0])
		if m.loopCalls += max(a[0], 0); m.loopCalls > m.maxLoops {
			m.fail()
		}
	case 0x2B: // CALL
		m.call(findDefinition(m.functions, a[0]), 1)
	case 0x2C: // FDEF
		m.define(&m.functions, m.limits.functions, a[0], 0xFFFF)
	case 0x2D: // ENDF
		m.endFunction()
	case 0x2E, 0x2F: // MDAP
		m.touchPoint(int(uint16(a[0])))
	case 0x30, 0x31: // IUP
		m.interpolateUntouched(op == 0x31)
	case 0x32, 0x33: // SHP
		m.shiftPoints()
	case 0x34, 0x35: // SHC
		m.shiftContour(int(uint16(a[0])))
	case 0x36, 0x37: // SHZ
		m.shiftZone(uint32(a[0]))
	case 0x38: // SHPIX
		m.shiftPixels(a[0])
	case 0x39: // IP
		m.interpolatePoints()
	case 0x3A, 0x3B: // MSIRP
		m.moveStackIndirect(int(uint16(a[0])), a[1])
	case 0x3C: // ALIGNRP
		rp := m.rp[0]
		m.popPoints(func(p int) {
			if rp < len(m.zp[0].cur) && p < len(m.zp[1].cur) {
				m.movePoint(m.zp[1], p, -m.proj.distance(&m.zp[1].cur[p], &m.zp[0].cur[rp]))
			}
		})
	case 0x3D: // RTDG
		m.round = roundToDoubleGrid
	case 0x3E, 0x3F: // MIAP
		m.moveIndirectAbsolute(int(uint16(a[0])), a[1])
	case 0x40, 0x41: // NPUSHB, NPUSHW
		if m.ip+1 >= len(m.code[m.in]) {
			m.fail()
			return
		}
		m.push(int(m.code[m.in][m.ip+1]), op == 0x41, m.ip+1)
	case 0x42: // WS
		if uint64(a[0]) < uint64(len(m.storage)) {
			m.store(a[0], a[1])
		}
	case 0x43: // RS
		if uint64(a[0]) < uint64(len(m.storage)) {
			a[0] = m.storage[a[0]]
		} else {
			a[0] = 0
		}
	case 0x44: // WCVTP
		if uint64(a[0]) < uint64(len(m.cvt)) {
			m.changeCVT(a[0], a[1], false)
		}
	case 0x45: // RCVT
		if uint64(a[0]) < uint64(len(m.cvt)) {
			a[0] = m.readCVT(a[0])
		} else {
			a[0] = 0
		}
	case 0x46, 0x47: // GC
		p := uint64(a[0])
		a[0] = 0
		if p < uint64(len(m.zp[2].cur)) {
			if op&1 != 0 {
				a[0] = m.dual.project(m.zp[2].org[p].X, m.zp[2].org[p].Y)
			} else {
				a[0] = m.proj.project(m.zp[2].cur[p].X, m.zp[2].cur[p].Y)
			}
		}
	case 0x48: // SCFS
		if p := int(uint16(a[0])); p < len(m.zp[2].cur) {
			z := m.zp[2]
			m.movePoint(z, p, a[1]-m.proj.project(z.cur[p].X, z.cur[p].Y))
			if m.gep[2] == 0 {
				z.org[p] = z.cur[p]
			}
		}
	case 0x49, 0x4A: // MD
		k, l := int(uint16(a[1])), int(uint16(a[0]))
		a[0] = 0
		if l < len(m.zp[0].cur) && k < len(m.zp[1].cur) {
			if op&1 != 0 {
				a[0] = m.proj.distance(&m.zp[0].cur[l], &m.zp[1].cur[k])
			} else {
				a[0] = m.originalDistance(m.zp[0], l, m.zp[1], k)
			}
		}
	case 0x4B: // MPPEM
		a[0] = m.currentPPEM()
	case 0x4C: // MPS
		a[0] = m.pointSize
	case 0x4D: // FLIPON
		m.autoFlip = true
	case 0x4E: // FLIPOFF
		m.autoFlip = false
	case 0x4F: // DEBUG
		m.fail()
	case 0x50: // LT
		a[0] = truth(a[0] < a[1])
	case 0x51: // LTEQ
		a[0] = truth(a[0] <= a[1])
	case 0x52: // GT
		a[0] = truth(a[0] > a[1])
	case 0x53: // GTEQ
		a[0] = truth(a[0] >= a[1])
	case 0x54: // EQ
		a[0] = truth(a[0] == a[1])
	case 0x55: // NEQ
		a[0] = truth(a[0] != a[1])
	case 0x56: // ODD
		a[0] = m.roundDistance(a[0]) >> 6 & 1
	case 0x57: // EVEN
		a[0] = m.roundDistance(a[0])>>6&1 ^ 1
	case 0x58: // IF
		if a[0] == 0 {
			m.skipBranch(true)
		}
	case 0x59: // EIF
	case 0x5A: // AND
		a[0] = truth(a[0] != 0 && a[1] != 0)
	case 0x5B: // OR
		a[0] = truth(a[0] != 0 || a[1] != 0)
	case 0x5C: // NOT
		a[0] = truth(a[0] == 0)
	case 0x5D: // DELTAP1
		m.deltaPoints(a[0], 0)
	case 0x71, 0x72: // DELTAP2, DELTAP3
		m.deltaPoints(a[0], int64(op-0x70)*16)
	case 0x73, 0x74, 0x75: // DELTAC1, DELTAC2, DELTAC3
		m.exceptions(a[0], int64(op-0x73)*16, func(i, delta int64) {
			if uint64(i) < uint64(len(m.cvt)) {
				m.changeCVT(i, delta, true)
			}
		})
	case 0x5E: // SDB
		m.deltaBase = int64(uint16(a[0]))
	case 0x5F: // SDS
		if uint64(a[0]) > 6 {
			m.fail()
			return
		}
		m.deltaShift = a[0]
	case 0x60: // ADD
		a[0] += a[1]
	case 0x61: // SUB
		a[0] -= a[1]
	case 0x62: // DIV
		if a[1] == 0 {
			m.fail()
			return
		}
		a[0] = fixed.MulDivFloor(a[0], 64, a[1])
	case 0x63: // MUL
		a[0] = fixed.MulDiv(a[0], a[1], 64)
	case 0x64: // ABS
		a[0] = fixed.Abs(a[0])
	case 0x65: // NEG
		a[0] = -a[0]
	case 0x66: // FLOOR
		a[0] = fixed.PixFloor(a[0])
	case 0x67: // CEILING
		a[0] = fixed.PixCeil(a[0])
	case 0x68, 0x69, 0x6A, 0x6B: // ROUND
		a[0] = m.roundDistance(a[0])
	case 0x6C, 0x6D, 0x6E, 0x6F: // NROUND
	case 0x70: // WCVTF
		if uint64(a[0]) < uint64(len(m.cvt)) {
			m.cvt[a[0]] = fixed.Mul(a[1], m.scale)
		}
	case 0x76: // SROUND
		m.setSuperRound(roundSuper, unit14, a[0])
	case 0x77: // S45ROUND
		m.setSuperRound(roundSuper45, 0x2D41, a[0])
	case 0x78: // JROT
		if a[1] != 0 {
			m.jump(a[0])
		}
	case 0x79: // JROF
		if a[1] == 0 {
			m.jump(a[0])
		}
	case 0x7A: // ROFF
		m.round = roundOff
	case 0x7C: // RUTG
		m.round = roundUpToGrid
	case 0x7D: // RDTG
		m.round = roundDownToGrid
	case 0x7E, 0x7F: // SANGW, AA
	case 0x80: // FLIPPT
		m.popPoints(func(p int) {
			if p < len(m.pts.tags) && m.keep != keepAll {
				m.pts.tags[p] ^= outline.TagOn
			}
		})
	case 0x81, 0x82: // FLIPRGON, FLIPRGOFF
		first, last := int(uint16(a[0])), int(uint16(a[1]))
		if m.keep == keepAll || first >= len(m.pts.tags) || last >= len(m.pts.tags) {
			return
		}
		for i := first; i <= last; i++ {
			if op == 0x81 {
				m.pts.tags[i] |= outline.TagOn
			} else {
				m.pts.tags[i] &^= outline.TagOn
			}
		}
	case 0x85: // SCANCTRL controls only pictures without gray levels, and this library does not make them.
	case 0x8D: // SCANTYPE
	case 0x86, 0x87: // SDPVTL
		if m.lineVector(a, (*zone).original, &m.dual) {
			m.lineVector(a, (*zone).current, &m.proj)
			m.updateMove()
		}
	case 0x88: // GETINFO
		a[0] = m.information(a[0])
	case 0x89: // IDEF
		m.define(&m.definitions, m.limits.instructions, a[0], 0xFF)
	case 0x8A: // ROLL
		a[0], a[1], a[2] = a[1], a[2], a[0]
	case 0x8B: // MAX
		a[0] = max(a[0], a[1])
	case 0x8C: // MIN
		a[0] = min(a[0], a[1])
	case 0x8E: // INSTCTRL
		m.setControl(a[1], a[0])
	default:
		switch {
		case op >= 0xE0:
			m.moveIndirectRelative(int(uint16(a[0])), a[1]+1)
		case op >= 0xC0:
			m.moveDirectRelative(int(uint16(a[0])))
		case op >= 0xB8:
			m.push(op-0xB8+1, true, m.ip)
		case op >= 0xB0:
			m.push(op-0xB0+1, false, m.ip)
		default:
			m.call(findDefinition(m.definitions, int64(op)), 1)
		}
	}
}

// setZone selects the zone for the zone pointers from first to last.
func (m *interp) setZone(n int64, first, last int) {
	z := &m.pts
	switch int32(n) {
	case 0:
		z = &m.twilight
	case 1:
	default:
		return
	}
	for i := first; i <= last; i++ {
		m.zp[i], m.gep[i] = z, int(n)
	}
}

// information returns the properties of the interpreter.
func (m *interp) information(selector int64) int64 {
	result := int64(0)
	if selector&1 != 0 {
		result = interpVersion
	}
	if !m.gray {
		return result
	}
	// These bits tell that the glyph becomes a gray level picture with an enlarged horizontal resolution.
	for _, bit := range [...][2]int64{{64, 1 << 13}, {1024, 1 << 17}, {2048, 1 << 18}, {4096, 1 << 19}} {
		if selector&bit[0] != 0 {
			result |= bit[1]
		}
	}
	return result
}

// setControl switches a function of the interpreter on or off.
//
// Parameters:
//   - selector: the function, from 1 to 3.
//   - value: 0, or the bit of the function.
func (m *interp) setControl(selector, value int64) {
	if selector < 1 || selector > 3 {
		return
	}
	bit := int64(1) << (selector - 1)
	if value != 0 && value != bit {
		return
	}
	switch {
	case m.run == sizeProgram:
		m.control = m.control&^int(bit) | int(value)
	case m.run == glyphProgram && selector == 3:
		m.keep = int(value&4) ^ keepX
	}
}
