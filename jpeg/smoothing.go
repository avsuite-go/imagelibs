// Ported to Go from libjpeg-turbo 3.2.2: src/jdcoefct.c
//
// Copyright (C) 1994-1997, Thomas G. Lane.
// Copyright 2009 Pierre Ossman <ossman@cendio.se> for Cendio AB
// Copyright (C) 2010, 2015-2016, 2019-2020, 2022-2026, D. R. Commander.
// Copyright (C) 2015, 2020, Google, Inc.
// Go port: Copyright (C) 2026, the imagelibs authors. This file is an altered version of the originals.
// For conditions of distribution and use, see the LICENSE file.

package jpeg

// dcWindow holds the weights of the DC coefficients of 5x5 blocks around a block.
type dcWindow [25]int

// smoothCoef describes how to estimate one coefficient that the file does not contain with full accuracy.
type smoothCoef struct {
	pos  int       // position of the coefficient in the block
	wide *dcWindow // weights if the file has no data for all these coefficients, thus the DC coefficient also changes
	near *dcWindow // weights in the other cases, or nil if the coefficient does not change
}

// smoothCoefs lists the coefficients in the order of the file.
var smoothCoefs = [...]smoothCoef{
	{
		pos: 0,
		wide: &dcWindow{
			-2, -6, -8, -6, -2,
			-6, 6, 42, 6, -6,
			-8, 42, 152, 42, -8,
			-6, 6, 42, 6, -6,
			-2, -6, -8, -6, -2,
		},
	},
	{
		pos: 1,
		wide: &dcWindow{
			-1, -1, 0, 1, 1,
			-3, 13, 0, -13, 3,
			-3, 38, 0, -38, 3,
			-3, 13, 0, -13, 3,
			-1, -1, 0, 1, 1,
		},
		near: &dcWindow{10: -7, 11: 50, 13: -50, 14: 7},
	},
	{
		pos: 8,
		wide: &dcWindow{
			-1, -3, -3, -3, -1,
			-1, 13, 38, 13, -1,
			0, 0, 0, 0, 0,
			1, -13, -38, -13, 1,
			1, 3, 3, 3, 1,
		},
		near: &dcWindow{2: -7, 7: 50, 17: -50, 22: 7},
	},
	{
		pos: 16,
		wide: &dcWindow{
			0, 0, 1, 0, 0,
			0, 2, 7, 2, 0,
			0, -5, -14, -5, 0,
			0, 2, 7, 2, 0,
			0, 0, 1, 0, 0,
		},
		near: &dcWindow{2: -1, 7: 13, 12: -24, 17: 13, 22: -1},
	},
	{
		pos: 9,
		wide: &dcWindow{
			-1, 0, 0, 0, 1,
			0, 9, 0, -9, 0,
			0, 0, 0, 0, 0,
			0, -9, 0, 9, 0,
			1, 0, 0, 0, -1,
		},
		near: &dcWindow{
			0, -1, 0, 1, 0,
			-1, 10, 0, -10, 1,
			0, 0, 0, 0, 0,
			1, -10, 0, 10, -1,
			0, 1, 0, -1, 0,
		},
	},
	{
		pos: 2,
		wide: &dcWindow{
			0, 0, 0, 0, 0,
			0, 2, -5, 2, 0,
			1, 7, -14, 7, 1,
			0, 2, -5, 2, 0,
			0, 0, 0, 0, 0,
		},
		near: &dcWindow{10: -1, 11: 13, 12: -24, 13: 13, 14: -1},
	},
	{pos: 3, wide: &dcWindow{6: 1, 8: -1, 11: 2, 13: -2, 16: 1, 18: -1}},
	{pos: 10, wide: &dcWindow{6: 1, 7: -3, 8: 1, 16: -1, 17: 3, 18: -1}},
	{pos: 17, wide: &dcWindow{6: 1, 8: -1, 11: -3, 13: 3, 16: 1, 18: -1}},
	{pos: 24, wide: &dcWindow{6: 1, 7: 2, 8: 1, 16: -1, 17: -2, 18: -1}},
}

