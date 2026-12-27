// Ported to Go from libjpeg-turbo 3.2.2: src/jdarith.c
//
// Developed 1997-2015 by Guido Vollbeding.
// Copyright (C) 2015-2020, 2022, D. R. Commander.
// Go port: Copyright (C) 2026, the imagelibs authors. This file is an altered version of the originals.
// For conditions of distribution and use, see the LICENSE file.

package jpeg

const (
	dcStatBins = 64  // number of statistics bins for the DC coefficients of a table
	acStatBins = 256 // number of statistics bins for the AC coefficients of a table

	// Positions in the statistics bins, see ITU-T T.81, tables F.4 and F.5.
	dcMagnitudeBin   = 20  // first bin for the magnitude category of a DC difference
	acMagnitudeLow   = 189 // first bin for the magnitude category of an AC coefficient up to the threshold
	acMagnitudeHigh  = 217 // the same for the coefficients after the threshold
	magnitudeBitsBin = 14  // distance from a bin of the category to the bin for the bits of the magnitude
	arithFixedState  = 113 // state with a fixed probability of 0.5
)

// arithStats holds the adaptive statistics of the arithmetic coder and the prediction of the DC coefficients. The
// decoder and the encoder use it.
type arithStats struct {
	dcStats   [numArithTables][dcStatBins]uint8
	acStats   [numArithTables][acStatBins]uint8
	fixed     uint8               // bin with a fixed probability
	lastDC    [maxCompsInScan]int // last DC value of each component of the scan
	dcContext [maxCompsInScan]int // context of the next DC difference: 0, 4, 8, 12 or 16
}

// contextOf selects the context for the next DC difference.
//
// Parameters: m is the magnitude category of this difference; sign is 1 for a negative difference; low and high are
// the bounds of the conditioning.
func contextOf(m, sign int, low, high uint8) int {
	switch {
	case m < 1<<low>>1:
		return 0
	case m > 1<<high>>1:
		return 12 + sign*4
	}
	return 4 + sign*4
}

// arithDecoder decodes sequential and progressive scans with arithmetic coding.
type arithDecoder struct {
	arithStats
	r         *headerReader
	code      int64 // C register: base of the interval and the input bits
	interval  int64 // A register: size of the interval
	count     int   // number of bits in code that are not used; -1 stops the decoder until the next restart
	untilNext int   // number of MCUs until the next restart marker
	decode    func(blocks []*block)
}

// newArithDecoder makes the entropy decoder for arithmetic coding.
//
// Parameters: r is the reader of the file.
func newArithDecoder(r *headerReader) entropyDecoder {
	return &arithDecoder{r: r}
}

// startScan implements entropyDecoder.
func (e *arithDecoder) startScan() error {
	s := &e.r.scan
	e.decode = e.decodeSequential
	if s.progress {
		if err := e.r.startProgressiveScan(); err != nil {
			return err
		}
		switch {
		case s.ss == 0 && s.ah == 0:
			e.decode = e.decodeDCFirst
		case s.ss == 0:
			e.decode = e.decodeDCRefine
		case s.ah == 0:
			e.decode = e.decodeACFirst
		default:
			e.decode = e.decodeACRefine
		}
	} else if s.ss != 0 || s.se != blockSize-1 || s.ah != 0 || s.al != 0 {
		e.r.warn("Invalid SOS parameters for sequential JPEG")
	}
	e.r.insufficient = false
	e.reset()
	return nil
}

// reset sets the statistics and the registers at the start of a segment.
func (e *arithDecoder) reset() {
	e.arithStats = arithStats{fixed: arithFixedState}
	e.code, e.interval = 0, 0
	e.count = -16 // two bytes are necessary to fill the code register
	e.untilNext = e.r.scan.restart
}

// decodeMCU implements entropyDecoder.
func (e *arithDecoder) decodeMCU(blocks []*block) error {
	if e.r.scan.restart != 0 {
		if e.untilNext == 0 {
			e.r.readRestartMarker()
			e.reset()
		}
		e.untilNext--
	}
	e.decode(blocks)
	return nil
}

