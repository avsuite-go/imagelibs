// Ported to Go from libjpeg-turbo 3.2.2: src/jcarith.c
//
// Developed 1997-2009 by Guido Vollbeding.
// Copyright (C) 2015, 2018, 2021-2022, D. R. Commander.
// Go port: Copyright (C) 2026, the imagelibs authors. This file is an altered version of the originals.
// For conditions of distribution and use, see the LICENSE file.

package jpeg

// arithEncoder encodes sequential and progressive scans with arithmetic coding.
type arithEncoder struct {
	arithStats
	w         *bitWriter
	scan      *scan
	code      int64 // C register: base of the interval and the output bits
	interval  int64 // A register: size of the interval
	count     int   // number of bits until the next byte is ready
	held      int   // last byte, which a carry can still change, or -1
	heldFF    int   // number of bytes FF after the held byte, which a carry changes to 0
	zeros     int   // number of zero bytes before the held byte; the encoder removes them at the end of the segment
	restarts  int   // number of restart markers in the scan
	untilNext int   // number of MCUs until the next restart marker
	encode    func(blocks []*block)
}

// start implements scanEncoder. Arithmetic coding adapts to the data and thus never needs a pass that counts symbols.
func (e *arithEncoder) start(bool) {
	s := e.scan
	switch {
	case !s.progress:
		e.encode = e.encodeSequential
	case s.ss == 0 && s.ah == 0:
		e.encode = e.encodeDCFirst
	case s.ss == 0:
		e.encode = e.encodeDCRefine
	case s.ah == 0:
		e.encode = e.encodeACFirst
	default:
		e.encode = e.encodeACRefine
	}
	e.restarts, e.untilNext = 0, s.restart
	e.reset()
}

// reset sets the statistics and the registers at the start of a segment.
func (e *arithEncoder) reset() {
	e.arithStats = arithStats{fixed: arithFixedState}
	e.code, e.interval, e.count = 0, 0x10000, 11
	e.held, e.heldFF, e.zeros = -1, 0, 0
}

// encodeMCU implements scanEncoder.
func (e *arithEncoder) encodeMCU(blocks []*block) error {
	if e.scan.restart != 0 {
		if e.untilNext == 0 {
			e.finish()
			e.w.marker(markerRST0 + e.restarts&7)
			e.restarts++
			e.untilNext = e.scan.restart
			e.reset()
		}
		e.untilNext--
	}
	e.encode(blocks)
	return nil
}

// writeZeros writes the zero bytes that must stay in the file, because other bytes follow.
func (e *arithEncoder) writeZeros() {
	for ; e.zeros > 0; e.zeros-- {
		e.w.putByte(0)
	}
}

// release writes the held bytes when their values are final.
//
// Parameters: carry tells that the held byte becomes larger by 1.
func (e *arithEncoder) release(carry bool) {
	if carry {
		if e.held >= 0 {
			e.writeZeros()
			e.w.putByte(byte(e.held + 1))
		}
		e.zeros += e.heldFF // a carry changes each FF to 0
		e.heldFF = 0
		return
	}
	if e.held == 0 {
		e.zeros++
	} else if e.held > 0 {
		e.writeZeros()
		e.w.putByte(byte(e.held))
	}
	if e.heldFF > 0 {
		e.writeZeros()
		for ; e.heldFF > 0; e.heldFF-- {
			e.w.putByte(0xFF)
		}
	}
}

// finish implements scanEncoder. It writes the smallest number of bytes that is sufficient for the decoder.
func (e *arithEncoder) finish() {
	// Find the value in the interval with the largest number of zero bits at the end.
	v := (e.interval - 1 + e.code) & 0xFFFF0000
	if v < e.code {
		v += 0x8000
	}
	e.code = v << e.count
	e.release(e.code&0xF8000000 != 0)
	if e.code&0x7FFF800 != 0 {
		e.writeZeros()
		e.w.putByte(byte(e.code >> 19))
		if e.code&0x7F800 != 0 {
			e.w.putByte(byte(e.code >> 11))
		}
	}
}

