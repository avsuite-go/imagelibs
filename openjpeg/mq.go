// Copyright (c) 2002-2014, Universite catholique de Louvain (UCL), Belgium
// Copyright (c) 2002-2014, Professor Benoit Macq
// Copyright (c) 2001-2003, David Janssens
// Copyright (c) 2002-2003, Yannick Verschueren
// Copyright (c) 2003-2007, Francois-Olivier Devaux
// Copyright (c) 2003-2014, Antonin Descampe
// Copyright (c) 2005, Herve Drolon, FreeImage Team
// Copyright (c) 2008, Jerome Fimes, Communications & Systemes
// Use of this source code is governed by the BSD license in the LICENSE file.
//
// Ported from OpenJPEG 2.5.4: src/lib/openjp2/mqc.c, mqc_inl.h

package openjpeg

// mqState is one state of the probability model of the MQ coder. There is one
// entry for each pair of a state number and a most probable symbol (MPS).
type mqState struct {
	qe   int32    // Probability of the least probable symbol (LPS).
	mps  uint32   // Most probable symbol.
	nmps *mqState // Next state after an MPS.
	nlps *mqState // Next state after an LPS.
}

// mqStates has the states in the order (number, MPS): the state n with the MPS m
// is at 2*n+m.
var mqStates = buildMQStates()

// buildMQStates makes the state table from table C.2 of the standard.
func buildMQStates() *[47 * 2]mqState {
	rows := [47]struct {
		qe         int32
		nmps, nlps uint8
		swap       uint8 // 1 if an LPS changes the MPS.
	}{
		{0x5601, 1, 1, 1}, {0x3401, 2, 6, 0}, {0x1801, 3, 9, 0}, {0x0ac1, 4, 12, 0},
		{0x0521, 5, 29, 0}, {0x0221, 38, 33, 0}, {0x5601, 7, 6, 1}, {0x5401, 8, 14, 0},
		{0x4801, 9, 14, 0}, {0x3801, 10, 14, 0}, {0x3001, 11, 17, 0}, {0x2401, 12, 18, 0},
		{0x1c01, 13, 20, 0}, {0x1601, 29, 21, 0}, {0x5601, 15, 14, 1}, {0x5401, 16, 14, 0},
		{0x5101, 17, 15, 0}, {0x4801, 18, 16, 0}, {0x3801, 19, 17, 0}, {0x3401, 20, 18, 0},
		{0x3001, 21, 19, 0}, {0x2801, 22, 19, 0}, {0x2401, 23, 20, 0}, {0x2201, 24, 21, 0},
		{0x1c01, 25, 22, 0}, {0x1801, 26, 23, 0}, {0x1601, 27, 24, 0}, {0x1401, 28, 25, 0},
		{0x1201, 29, 26, 0}, {0x1101, 30, 27, 0}, {0x0ac1, 31, 28, 0}, {0x09c1, 32, 29, 0},
		{0x08a1, 33, 30, 0}, {0x0521, 34, 31, 0}, {0x0441, 35, 32, 0}, {0x02a1, 36, 33, 0},
		{0x0221, 37, 34, 0}, {0x0141, 38, 35, 0}, {0x0111, 39, 36, 0}, {0x0085, 40, 37, 0},
		{0x0049, 41, 38, 0}, {0x0025, 42, 39, 0}, {0x0015, 43, 40, 0}, {0x0009, 44, 41, 0},
		{0x0005, 45, 42, 0}, {0x0001, 45, 43, 0}, {0x5601, 46, 46, 0},
	}
	t := new([47 * 2]mqState)
	for i, r := range rows {
		for m := range uint8(2) {
			t[2*i+int(m)] = mqState{
				qe:   r.qe,
				mps:  uint32(m),
				nmps: &t[2*int(r.nmps)+int(m)],
				nlps: &t[2*int(r.nlps)+int(m^r.swap)],
			}
		}
	}
	return t
}

