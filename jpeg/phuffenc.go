// Ported to Go from libjpeg-turbo 3.2.2: src/jcphuff.c
//
// Copyright (C) 1995-1997, Thomas G. Lane.
// Copyright (C) 1999, Ken Murchison.
// Copyright (C) 2011, 2015, 2018, 2021-2022, 2024-2025, D. R. Commander.
// Copyright (C) 2016, 2018, 2022, Matthieu Darbois.
// Copyright (C) 2020, Arm Limited.
// Copyright (C) 2021, Alex Richardson.
// Go port: Copyright (C) 2026, the imagelibs authors. This file is an altered version of the originals.
// For conditions of distribution and use, see the LICENSE file.

package jpeg

import "math/bits"

const (
	maxEOBRun = 0x7FFF // largest number of blocks in an end-of-band run
	// maxCorrections is the number of correction bits after which the encoder ends a run.
	maxCorrections = 1000 - blockSize + 1
)

// progressiveEncoder encodes progressive scans.
type progressiveEncoder struct {
	huffOutput
	encode      func(blocks []*block) error // function for the current type of scan
	table       int                         // AC table
	eobRun      int                         // number of blocks without more coefficients
	corrections []uint8                     // correction bits that follow the end-of-band run
}

// start implements scanEncoder.
func (e *progressiveEncoder) start(gather bool) {
	s := e.scan
	e.startTables(gather, s.ss == 0 && s.ah == 0, s.ss != 0)
	e.table = s.comps[0].acTable
	e.eobRun, e.corrections = 0, e.corrections[:0]
	switch {
	case s.ss == 0 && s.ah == 0:
		e.encode = e.encodeDCFirst
	case s.ss == 0:
		e.encode = e.encodeDCRefine
	case s.ah == 0:
		e.encode = e.encodeACFirst
	default:
		e.encode = e.encodeACRefine
	}
}

// finish implements scanEncoder.
func (e *progressiveEncoder) finish() {
	e.endRun()
	e.finishTables()
}

// encodeMCU implements scanEncoder.
func (e *progressiveEncoder) encodeMCU(blocks []*block) error {
	if e.restartDue() {
		e.endRun()
		e.writeRestart()
	}
	return e.encode(blocks)
}

// writeBits writes correction bits.
//
// Parameters: list holds one bit in each entry.
func (e *progressiveEncoder) writeBits(list []uint8) {
	if e.gather {
		return
	}
	for _, b := range list {
		e.w.put(uint64(b), 1)
	}
}

// endRun writes the end-of-band run and its correction bits, if there is one.
func (e *progressiveEncoder) endRun() {
	if e.eobRun == 0 {
		return
	}
	size := bits.Len(uint(e.eobRun)) - 1
	e.symbol(classAC, e.table, size<<4, e.eobRun, uint(size))
	e.eobRun = 0
	e.writeBits(e.corrections)
	e.corrections = e.corrections[:0]
}

// encodeDCFirst encodes the first scan of the DC coefficients.
//
// Parameters: blocks are the blocks of the MCU.
func (e *progressiveEncoder) encodeDCFirst(blocks []*block) error {
	s := e.scan
	for i, b := range blocks {
		ci := s.owner[i]
		v := int(b[0]) >> s.al
		size, extra := magnitude(v - e.lastDC[ci])
		e.lastDC[ci] = v
		if size > s.precision+3 {
			return errCoefTooLarge
		}
		e.symbol(classDC, s.comps[ci].dcTable, size, extra, uint(size))
	}
	return nil
}

// encodeDCRefine encodes one more bit of the DC coefficients.
//
// Parameters: blocks are the blocks of the MCU.
func (e *progressiveEncoder) encodeDCRefine(blocks []*block) error {
	for _, b := range blocks {
		if !e.gather {
			e.w.put(uint64(b[0]>>e.scan.al)&1, 1)
		}
	}
	return nil
}

// encodeACFirst encodes the first scan of a band of AC coefficients.
//
// Parameters: blocks has the one block of the MCU.
func (e *progressiveEncoder) encodeACFirst(blocks []*block) error {
	s, b := e.scan, blocks[0]
	run := 0
	for _, pos := range zigzag[s.ss : s.se+1] {
		v := int(b[pos&63])
		if v < 0 {
			v = -(-v >> s.al) // the division rounds to zero
		} else {
			v >>= s.al
		}
		if v == 0 {
			run++
			continue
		}
		e.endRun()
		for ; run > 15; run -= 16 {
			e.symbol(classAC, e.table, 0xF0, 0, 0)
		}
		size, extra := magnitude(v)
		if size > s.precision+2 {
			return errCoefTooLarge
		}
		e.symbol(classAC, e.table, run<<4|size, extra, uint(size))
		run = 0
	}
	if run > 0 {
		e.eobRun++
		if e.eobRun == maxEOBRun {
			e.endRun()
		}
	}
	return nil
}

// encodeACRefine encodes one more bit of a band of AC coefficients.
//
// Parameters: blocks has the one block of the MCU.
func (e *progressiveEncoder) encodeACRefine(blocks []*block) error {
	s, b := e.scan, blocks[0]
	var abs [blockSize]int // absolute values in the order of the file
	last := 0              // position of the last coefficient that becomes different from zero in this scan
	for k := s.ss; k <= s.se; k++ {
		v := int(b[zigzag[k]])
		abs[k&63] = max(v, -v) >> s.al
		if abs[k&63] == 1 {
			last = k
		}
	}
	run := 0
	// The bits of this block come after the bits of the blocks in the end-of-band run.
	pending := len(e.corrections)
	for k := s.ss; k <= s.se; k++ {
		v := abs[k&63]
		if v == 0 {
			run++
			continue
		}
		for run > 15 && k <= last {
			e.flushRefine(&pending, 0xF0, 0, 0)
			run -= 16
		}
		if v > 1 {
			e.corrections = append(e.corrections, uint8(v&1))
			continue
		}
		sign := 0 // the bit is 1 for a positive value
		if b[zigzag[k]] >= 0 {
			sign = 1
		}
		e.flushRefine(&pending, run<<4|1, sign, 1)
		run = 0
	}
	if run > 0 || len(e.corrections) > pending {
		e.eobRun++
		if e.eobRun == maxEOBRun || len(e.corrections) > maxCorrections {
			e.endRun()
		}
	}
	return nil
}

// flushRefine writes the end-of-band run, a symbol, and the correction bits of the current block.
//
// Parameters: pending is the number of correction bits before the current block, and becomes 0; symbol, extra and size
// describe the symbol.
func (e *progressiveEncoder) flushRefine(pending *int, symbol, extra int, size uint) {
	own := e.corrections[*pending:]
	e.corrections = e.corrections[:*pending]
	e.endRun()
	e.symbol(classAC, e.table, symbol, extra, size)
	e.writeBits(own)
	e.corrections = e.corrections[:0]
	*pending = 0
}