// bit encodes one binary decision.
//
// Parameters: st is the statistics bin of the decision; val is the decision, 0 or 1.
func (e *arithEncoder) bit(st *uint8, val int) {
	sv := *st
	state := arithStates[sv&0x7F]
	qe := int64(state.qe)
	e.interval -= qe
	if val != int(sv>>7) {
		// The less probable symbol gets the upper part, but always the smaller one.
		if e.interval >= qe {
			e.code += e.interval
			e.interval = qe
		}
		*st = sv&0x80 ^ state.nextLPS
	} else {
		if e.interval >= 0x8000 {
			return
		}
		if e.interval < qe {
			e.code += e.interval
			e.interval = qe
		}
		*st = sv&0x80 ^ state.nextMPS
	}
	for more := true; more; more = e.interval < 0x8000 {
		e.interval <<= 1
		e.code <<= 1
		if e.count--; e.count == 0 {
			e.byteReady()
		}
	}
}

// byteReady moves the next byte out of the code register.
func (e *arithEncoder) byteReady() {
	if v := int(e.code >> 19); v == 0xFF {
		e.heldFF++
	} else {
		e.release(v > 0xFF)
		e.held = v & 0xFF
	}
	e.code &= 0x7FFFF
	e.count += 8
}

// magnitude encodes the bits of a value after its category.
//
// Parameters: st is the statistics bin; m is the category; v is the absolute value minus 1.
func (e *arithEncoder) magnitude(st *uint8, m, v int) {
	for m >>= 1; m != 0; m >>= 1 {
		bit := 0
		if m&v != 0 {
			bit = 1
		}
		e.bit(st, bit)
	}
}

// encodeDC encodes the difference between a DC coefficient and the last one of the component.
//
// Parameters: ci is the position of the component in the scan; dc is the coefficient.
func (e *arithEncoder) encodeDC(ci, dc int) {
	stats := &e.dcStats[e.scan.comps[ci].dcTable]
	pos := e.dcContext[ci]
	v := dc - e.lastDC[ci]
	if v == 0 {
		e.bit(&stats[pos], 0)
		e.dcContext[ci] = 0
		return
	}
	e.lastDC[ci] = dc
	e.bit(&stats[pos], 1)
	sign := 0
	if v < 0 {
		sign, v = 1, -v
	}
	e.bit(&stats[pos+1], sign)
	pos += 2 + sign
	m := 0
	if v--; v != 0 {
		e.bit(&stats[pos], 1)
		m, pos = e.category(stats[:], dcMagnitudeBin, v)
	}
	e.bit(&stats[pos], 0)
	e.dcContext[ci] = contextOf(m, sign, 0, defaultArithDCHigh)
	e.magnitude(&stats[pos+magnitudeBitsBin], m, v)
}

// category encodes the remaining part of a magnitude category, without the last decision. It returns the category and
// the position of the bin for the last decision.
//
// Parameters: bins are the statistics bins; pos is the first bin; v is the absolute value minus 1, not 0.
func (e *arithEncoder) category(bins []uint8, pos, v int) (int, int) {
	m := 1
	for v >>= 1; v != 0; v >>= 1 {
		e.bit(&bins[pos], 1)
		m <<= 1
		pos++
	}
	return m, pos
}

// shifted returns a coefficient without its low bits. The result is rounded to zero.
//
// Parameters: v is the coefficient; shift is the number of low bits.
func shifted(v int16, shift int) (abs, sign int) {
	if v < 0 {
		return -int(v) >> shift, 1
	}
	return int(v) >> shift, 0
}

// lastPosition returns the position of the last coefficient that is not zero, or 0.
//
// Parameters: b is the block; k is the first position to examine, from the end; shift is the number of low bits to
// ignore.
func lastPosition(b *block, k, shift int) int {
	for ; k > 0; k-- {
		if abs, _ := shifted(b[zigzag[k]], shift); abs != 0 {
			break
		}
	}
	return k
}