// nextByte returns the next byte of the segment, or 0 after its end.
func (e *arithDecoder) nextByte() int64 {
	if e.r.unreadMarker != 0 {
		return 0
	}
	c := e.r.readByte()
	if c != 0xFF {
		return int64(c)
	}
	for c == 0xFF {
		c = e.r.readByte()
	}
	if c == 0 {
		return 0xFF
	}
	e.r.unreadMarker = int(c)
	return 0
}

// bit decodes one binary decision.
//
// Parameters: st is the statistics bin of the decision.
func (e *arithDecoder) bit(st *uint8) int {
	for e.interval < 0x8000 {
		e.count--
		if e.count < 0 {
			e.code = e.code<<8 | e.nextByte()
			e.count += 8
			if e.count < 0 { // the register is not full at the start of a segment
				e.count++
				if e.count == 0 {
					e.interval = 0x8000
				}
			}
		}
		e.interval <<= 1
	}
	sv := *st
	state := arithStates[sv&0x7F]
	qe := int64(state.qe)
	e.interval -= qe
	limit := e.interval << e.count
	lps := false // the decision is the less probable symbol
	if e.code >= limit {
		e.code -= limit
		lps = e.interval >= qe
		e.interval = qe
	} else if e.interval < 0x8000 {
		lps = e.interval < qe
	} else {
		return int(sv >> 7)
	}
	if lps {
		*st = sv&0x80 ^ state.nextLPS
		return int(sv>>7) ^ 1
	}
	*st = sv&0x80 ^ state.nextMPS
	return int(sv >> 7)
}

// fail stops the decoder until the next restart.
func (e *arithDecoder) fail() bool {
	e.r.warn("Corrupt JPEG data: bad arithmetic code")
	e.count = -1
	return false
}

// category decodes the remaining part of a magnitude category.
//
// Parameters: m is the category until now; bins are the statistics bins from the current one.
// It returns the category and the position of the last bin, or false if the data is damaged.
func (e *arithDecoder) category(m int, bins []uint8) (int, int, bool) {
	i := 0
	for e.bit(&bins[i]) != 0 {
		m <<= 1
		if m == 0x8000 {
			return 0, 0, e.fail()
		}
		i++
	}
	return m, i, true
}

// magnitude decodes the bits of a value after its category.
//
// Parameters: m is the category; sign is 1 for a negative value; st is the statistics bin.
func (e *arithDecoder) magnitude(m, sign int, st *uint8) int {
	v := m
	for m >>= 1; m != 0; m >>= 1 {
		if e.bit(st) != 0 {
			v |= m
		}
	}
	v++
	if sign != 0 {
		return -v
	}
	return v
}

// decodeDC decodes a DC difference and updates the DC value of a component. It returns false if the data is damaged.
//
// Parameters: ci is the position of the component in the scan.
func (e *arithDecoder) decodeDC(ci int) bool {
	tbl := e.r.scan.comps[ci].dcTable
	stats := &e.dcStats[tbl]
	base := e.dcContext[ci]
	if e.bit(&stats[base]) == 0 {
		e.dcContext[ci] = 0
		return true
	}
	sign := e.bit(&stats[base+1])
	pos := base + 2 + sign
	m := e.bit(&stats[pos])
	if m != 0 {
		var ok bool
		var i int
		if m, i, ok = e.category(m, stats[dcMagnitudeBin:]); !ok {
			return false
		}
		pos = dcMagnitudeBin + i
	}
	e.dcContext[ci] = contextOf(m, sign, e.r.arithL[tbl], e.r.arithU[tbl])
	v := e.magnitude(m, sign, &stats[pos+magnitudeBitsBin])
	e.lastDC[ci] = (e.lastDC[ci] + v) & 0xFFFF
	return true
}