// smoother estimates missing AC coefficients from the DC coefficients of the adjacent blocks. This hides the edges of
// the blocks in a progressive picture that is not complete.
type smoother struct {
	d     *Decoder
	bits  [][2][len(smoothCoefs)]int // accuracy for each component: current scan and previous scan
	c     *component
	acc   *[len(smoothCoefs)]int // accuracy of the coefficients in the current row
	wide  bool
	lines [5][]block // the current row of blocks and two rows on each side
	work  block
}

// newSmoother makes a smoother, or returns nil if the filter is not possible or not necessary.
//
// Parameters: d is the decoder after the last scan.
func newSmoother(d *Decoder) *smoother {
	s := &smoother{d: d, bits: make([][2][len(smoothCoefs)]int, len(d.reader.comps))}
	useful := false
	for i := range d.reader.comps {
		c := &d.reader.comps[i]
		if c.quant == nil || c.coefBits == nil || c.coefBits[0][0] < 0 {
			return nil
		}
		for k, sc := range smoothCoefs {
			if c.quant[sc.pos] == 0 {
				return nil
			}
			s.bits[i][0][k] = c.coefBits[0][k]
			s.bits[i][1][k] = -1
			if d.reader.numScan > 1 {
				s.bits[i][1][k] = c.coefBits[1][k]
			}
			useful = useful || k > 0 && c.coefBits[0][k] != 0
		}
	}
	if !useful {
		return nil
	}
	return s
}

// start prepares the filter for a row of blocks.
//
// Parameters: c is the component; row is the iMCU row; y is the row of blocks in the iMCU row; rows is the number of
// rows of blocks in this iMCU row.
func (s *smoother) start(c *component, row, y, rows int) {
	s.c = c
	s.acc = &s.bits[c.index][0]
	if row > s.d.lastGood {
		s.acc = &s.bits[c.index][1] // the current scan has no data here
	}
	s.wide = true
	for _, bits := range s.acc[1:] {
		s.wide = s.wide && bits == -1
	}
	line := func(offset int) []block {
		return c.line(0, row*c.V+y+offset)[:c.blocksW]
	}
	// These numbers are not exact in the last iMCU row if it has fewer rows. The C library does the same.
	pos, total := row*rows+y, rows*s.d.imcuRows
	s.lines[2] = line(0)
	s.lines[1], s.lines[3] = s.lines[2], s.lines[2]
	if pos > 0 {
		s.lines[1] = line(-1)
	}
	if pos < total-1 {
		s.lines[3] = line(1)
	}
	s.lines[0], s.lines[4] = s.lines[1], s.lines[3]
	if pos > 1 {
		s.lines[0] = line(-2)
	}
	if pos < total-2 {
		s.lines[4] = line(2)
	}
}

// block returns the coefficients of a block after the filter.
//
// Parameters: x is the number of the block in the row.
func (s *smoother) block(x int) *block {
	var dc [25]int
	last := s.c.blocksW - 1
	for i, line := range s.lines {
		for j := range 5 {
			dc[i*5+j] = int(line[min(max(x+j-2, 0), last)][0])
		}
	}
	s.work = s.lines[2][x]
	for k := 1; k < len(smoothCoefs); k++ {
		sc := &smoothCoefs[k]
		weights := sc.near
		if s.wide {
			weights = sc.wide
		}
		if accuracy := s.acc[k]; weights != nil && accuracy != 0 && s.work[sc.pos] == 0 {
			s.work[sc.pos] = int16(s.estimate(&dc, weights, sc.pos, accuracy))
		}
	}
	if s.wide {
		s.work[0] = int16(s.estimate(&dc, smoothCoefs[0].wide, 0, 0))
	}
	return &s.work
}

// estimate calculates a coefficient.
//
// Parameters: dc holds the DC coefficients of the adjacent blocks; weights are the weights; pos is the position of the
// coefficient; accuracy is the number of missing low bits, which limits the result, or 0 or less for no limit.
func (s *smoother) estimate(dc *[25]int, weights *dcWindow, pos, accuracy int) int {
	num := 0
	for i, w := range weights {
		num += w * dc[i]
	}
	num *= int(s.c.quant[0])
	q := int(s.c.quant[pos])
	pred := (q<<7 + max(num, -num)) / (q << 8)
	if accuracy > 0 && pred >= 1<<accuracy {
		pred = 1<<accuracy - 1
	}
	if num < 0 {
		return -pred
	}
	return pred
}
