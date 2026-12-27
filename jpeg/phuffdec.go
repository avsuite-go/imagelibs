// Ported to Go from libjpeg-turbo 3.2.2: src/jdphuff.c
//
// Copyright (C) 1995-1997, Thomas G. Lane.
// Copyright (C) 1999, Ken Murchison.
// Copyright (C) 2015-2016, 2018-2022, D. R. Commander.
// Go port: Copyright (C) 2026, the imagelibs authors. This file is an altered version of the originals.
// For conditions of distribution and use, see the LICENSE file.

package jpeg

// progressiveDecoder decodes progressive scans with Huffman coding.
type progressiveDecoder struct {
	huffScan
	decode func(blocks []*block) error // function for the current type of scan
}

// newProgressiveDecoder makes the entropy decoder for progressive pictures with Huffman coding.
//
// Parameters: r is the reader of the file.
func newProgressiveDecoder(r *headerReader) entropyDecoder {
	return &progressiveDecoder{huffScan: huffScan{r: r}}
}

// startProgressiveScan examines the parameters of a progressive scan and records the accuracy of the coefficients.
func (r *headerReader) startProgressiveScan() error {
	s := &r.scan
	bad := false
	if s.ss == 0 {
		bad = s.se != 0
	} else {
		bad = s.ss > s.se || s.se >= blockSize || len(s.comps) != 1
	}
	if s.ah != 0 && s.al != s.ah-1 {
		bad = true
	}
	if bad || s.al > 13 {
		return formatErrorf("invalid progressive parameters Ss=%d Se=%d Ah=%d Al=%d", s.ss, s.se, s.ah, s.al)
	}
	for _, c := range s.comps {
		if c.coefBits == nil {
			c.coefBits = new([2][blockSize]int)
			for i := range blockSize {
				c.coefBits[0][i], c.coefBits[1][i] = -1, -1
			}
		}
		cur, prev := &c.coefBits[0], &c.coefBits[1]
		if s.ss != 0 && cur[0] < 0 {
			r.warn("Inconsistent progression sequence for component %d coefficient %d", c.index, 0)
		}
		// The values of the previous scan help to estimate missing coefficients of a file that ends too early.
		for i := min(s.ss, 1); i <= max(s.se, 9); i++ {
			prev[i] = 0
			if r.numScan > 1 {
				prev[i] = cur[i]
			}
		}
		for i := s.ss; i <= s.se; i++ {
			if s.ah != max(cur[i], 0) {
				r.warn("Inconsistent progression sequence for component %d coefficient %d", c.index, i)
			}
			cur[i] = s.al
		}
	}
	return nil
}

// startScan implements entropyDecoder.
func (e *progressiveDecoder) startScan() error {
	if err := e.r.startProgressiveScan(); err != nil {
		return err
	}
	s := &e.r.scan
	switch {
	case s.ss == 0 && s.ah == 0:
		e.decode = e.decodeDCFirst
		for _, c := range s.comps {
			if err := e.table(c.dcTable, true, 15); err != nil {
				return err
			}
		}
	case s.ss == 0:
		e.decode = e.decodeDCRefine
	default:
		e.decode = e.decodeACFirst
		if s.ah != 0 {
			e.decode = e.decodeACRefine
		}
		if err := e.table(s.comps[0].acTable, false, 255); err != nil {
			return err
		}
	}
	e.reset()
	return nil
}

// decodeMCU implements entropyDecoder.
func (e *progressiveDecoder) decodeMCU(blocks []*block) error {
	e.beginMCU()
	return e.decode(blocks)
}

// decodeDCFirst decodes the first scan of the DC coefficients.
//
// Parameters: blocks are the blocks of the MCU.
func (e *progressiveDecoder) decodeDCFirst(blocks []*block) error {
	if e.src.insufficient {
		return nil
	}
	s := &e.r.scan
	for i, b := range blocks {
		ci := s.owner[i]
		if e.n < minBits {
			e.fill()
		}
		last := &e.lastDC[ci]
		*last += e.signed(e.symbol(e.dc[s.comps[ci].dcTable]))
		if *last != int(int32(*last)) {
			return errBadCoef
		}
		b[0] = int16(*last << s.al)
	}
	if e.n < 0 {
		e.overrun()
	}
	return nil
}

// decodeDCRefine decodes one more bit of the DC coefficients.
//
// Parameters: blocks are the blocks of the MCU.
func (e *progressiveDecoder) decodeDCRefine(blocks []*block) error {
	for _, b := range blocks {
		b[0] |= int16(e.read(1) << e.r.scan.al)
	}
	return nil
}

// readEOBRun reads the number of blocks in an end-of-band run, including the current block.
//
// Parameters: r is the number of extra bits.
func (e *progressiveDecoder) readEOBRun(r int) int { return 1<<r + e.read(r) }

// decodeACFirst decodes the first scan of a band of AC coefficients.
//
// Parameters: blocks has the one block of the MCU.
func (e *progressiveDecoder) decodeACFirst(blocks []*block) error {
	if e.src.insufficient {
		return nil
	}
	if e.eobRun > 0 {
		e.eobRun--
		return nil
	}
	s, b := &e.r.scan, blocks[0]
	table := e.ac[s.comps[0].acTable]
	for k := s.ss; k <= s.se; k++ {
		if e.n < minBits {
			e.fill()
		}
		sym := e.symbol(table)
		r, size := sym>>4, sym&15
		if size != 0 {
			k += r
			b[zigzag[k]] = int16(e.signed(size) << s.al)
		} else if r == 15 {
			k += 15
		} else {
			e.eobRun = e.readEOBRun(r) - 1
			break
		}
	}
	if e.n < 0 {
		e.overrun()
	}
	return nil
}

// refine reads one more bit of a coefficient that is not zero.
//
// Parameters: c is the coefficient; bit is the value of the new bit.
func (e *progressiveDecoder) refine(c *int16, bit int16) {
	if e.read(1) != 0 && *c&bit == 0 {
		if *c >= 0 {
			*c += bit
		} else {
			*c -= bit
		}
	}
}

// decodeACRefine decodes one more bit of a band of AC coefficients.
//
// Parameters: blocks has the one block of the MCU.
func (e *progressiveDecoder) decodeACRefine(blocks []*block) error {
	if e.src.insufficient {
		return nil
	}
	s, b := &e.r.scan, blocks[0]
	table := e.ac[s.comps[0].acTable]
	bit := int16(1) << s.al
	k := s.ss
	if e.eobRun == 0 {
		for ; k <= s.se; k++ {
			if e.n < minBits {
				e.fill()
			}
			sym := e.symbol(table)
			r, size := sym>>4, sym&15
			var value int16
			if size != 0 {
				if size != 1 {
					e.r.warn("Corrupt JPEG data: bad Huffman code")
				}
				value = -bit
				if e.read(1) != 0 {
					value = bit
				}
			} else if r != 15 {
				e.eobRun = e.readEOBRun(r)
				break
			}
			// Go to the position of the new coefficient: skip r zeros and refine the other coefficients.
			for ; k <= s.se; k++ {
				if c := &b[zigzag[k]]; *c != 0 {
					e.refine(c, bit)
				} else if r--; r < 0 {
					break
				}
			}
			if value != 0 {
				b[zigzag[k]] = value
			}
		}
	}
	if e.eobRun > 0 {
		for ; k <= s.se; k++ {
			if c := &b[zigzag[k]]; *c != 0 {
				e.refine(c, bit)
			}
		}
		e.eobRun--
	}
	if e.n < 0 {
		e.overrun()
	}
	return nil
}