// decodeAC decodes the AC coefficients of one block. It returns false if the data is damaged.
//
// Parameters: b gets the coefficients; tbl is the number of the statistics area; first and last are the limits of the
// band; shift is the number of missing low bits.
func (e *arithDecoder) decodeAC(b *block, tbl, first, last, shift int) bool {
	stats := &e.acStats[tbl]
	for k := first; k <= last; k++ {
		pos := 3 * (k - 1)
		if e.bit(&stats[pos]) != 0 {
			break // end of the block
		}
		for e.bit(&stats[pos+1]) == 0 {
			pos += 3
			k++
			if k > last {
				return e.fail()
			}
		}
		sign := e.bit(&e.fixed)
		pos += 2
		m := e.bit(&stats[pos])
		if m != 0 && e.bit(&stats[pos]) != 0 {
			start := acMagnitudeHigh
			if k <= int(e.r.arithK[tbl]) {
				start = acMagnitudeLow
			}
			var ok bool
			var i int
			if m, i, ok = e.category(m<<1, stats[start:]); !ok {
				return false
			}
			pos = start + i
		}
		b[zigzag[k]] = int16(e.magnitude(m, sign, &stats[pos+magnitudeBitsBin]) << shift)
	}
	return true
}

// decodeSequential decodes the blocks of a sequential scan.
//
// Parameters: blocks are the blocks of the MCU. They must be zero.
func (e *arithDecoder) decodeSequential(blocks []*block) {
	s := &e.r.scan
	for i, b := range blocks {
		ci := s.owner[i]
		if e.count == -1 || !e.decodeDC(ci) {
			return
		}
		b[0] = int16(e.lastDC[ci])
		if !e.decodeAC(b, s.comps[ci].acTable, 1, blockSize-1, 0) {
			return
		}
	}
}

// decodeDCFirst decodes the first scan of the DC coefficients.
//
// Parameters: blocks are the blocks of the MCU.
func (e *arithDecoder) decodeDCFirst(blocks []*block) {
	s := &e.r.scan
	for i, b := range blocks {
		ci := s.owner[i]
		if e.count == -1 || !e.decodeDC(ci) {
			return
		}
		b[0] = int16(e.lastDC[ci] << s.al)
	}
}

// decodeDCRefine decodes one more bit of the DC coefficients.
//
// Parameters: blocks are the blocks of the MCU.
func (e *arithDecoder) decodeDCRefine(blocks []*block) {
	for _, b := range blocks {
		b[0] |= int16(e.bit(&e.fixed) << e.r.scan.al)
	}
}

// decodeACFirst decodes the first scan of a band of AC coefficients.
//
// Parameters: blocks has the one block of the MCU.
func (e *arithDecoder) decodeACFirst(blocks []*block) {
	if s := &e.r.scan; e.count != -1 {
		e.decodeAC(blocks[0], s.comps[0].acTable, s.ss, s.se, s.al)
	}
}

// decodeACRefine decodes one more bit of a band of AC coefficients.
//
// Parameters: blocks has the one block of the MCU.
func (e *arithDecoder) decodeACRefine(blocks []*block) {
	if e.count == -1 {
		return
	}
	s, b := &e.r.scan, blocks[0]
	stats := &e.acStats[s.comps[0].acTable]
	bit := int16(1) << s.al
	// The encoder does not write an end-of-block decision before the last known coefficient.
	known := s.se
	for known > 0 && b[zigzag[known]] == 0 {
		known--
	}
	for k := s.ss; k <= s.se; k++ {
		pos := 3 * (k - 1)
		if k > known && e.bit(&stats[pos]) != 0 {
			break
		}
		for {
			c := &b[zigzag[k]]
			if *c != 0 {
				if e.bit(&stats[pos+2]) != 0 {
					if *c < 0 {
						*c -= bit
					} else {
						*c += bit
					}
				}
				break
			}
			if e.bit(&stats[pos+1]) != 0 {
				*c = bit
				if e.bit(&e.fixed) != 0 {
					*c = -bit
				}
				break
			}
			pos += 3
			k++
			if k > s.se {
				e.fail()
				return
			}
		}
	}
}