// Numbers of the contexts of the code-block coder.
const (
	ctxZC    = 0  // First of 9 contexts for zero coding.
	ctxSC    = 9  // First of 5 contexts for sign coding.
	ctxMag   = 14 // First of 3 contexts for magnitude refinement.
	ctxAgg   = 17 // Run-length coding.
	ctxUni   = 18 // Uniform distribution.
	ctxCount = 19
)

// mqContexts is the adaptive state that the MQ encoder and the MQ decoder share.
type mqContexts struct {
	// Only the first ctxCount entries are used. With this size, a byte is always a
	// correct index, and the compiler does not add a check.
	ctx [256]*mqState
}

// resetContexts puts all contexts in their initial state.
func (m *mqContexts) resetContexts() {
	for i := range ctxCount {
		m.ctx[i] = &mqStates[0]
	}
	m.ctx[ctxUni] = &mqStates[46*2]
	m.ctx[ctxAgg] = &mqStates[3*2]
	m.ctx[ctxZC] = &mqStates[4*2]
}

// mqDecoder is the MQ arithmetic decoder. It also reads the raw bits of the
// bypass mode.
//
// The registers a and c are those of the standard. The field d is the distance to
// the next event that needs more than one subtraction: the smaller one of the
// distance of c to the LPS interval and the distance of a to the renormalisation.
// Thus the usual symbol (an MPS without renormalisation) costs one subtraction and
// one test. The registers a and c are correct only immediately after sync.
type mqDecoder struct {
	mqContexts
	d     int32  // Distance to the next event.
	dSync int32  // Value of d when a and c were last correct.
	a, c  uint32 // Interval and code registers.
	ct    uint32 // Number of bits in c before the next byte is necessary.
	data  []byte // Segment, with two 0xFF bytes after its end.
	bp    int    // Position in data.

	saved [2]byte // Bytes that the end marker of the segment replaced.
}

// openSegment sets the bytes to read and puts the end marker after them.
//
// Parameters:
//   - buf: the bytes. There must be two more bytes after the segment.
//   - start, n: position and length of the segment.
func (m *mqDecoder) openSegment(buf []byte, start, n int) {
	m.data = buf[start : start+n+2]
	copy(m.saved[:], m.data[n:])
	m.data[n], m.data[n+1] = 0xff, 0xff
	m.bp = 0
}

// closeSegment puts back the bytes that openSegment replaced.
func (m *mqDecoder) closeSegment() {
	copy(m.data[len(m.data)-2:], m.saved[:])
}

// initMQ starts the arithmetic decoder at the start of a segment.
//
// Parameters:
//   - buf, start, n: refer to openSegment.
func (m *mqDecoder) initMQ(buf []byte, start, n int) {
	m.openSegment(buf, start, n)
	m.c = uint32(m.data[0]) << 16 // This is the end marker if the segment is empty.
	m.byteIn()
	m.c <<= 7
	m.ct -= 7
	m.a = 0x8000
	m.sync()
}

// initRaw starts to read raw bits at the start of a segment.
//
// Parameters:
//   - buf, start, n: refer to openSegment.
func (m *mqDecoder) initRaw(buf []byte, start, n int) {
	m.openSegment(buf, start, n)
	m.c, m.ct = 0, 0
}

// sync calculates the distance to the next event from a and c.
func (m *mqDecoder) sync() {
	m.d = min(int32(m.c>>16), int32(m.a)-0x8000)
	m.dSync = m.d
}

// byteIn puts the next byte in the code register. After the end of the segment it
// supplies 1 bits.
func (m *mqDecoder) byteIn() {
	next := uint32(m.data[m.bp+1])
	switch {
	case m.data[m.bp] != 0xff:
		m.bp++
		m.c += next << 8
		m.ct = 8
	case next > 0x8f:
		m.c += 0xff00
		m.ct = 8
	default: // The bit after a 0xFF byte is a stuffed bit.
		m.bp++
		m.c += next << 9
		m.ct = 7
	}
}

// decode reads one symbol.
//
// Parameters:
//   - p: the context, an element of m.ctx.
func (m *mqDecoder) decode(p **mqState) uint32 {
	s := *p
	m.d -= s.qe
	if m.d >= 0 {
		return s.mps
	}
	return m.decodeEvent(p)
}