// encodeAC encodes the AC coefficients of one block.
//
// Parameters: b holds the coefficients; tbl is the number of the statistics area; first and last are the limits of the
// band; shift is the number of low bits to ignore.
func (e *arithEncoder) encodeAC(b *block, tbl, first, last, shift int) {
	stats := &e.acStats[tbl]
	end := lastPosition(b, last, shift)
	k := first
	for ; k <= end; k++ {
		pos := 3 * (k - 1)
		e.bit(&stats[pos], 0)
		v, sign := shifted(b[zigzag[k]], shift)
		for v == 0 {
			e.bit(&stats[pos+1], 0)
			pos += 3
			k++
			v, sign = shifted(b[zigzag[k]], shift)
		}
		e.bit(&stats[pos+1], 1)
		e.bit(&e.fixed, sign)
		pos += 2
		m := 0
		if v--; v != 0 {
			e.bit(&stats[pos], 1)
			m = 1
			if v > 1 {
				e.bit(&stats[pos], 1)
				start := acMagnitudeHigh
				if k <= defaultArithACK {
					start = acMagnitudeLow
				}
				m, pos = e.category(stats[:], start, v>>1)
				m <<= 1
			}
		}
		e.bit(&stats[pos], 0)
		e.magnitude(&stats[pos+magnitudeBitsBin], m, v)
	}
	if k <= last {
		e.bit(&stats[3*(k-1)], 1) // end of the block
	}
}

// encodeSequential encodes the blocks of a sequential scan.
//
// Parameters: blocks are the blocks of the MCU.
func (e *arithEncoder) encodeSequential(blocks []*block) {
	for i, b := range blocks {
		ci := e.scan.owner[i]
		e.encodeDC(ci, int(b[0]))
		e.encodeAC(b, e.scan.comps[ci].acTable, 1, blockSize-1, 0)
	}
}

// encodeDCFirst encodes the first scan of the DC coefficients.
//
// Parameters: blocks are the blocks of the MCU.
func (e *arithEncoder) encodeDCFirst(blocks []*block) {
	for i, b := range blocks {
		e.encodeDC(e.scan.owner[i], int(b[0])>>e.scan.al)
	}
}

// encodeDCRefine encodes one more bit of the DC coefficients.
//
// Parameters: blocks are the blocks of the MCU.
func (e *arithEncoder) encodeDCRefine(blocks []*block) {
	for _, b := range blocks {
		e.bit(&e.fixed, int(b[0])>>e.scan.al&1)
	}
}

// encodeACFirst encodes the first scan of a band of AC coefficients.
//
// Parameters: blocks has the one block of the MCU.
func (e *arithEncoder) encodeACFirst(blocks []*block) {
	s := e.scan
	e.encodeAC(blocks[0], s.comps[0].acTable, s.ss, s.se, s.al)
}

// encodeACRefine encodes one more bit of a band of AC coefficients.
//
// Parameters: blocks has the one block of the MCU.
func (e *arithEncoder) encodeACRefine(blocks []*block) {
	s, b := e.scan, blocks[0]
	stats := &e.acStats[s.comps[0].acTable]
	end := lastPosition(b, s.se, s.al)
	known := lastPosition(b, end, s.ah) // the decoder already knows this position from the scans before
	k := s.ss
	for ; k <= end; k++ {
		pos := 3 * (k - 1)
		if k > known {
			e.bit(&stats[pos], 0)
		}
		v, sign := shifted(b[zigzag[k]], s.al)
		for v == 0 {
			e.bit(&stats[pos+1], 0)
			pos += 3
			k++
			v, sign = shifted(b[zigzag[k]], s.al)
		}
		if v > 1 {
			e.bit(&stats[pos+2], v&1)
		} else {
			e.bit(&stats[pos+1], 1)
			e.bit(&e.fixed, sign)
		}
	}
	if k <= s.se {
		e.bit(&stats[3*(k-1)], 1) // end of the block
	}
}
