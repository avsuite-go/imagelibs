// Ported to Go from libjpeg-turbo 3.2.2: src/jcmarker.c
//
// Copyright (C) 1991-1998, Thomas G. Lane.
// Modified 2003-2010 by Guido Vollbeding.
// Copyright (C) 1999, Ken Murchison.
// Copyright (C) 2010, 2022, 2026, D. R. Commander.
// Go port: Copyright (C) 2026, the imagelibs authors. This file is an altered version of the originals.
// For conditions of distribution and use, see the LICENSE file.

package jpeg

// writeFileHeader writes the markers at the start of the file.
func (e *Encoder) writeFileHeader() {
	o, w := &e.opts, &e.bw
	w.marker(markerSOI)
	if o.ForceJFIF || o.ColorSpace == ColorGray || o.ColorSpace == ColorYCbCr {
		d := o.Density
		if d == (Density{}) {
			d = Density{X: 1, Y: 1}
		}
		w.segment(markerAPP0, 14)
		w.out = append(w.out, "JFIF\x00\x01\x01"...) // version 1.1
		w.out = append(w.out, d.Unit)
		w.uint16(int(d.X))
		w.uint16(int(d.Y))
		w.uint16(0) // no preview picture
	}
	switch o.ColorSpace {
	case ColorRGB, ColorCMYK:
		w.writeAdobe(0)
	case ColorYCCK:
		w.writeAdobe(2)
	}
}

// writeAdobe writes an Adobe marker, which gives the color space.
//
// Parameters: transform is the code of the color space.
func (w *bitWriter) writeAdobe(transform uint8) {
	w.segment(markerAPP14, 12)
	w.out = append(w.out, "Adobe\x00\x64\x00\x00\x00\x00"...) // version 100, no flags
	w.out = append(w.out, transform)
}

// writeFrameHeader writes the quantization tables and the frame header.
func (e *Encoder) writeFrameHeader() {
	o, w := &e.opts, &e.bw
	baseline := o.Precision == 8
	if o.Lossless == nil {
		var sent [numTables]bool
		for i := range e.comps {
			c := &e.comps[i]
			if wide := e.writeQuantTable(c.QuantTable, sent[c.QuantTable]); wide {
				baseline = false
			}
			sent[c.QuantTable] = true
		}
	}
	marker := markerSOF1
	switch {
	case o.Lossless != nil:
		marker = markerSOF3
	case o.Arithmetic && o.Progressive:
		marker = markerSOF10
	case o.Arithmetic:
		marker = markerSOF9
	case o.Progressive:
		marker = markerSOF2
	case baseline:
		marker = markerSOF0
	}
	w.segment(marker, 6+3*len(e.comps))
	w.out = append(w.out, uint8(o.Precision))
	w.uint16(e.height)
	w.uint16(e.width)
	w.out = append(w.out, uint8(len(e.comps)))
	for i := range e.comps {
		c := &e.comps[i]
		w.out = append(w.out, c.ID, uint8(c.H<<4|c.V), uint8(c.QuantTable))
	}
}

// writeQuantTable writes a quantization table and tells if it has values larger than 255.
//
// Parameters: n is the number of the table; sent tells that the table is already in the file.
func (e *Encoder) writeQuantTable(n int, sent bool) bool {
	table, w := e.quant[n], &e.bw
	wide := false
	for _, q := range table {
		wide = wide || q > 255
	}
	if sent {
		return wide
	}
	if wide {
		w.segment(markerDQT, 1+2*blockSize)
		w.out = append(w.out, uint8(0x10|n))
	} else {
		w.segment(markerDQT, 1+blockSize)
		w.out = append(w.out, uint8(n))
	}
	for _, pos := range zigzag[:blockSize] {
		if wide {
			w.uint16(int(table[pos]))
		} else {
			w.out = append(w.out, uint8(table[pos]))
		}
	}
	return wide
}

// writeScanHeader writes the tables that the scan needs, and the scan header.
func (e *Encoder) writeScanHeader() {
	s, w := &e.scan, &e.bw
	lossless := e.opts.Lossless != nil
	dc := s.ss == 0 && s.ah == 0 || lossless
	if e.opts.Arithmetic {
		e.writeConditioning(dc, s.se != 0)
	} else {
		for _, c := range s.comps {
			if dc {
				e.writeHuffmanTable(classDC, c.dcTable)
			}
			if s.se != 0 {
				e.writeHuffmanTable(classAC, c.acTable)
			}
		}
	}
	if s.restart != e.interval {
		w.segment(markerDRI, 2)
		w.uint16(s.restart)
		e.interval = s.restart
	}
	w.segment(markerSOS, 4+2*len(s.comps))
	w.out = append(w.out, uint8(len(s.comps)))
	for _, c := range s.comps {
		tables := 0
		if dc {
			tables = c.dcTable << 4
		}
		if s.se != 0 {
			tables |= c.acTable
		}
		w.out = append(w.out, c.ID, uint8(tables))
	}
	w.out = append(w.out, uint8(s.ss), uint8(s.se), uint8(s.ah<<4|s.al))
}

// writeHuffmanTable writes a Huffman table, if it is not in the file.
//
// Parameters: class and n select the table.
func (e *Encoder) writeHuffmanTable(class, n int) {
	if e.tables.sent[class][n] {
		return
	}
	e.tables.sent[class][n] = true
	t := e.tables.huffman[class][n]
	count := 0
	for _, bits := range t.Bits {
		count += int(bits)
	}
	e.bw.segment(markerDHT, 17+count)
	e.bw.out = append(e.bw.out, uint8(class<<4|n))
	e.bw.out = append(e.bw.out, t.Bits[1:]...)
	e.bw.out = append(e.bw.out, t.Values[:count]...)
}

// writeConditioning writes the parameters of the arithmetic coder for the tables of the scan.
//
// Parameters: dc and ac tell which classes of tables the scan uses.
func (e *Encoder) writeConditioning(dc, ac bool) {
	var used [2][numTables]bool
	for _, c := range e.scan.comps {
		used[classDC][c.dcTable] = used[classDC][c.dcTable] || dc
		used[classAC][c.acTable] = used[classAC][c.acTable] || ac
	}
	var list []uint8
	for i := range numTables {
		if used[classDC][i] {
			list = append(list, uint8(i), defaultArithDCHigh<<4)
		}
		if used[classAC][i] {
			list = append(list, uint8(0x10|i), defaultArithACK)
		}
	}
	if len(list) > 0 {
		e.bw.segment(markerDAC, len(list))
		e.bw.out = append(e.bw.out, list...)
	}
}
