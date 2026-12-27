// Ported to Go from libjpeg-turbo 3.2.2: src/jdhuff.c
//
// Copyright (C) 1991-1997, Thomas G. Lane.
// Copyright (C) 1999, Ken Murchison.
// Copyright (C) 2009-2011, 2016, 2018-2019, 2022, D. R. Commander.
// Copyright (C) 2018, Matthias Räncker.
// Go port: Copyright (C) 2026, the imagelibs authors. This file is an altered version of the originals.
// For conditions of distribution and use, see the LICENSE file.

package jpeg

// huffmanDecoder decodes baseline and extended sequential scans.
type huffmanDecoder struct {
	huffScan
}

// newHuffmanDecoder makes the entropy decoder for sequential pictures with Huffman coding.
//
// Parameters: r is the reader of the file.
func newHuffmanDecoder(r *headerReader) entropyDecoder {
	// Motion JPEG frames can be without tables. The standard tables apply to them.
	std := [2][2]*HuffmanTable{{&stdDCLuma, &stdACLuma}, {&stdDCChroma, &stdACChroma}}
	for i, t := range std {
		if r.dcTabs[i] == nil {
			r.dcTabs[i] = t[0]
		}
		if r.acTabs[i] == nil {
			r.acTabs[i] = t[1]
		}
	}
	return &huffmanDecoder{huffScan{r: r}}
}

// startScan implements entropyDecoder.
func (e *huffmanDecoder) startScan() error {
	s := &e.r.scan
	if s.ss != 0 || s.se != blockSize-1 || s.ah != 0 || s.al != 0 {
		e.r.warn("Invalid SOS parameters for sequential JPEG")
	}
	for _, c := range s.comps {
		if err := e.table(c.dcTable, true, 15); err != nil {
			return err
		}
		if err := e.table(c.acTable, false, 255); err != nil {
			return err
		}
	}
	e.reset()
	return nil
}

// decodeMCU implements entropyDecoder. The blocks must be zero before the call.
func (e *huffmanDecoder) decodeMCU(blocks []*block) error {
	e.beginMCU()
	if e.src.insufficient {
		return nil // the blocks stay zero until the next restart
	}
	s := &e.r.scan
	for i, b := range blocks {
		ci := s.owner[i]
		c := s.comps[ci]
		if err := e.decodeBlock(b, &e.lastDC[ci], e.dc[c.dcTable], e.ac[c.acTable]); err != nil {
			return err
		}
	}
	return nil
}

// decodeBlock decodes the coefficients of one block.
//
// Parameters: b gets the coefficients; last is the last DC value of the component; dc and ac are the tables.
func (e *huffmanDecoder) decodeBlock(b *block, last *int, dc, ac *huffDecoder) error {
	// A local copy of the bit reader lets the compiler keep the state in registers.
	r := e.bitReader
	if r.n < minBits {
		r.fill()
	}
	*last += r.signed(r.symbol(dc))
	if *last != int(int32(*last)) {
		return errBadCoef
	}
	b[0] = int16(*last)
	for k := 1; k < blockSize; k++ {
		if r.n < minBits {
			r.fill()
		}
		sym := r.symbol(ac)
		if size := sym & 15; size != 0 {
			k += sym >> 4
			b[zigzag[k]] = int16(r.signed(size))
		} else {
			if sym != 0xF0 {
				break // end of the block
			}
			k += 15
		}
	}
	if r.n < 0 {
		r.overrun()
	}
	e.bitReader = r
	return nil
}