// decodeEvent completes decode for a symbol that is an LPS, or that causes a
// renormalisation.
//
// Parameters:
//   - p: the context, an element of m.ctx.
func (m *mqDecoder) decodeEvent(p **mqState) uint32 {
	s := *p
	qe := uint32(s.qe)
	// Do the subtractions that decode did not do on a and c.
	used := uint32(m.dSync - m.d)
	a := m.a - used
	c := m.c - (used-qe)<<16
	var bit uint32
	lps := false
	if c>>16 < qe {
		lps = a >= qe
		a = qe
	} else {
		c -= qe << 16
		lps = a < qe
	}
	if lps {
		bit = 1 - s.mps
		*p = s.nlps
	} else {
		bit = s.mps
		*p = s.nmps
	}
	m.c = c
	for a < 0x8000 {
		if m.ct == 0 {
			m.byteIn()
		}
		a <<= 1
		m.c <<= 1
		m.ct--
	}
	m.a = a
	m.sync()
	return bit
}

// rawBit reads one bit in the bypass mode.
func (m *mqDecoder) rawBit() uint32 {
	if m.ct == 0 {
		b := uint32(m.data[m.bp])
		switch {
		case m.c != 0xff:
			m.c, m.ct = b, 8
			m.bp++
		case b > 0x8f:
			m.c, m.ct = 0xff, 8
		default:
			m.c, m.ct = b, 7
			m.bp++
		}
	}
	m.ct--
	return m.c >> m.ct & 1
}

// bypassStart is the value of the bit counter before the first raw bit.
const bypassStart = 0xdeadbeef

// mqEncoder is the MQ arithmetic encoder. It also writes the raw bits of the bypass
// mode.
//
// The registers a and c are those of the standard. The usual symbol (an MPS without
// renormalisation) subtracts its probability from a and adds it to c. Thus encode
// only changes a, and the next event calculates c from the difference to aSync.
type mqEncoder struct {
	mqContexts
	a     int32  // Interval register.
	aSync int32  // Value of a when c was last correct.
	c     uint32 // Code register.
	ct    uint32 // Number of shifts before the next byte is complete.
	// buf has the output from index 1. The byte at index 0 is always 0: the encoder
	// starts with bp on it.
	buf []byte
	bp  int
}

// start prepares the encoder for a new code block.
func (m *mqEncoder) start() {
	m.reset(12)
	m.buf[0] = 0
	m.bp = 0
}

// reset puts the registers in their initial state.
//
// Parameters:
//   - ct: number of shifts before the first byte.
func (m *mqEncoder) reset(ct uint32) {
	m.a, m.aSync, m.c, m.ct = 0x8000, 0x8000, 0, ct
}

// settle makes c correct after symbols without an event.
func (m *mqEncoder) settle() {
	m.c += uint32(m.aSync - m.a)
	m.aSync = m.a
}

// numBytes gives the number of bytes in the output.
func (m *mqEncoder) numBytes() int { return m.bp - 1 }

// encode writes one symbol.
//
// Parameters:
//   - p: the context, an element of m.ctx.
//   - bit: the symbol, 0 or 1.
func (m *mqEncoder) encode(p **mqState, bit uint32) {
	m.a -= (*p).qe
	if m.a < 0x8000 || (*p).mps != bit {
		m.encodeEvent(p, bit)
	}
}

// encodeEvent completes encode for a symbol that is an LPS, or that causes a
// renormalisation.
//
// Parameters:
//   - p: the context, an element of m.ctx.
//   - bit: the symbol, 0 or 1.
func (m *mqEncoder) encodeEvent(p **mqState, bit uint32) {
	s := *p
	a := m.a // The function encode did the subtraction of qe.
	m.c += uint32(m.aSync - (a + s.qe))
	// The larger part of the interval is always for the more probable symbol.
	if mps := s.mps == bit; mps == (a < s.qe) {
		a = s.qe
	} else {
		m.c += uint32(s.qe)
	}
	if s.mps == bit {
		*p = s.nmps
	} else {
		*p = s.nlps
	}
	for a < 0x8000 {
		a <<= 1
		m.c <<= 1
		m.ct--
		if m.ct == 0 {
			m.byteOut()
		}
	}
	m.a, m.aSync = a, a
}

