// Ported to Go from libjpeg-turbo 3.2.2: src/jdlhuff.c, src/jdlossls.c, src/jddiffct.c, src/jlossls.h
//
// Copyright (C) 1991-1997, Thomas G. Lane.
// Copyright (C) 1999, Ken Murchison.
// Copyright (C) 2022, D. R. Commander.
// Copyright (C) 1998, Thomas G. Lane.
// Copyright (C) 2022, 2024, 2026, D. R. Commander.
// Copyright (C) 1994-1997, Thomas G. Lane.
// Copyright (C) 2022, 2024, D. R. Commander.
// Go port: Copyright (C) 2026, the imagelibs authors. This file is an altered version of the originals.
// For conditions of distribution and use, see the LICENSE file.

package jpeg

// predict calculates the prediction of a sample from three adjacent samples.
//
// Parameters: selector is the number of the predictor, 1 to 7; a is the sample on the left; b is the sample above;
// c is the sample above on the left.
func predict(selector, a, b, c int) int {
	switch selector {
	case 1:
		return a
	case 2:
		return b
	case 3:
		return c
	case 4:
		return a + b - c
	case 5:
		return a + (b-c)>>1
	case 6:
		return b + (a-c)>>1
	}
	return (a + b) >> 1
}

// losslessRows holds the sample differences and the last row of one component.
type losslessRows struct {
	diff   []int32 // differences of the rows of one iMCU row
	above  []int32 // last row before the point transform
	stride int
	first  bool // the next row has no row above it for the prediction
}

// losslessDecoder decodes lossless scans with Huffman coding directly into the planes.
type losslessDecoder[S sample] struct {
	huffScan
	d         *Decoder
	planes    []plane[S]
	rows      []losslessRows
	untilRows int // number of MCU rows until the next restart marker
}

// newLosslessDecoder makes a losslessDecoder.
//
// Parameters: d is the decoder; planes get the samples.
func newLosslessDecoder[S sample](d *Decoder, planes []plane[S]) *losslessDecoder[S] {
	l := &losslessDecoder[S]{huffScan: huffScan{r: &d.reader}, d: d, planes: planes}
	l.rows = make([]losslessRows, len(planes))
	for i := range l.rows {
		c := &d.reader.comps[i]
		stride := roundUp(c.blocksW, c.H)
		l.rows[i] = losslessRows{
			diff: make([]int32, stride*c.V), above: make([]int32, c.blocksW), stride: stride,
		}
	}
	return l
}

// startScan implements scanStarter.
func (l *losslessDecoder[S]) startScan() error {
	s := &l.r.scan
	if s.ss < 1 || s.ss > 7 || s.se != 0 || s.ah != 0 || s.al >= s.precision {
		return formatErrorf("invalid lossless parameters Ss=%d Se=%d Ah=%d Al=%d", s.ss, s.se, s.ah, s.al)
	}
	if s.restart%s.mcusPerRow != 0 {
		return formatErrorf("invalid restart interval %d, a multiple of %d is necessary", s.restart, s.mcusPerRow)
	}
	for _, c := range s.comps {
		if err := l.table(c.dcTable, true, 16); err != nil {
			return err
		}
	}
	l.reset()
	l.resetPrediction()
	l.untilRows = s.restart / s.mcusPerRow
	return nil
}

// resetPrediction starts a new prediction in the next row of each component.
func (l *losslessDecoder[S]) resetPrediction() {
	for i := range l.rows {
		l.rows[i].first = true
	}
}

// decodeRow implements rowDecoder.
func (l *losslessDecoder[S]) decodeRow(row int) error {
	s := &l.r.scan
	for y := range l.d.mcuRows(s, row) {
		if s.restart != 0 {
			if l.untilRows == 0 {
				l.restart()
				l.resetPrediction()
				l.untilRows = s.restart / s.mcusPerRow
			}
			l.untilRows--
		}
		l.readDifferences(y)
	}
	for _, c := range s.comps {
		r := &l.rows[c.index]
		for y := range l.d.blockRows(c, row) {
			r.addPrediction(r.diff[y*r.stride:], s)
			dst := l.planes[c.index].at(0, row*c.V+y)
			for x, v := range r.above {
				dst[x] = S(v << s.al)
			}
		}
	}
	return nil
}

// readDifferences decodes the differences of one row of MCUs.
//
// Parameters: y is the number of the MCU row in the iMCU row.
func (l *losslessDecoder[S]) readDifferences(y int) {
	s := &l.r.scan
	if l.src.insufficient {
		for _, c := range s.comps {
			r := &l.rows[c.index]
			clear(r.diff[y*r.stride:][:r.stride*c.mcuH])
		}
		l.resetPrediction()
		return
	}
	for mcu := range s.mcusPerRow {
		for _, c := range s.comps {
			r, table := &l.rows[c.index], l.dc[c.dcTable]
			for v := range c.mcuH {
				dst := r.diff[(y+v)*r.stride+mcu*c.mcuW:][:c.mcuW]
				for x := range dst {
					if l.n < minBits {
						l.fill()
					}
					size := l.symbol(table)
					if size == 16 {
						dst[x] = 32768 // this difference has no extra bits
					} else {
						dst[x] = int32(l.signed(size))
					}
				}
			}
		}
		if l.n < 0 {
			l.overrun()
		}
	}
}

// addPrediction changes one row of differences to samples and stores it as the last row.
//
// Parameters: diff holds the differences; s is the scan.
func (r *losslessRows) addPrediction(diff []int32, s *scan) {
	above := r.above
	diff = diff[:len(above)]
	selector := s.ss
	start := above[0]
	if r.first {
		// The first row uses only the sample on the left.
		r.first = false
		selector = 1
		start = 1 << (s.precision - s.al - 1)
	}
	left := (diff[0] + start) & 0xFFFF
	corner := above[0]
	above[0] = left
	if selector == 1 {
		for x := 1; x < len(above); x++ {
			left = (left + diff[x]) & 0xFFFF
			above[x] = left
		}
		return
	}
	for x := 1; x < len(above); x++ {
		up := above[x]
		left = int32(int(diff[x])+predict(selector, int(left), int(up), int(corner))) & 0xFFFF
		corner = up
		above[x] = left
	}
}
