// Ported to Go from libjpeg-turbo 3.2.2: src/jdinput.c, src/jcmaster.c
//
// Copyright (C) 1991-1997, Thomas G. Lane.
// Copyright (C) 1999, Ken Murchison.
// Copyright (C) 2010, 2016, 2018, 2022, 2024, D. R. Commander.
// Copyright (C) 2015, Google, Inc.
// Modified 2003-2010 by Guido Vollbeding.
// Copyright (C) 2010, 2016, 2018, 2022-2024, 2026, D. R. Commander.
// Go port: Copyright (C) 2026, the imagelibs authors. This file is an altered version of the originals.
// For conditions of distribution and use, see the LICENSE file.

package jpeg

// geometry holds the size of a picture in units of compressed data. The decoder and the encoder embed it.
type geometry struct {
	width, height int
	unit          int // width and height of the smallest unit: 8 for a block, 1 for a sample of a lossless picture
	maxH, maxV    int // largest sampling factors
	imcuRows      int // number of rows of interleaved MCUs
}

// component holds the data of one component while the decoder or the encoder operates.
type component struct {
	Component
	index            int
	dcTable, acTable int
	blocksW, blocksH int         // size of the component in blocks (lossless: in samples)
	quant            *QuantTable // the decoder makes a copy of the table at the first scan of the component

	// Only for the decoder.
	idctSize      int                // width and height of the output of one block, 1 to 16
	width, height int                // size of the component in samples after the inverse transform
	needed        bool               // the output depends on this component
	coefBits      *[2][blockSize]int // accuracy of the coefficients after the current and the previous scan

	// Layout of the component in the current scan.
	mcuW, mcuH               int // size of the part of an MCU in blocks
	lastColWidth, lastHeight int // number of real blocks in the last MCU of a row and in the last MCU row

	coefs    []block // the coefficients of the picture, or of one iMCU row
	coefW    int     // number of blocks in a row of coefs
	coefRows int     // number of rows of blocks in coefs
}

// scan holds the parameters and the layout of a scan.
type scan struct {
	comps      []*component
	ss, se     int // first and last coefficient, or the predictor of a lossless scan
	ah, al     int // high and low bit of the successive approximation
	mcusPerRow int
	restart    int                 // restart interval in MCUs
	owner      [maxBlocksInMCU]int // position in comps for each block of an MCU
	blocks     int                 // number of blocks in an MCU
	progress   bool                // progressive mode
	precision  int                 // sample precision
}

// measure examines the sampling factors and calculates the size of each component.
//
// Parameters: comps are the components.
func (g *geometry) measure(comps []component) error {
	g.maxH, g.maxV = 1, 1
	for i := range comps {
		c := &comps[i]
		if c.H < 1 || c.H > maxSampFactor || c.V < 1 || c.V > maxSampFactor {
			return FormatError("incorrect sampling factors")
		}
		g.maxH, g.maxV = max(g.maxH, c.H), max(g.maxV, c.V)
	}
	for i := range comps {
		c := &comps[i]
		c.blocksW = ceilDiv(g.width*c.H, g.maxH*g.unit)
		c.blocksH = ceilDiv(g.height*c.V, g.maxV*g.unit)
	}
	g.imcuRows = ceilDiv(g.height, g.maxV*g.unit)
	return nil
}

// layout calculates the layout of the MCUs in a scan.
//
// Parameters: s is the scan.
func (g *geometry) layout(s *scan) error {
	if len(s.comps) == 1 {
		c := s.comps[0]
		s.mcusPerRow = c.blocksW
		c.mcuW, c.mcuH, c.lastColWidth = 1, 1, 1
		c.lastHeight = (c.blocksH-1)%c.V + 1
		s.blocks, s.owner[0] = 1, 0
		return nil
	}
	s.mcusPerRow = ceilDiv(g.width, g.maxH*g.unit)
	s.blocks = 0
	for i, c := range s.comps {
		c.mcuW, c.mcuH = c.H, c.V
		c.lastColWidth = (c.blocksW-1)%c.H + 1
		c.lastHeight = (c.blocksH-1)%c.V + 1
		if s.blocks+c.H*c.V > maxBlocksInMCU {
			return FormatError("too many blocks in an MCU")
		}
		for range c.H * c.V {
			s.owner[s.blocks] = i
			s.blocks++
		}
	}
	return nil
}

// mcuRows returns the number of MCU rows in an iMCU row.
//
// Parameters: s is the scan; row is the number of the iMCU row.
func (g *geometry) mcuRows(s *scan, row int) int {
	if len(s.comps) > 1 {
		return 1
	}
	if row == g.imcuRows-1 {
		return s.comps[0].lastHeight
	}
	return s.comps[0].V
}

// blockRows returns the number of rows of real blocks of a component in an iMCU row.
//
// Parameters: c is the component; row is the number of the iMCU row.
func (g *geometry) blockRows(c *component, row int) int {
	if row == g.imcuRows-1 {
		return (c.blocksH-1)%c.V + 1
	}
	return c.V
}

// allocate gets the memory for the coefficients of a component.
//
// Parameters: imcuRows is the number of iMCU rows that must be in memory.
func (c *component) allocate(imcuRows int) {
	c.coefW = roundUp(c.blocksW, c.H)
	c.coefRows = c.V * imcuRows
	c.coefs = make([]block, c.coefW*c.coefRows)
}

// line returns a row of blocks from a position.
//
// Parameters: x and y are the position of the first block.
func (c *component) line(x, y int) []block { return c.coefs[y%c.coefRows*c.coefW+x:] }

// mcu finds the blocks of one MCU.
//
// Parameters: blocks gets the addresses of the blocks; row is the iMCU row; y is the MCU row in the iMCU row; x is the
// number of the MCU in its row.
func (s *scan) mcu(blocks *[maxBlocksInMCU]*block, row, y, x int) []*block {
	n := 0
	for _, c := range s.comps {
		for v := range c.mcuH {
			line := c.line(x*c.mcuW, row*c.V+y+v)
			for h := range c.mcuW {
				blocks[n] = &line[h]
				n++
			}
		}
	}
	return blocks[:n]
}