// byteOut moves a complete byte from the code register to the output.
func (m *mqEncoder) byteOut() {
	if m.buf[m.bp] != 0xff && m.c&0x8000000 != 0 {
		// Add the carry to the last byte.
		m.buf[m.bp]++
		m.c &= 0x7ffffff
	}
	if m.buf[m.bp] == 0xff {
		// Put a stuffed bit after a 0xFF byte.
		m.bp++
		m.buf[m.bp] = byte(m.c >> 20)
		m.c &= 0xfffff
		m.ct = 7
		return
	}
	m.bp++
	m.buf[m.bp] = byte(m.c >> 19)
	m.c &= 0x7ffff
	m.ct = 8
}

// flush ends a codeword segment.
func (m *mqEncoder) flush() {
	m.settle()
	limit := m.c + uint32(m.a)
	m.c |= 0xffff
	if m.c >= limit {
		m.c -= 0x8000
	}
	m.c <<= m.ct
	m.byteOut()
	m.c <<= m.ct
	m.byteOut()
	if m.buf[m.bp] != 0xff {
		m.bp++
	}
}

// flushPredictable ends a codeword segment with predictable termination.
func (m *mqEncoder) flushPredictable() {
	m.settle()
	for k := 12 - int32(m.ct); k > 0; k -= int32(m.ct) {
		m.c <<= m.ct
		m.ct = 0
		m.byteOut()
	}
	if m.buf[m.bp] != 0xff {
		m.byteOut()
	}
}

// restart starts a new codeword segment after a termination.
func (m *mqEncoder) restart() {
	m.bp--
	if m.buf[m.bp] == 0xff {
		m.reset(13)
	} else {
		m.reset(12)
	}
}

// segmentMark writes the segmentation symbol at the end of a cleanup pass.
func (m *mqEncoder) segmentMark() {
	for i := uint32(1); i < 5; i++ {
		m.encode(&m.ctx[ctxUni], i%2)
	}
}

// startRaw starts a segment of raw bits.
func (m *mqEncoder) startRaw() { m.c, m.ct = 0, bypassStart }

// putRaw writes one raw bit.
//
// Parameters:
//   - bit: the bit, 0 or 1.
func (m *mqEncoder) putRaw(bit uint32) {
	if m.ct == bypassStart {
		m.ct = 8
	}
	m.ct--
	m.c += bit << m.ct
	if m.ct == 0 {
		m.buf[m.bp] = byte(m.c)
		m.ct = 8
		if m.buf[m.bp] == 0xff {
			m.ct = 7
		}
		m.bp++
		m.c = 0
	}
}

// rawNeedsByte tells if the pending raw bits need one more byte.
//
// Parameters:
//   - predictable: true for predictable termination.
func (m *mqEncoder) rawNeedsByte(predictable bool) bool {
	return m.ct < 7 || m.ct == 7 && (predictable || m.buf[m.bp-1] != 0xff)
}

// flushRaw ends a segment of raw bits.
//
// Parameters:
//   - predictable: true for predictable termination.
func (m *mqEncoder) flushRaw(predictable bool) {
	switch {
	case m.rawNeedsByte(predictable):
		// Fill the byte with the bits 0, 1, 0, 1...
		for bit := uint32(0); m.ct > 0; bit ^= 1 {
			m.ct--
			m.c += bit << m.ct
		}
		m.buf[m.bp] = byte(m.c)
		m.bp++
	case m.ct == 7: // The last byte is 0xFF. It is not necessary.
		m.bp--
	case m.ct == 8 && !predictable && m.buf[m.bp-1] == 0x7f && m.buf[m.bp-2] == 0xff:
		m.bp -= 2
	}
}
