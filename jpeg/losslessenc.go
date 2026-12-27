// Ported to Go from libjpeg-turbo 3.2.2: src/jclhuff.c, src/jclossls.c, src/jcdiffct.c
//
// Copyright (C) 1991-1997, Thomas G. Lane.
// Copyright (C) 1999, Ken Murchison.
// Copyright (C) 2022, 2026, D. R. Commander.
// Copyright (C) 1998, Thomas G. Lane.
// Copyright (C) 2022, 2024, 2026, D. R. Commander.
// Copyright (C) 1994-1997, Thomas G. Lane.
// Go port: Copyright (C) 2026, the imagelibs authors. This file is an altered version of the originals.
// For conditions of distribution and use, see the LICENSE file.

package jpeg

// losslessEncoder predicts the samples, stores the differences and encodes them after the last row. It implements
// rowSink.
type losslessEncoder[S sample] struct {
	e       *Encoder
	out     huffOutput
	diff    [][]uint16 // differences for each component
	above   [][]int    // last row of each component after the point transform
	untilRe int        // number of rows until the prediction starts again
}

// newLosslessEncoder makes a losslessEncoder.
//
// Parameters: e is the encoder.
func newLosslessEncoder[S sample](e *Encoder) (rowSink[S], error) {
	l := &losslessEncoder[S]{e: e, out: huffOutput{w: &e.bw, tables: &e.tables, scan: &e.scan}}
	if err := e.beginScan(0); err != nil {
		return nil, err
	}
	if e.scan.restart%e.scan.mcusPerRow != 0 {
		return nil, UsageError("the restart interval of a lossless picture must be a number of complete rows")
	}
	l.out.startTables(true, true, false)
	for range e.comps {
		l.diff = append(l.diff, make([]uint16, e.width*e.height))
		l.above = append(l.above, make([]int, e.width))
	}
	return l, nil
}

// addRow implements rowSink. It also counts the symbols for the Huffman tables.
func (l *losslessEncoder[S]) addRow(src []S) error {
	e, s := l.e, &l.e.scan
	first := l.untilRe == 0
	if first {
		l.untilRe = e.height
		if s.restart != 0 {
			l.untilRe = s.restart / s.mcusPerRow
		}
	}
	l.untilRe--
	comps := len(l.diff)
	for i, above := range l.above {
		diff := l.diff[i][e.nextRow*e.width:][:len(above)]
		counts := &l.out.counts[classDC][e.comps[i].dcTable]
		selector := s.ss
		prediction := above[0]
		if first {
			// The first row uses only the sample on the left.
			selector = 1
			prediction = 1 << (s.precision - s.al - 1)
		}
		corner := above[0]
		for x := range diff {
			v := int(src[x*comps+i]) >> s.al
			if x > 0 {
				up := above[x]
				prediction = predict(selector, above[x-1], up, corner)
				corner = up
			}
			above[x] = v
			diff[x] = uint16(v - prediction)
			size, _ := differenceBits(diff[x])
			counts[size]++
		}
	}
	return nil
}

// differenceBits returns the number of bits of a difference and its extra bits.
//
// Parameters: d is the difference modulo 65536.
func differenceBits(d uint16) (size, extra int) {
	if d == 0x8000 {
		return 16, 0
	}
	return magnitude(int(int16(d)))
}

// finish implements rowSink.
func (l *losslessEncoder[S]) finish() error {
	e, s := l.e, &l.e.scan
	l.out.finishTables()
	e.writeScanHeaders(0)
	l.out.startTables(false, true, false)
	for pos := range e.width * e.height {
		if l.out.restartDue() {
			l.out.writeRestart()
		}
		for i, c := range s.comps {
			size, extra := differenceBits(l.diff[i][pos])
			bits := uint(size)
			if size == 16 {
				bits = 0 // this difference has no extra bits
			}
			l.out.symbol(classDC, c.dcTable, size, extra, bits)
		}
		if err := e.flush(1 << 16); err != nil {
			return err
		}
	}
	l.out.finishTables()
	return nil
}
