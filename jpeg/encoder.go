// Ported to Go from libjpeg-turbo 3.2.2: src/jcapimin.c, src/jcapistd.c, src/jcparam.c, src/jcmaster.c
//
// Copyright (C) 1994-1998, Thomas G. Lane.
// Modified 2003-2010 by Guido Vollbeding.
// Copyright (C) 2022, 2024-2026, D. R. Commander.
// Copyright (C) 1994-1996, Thomas G. Lane.
// Copyright (C) 2022, 2024, D. R. Commander.
// Copyright (C) 1991-1998, Thomas G. Lane.
// Modified 2003-2008 by Guido Vollbeding.
// Copyright (C) 1999, Ken Murchison.
// Copyright (C) 2009-2011, 2018, 2023-2024, D. R. Commander.
// Copyright (C) 1991-1997, Thomas G. Lane.
// Copyright (C) 2010, 2016, 2018, 2022-2024, 2026, D. R. Commander.
// Go port: Copyright (C) 2026, the imagelibs authors. This file is an altered version of the originals.
// For conditions of distribution and use, see the LICENSE file.

package jpeg

import "io"

// LosslessOptions selects lossless compression.
type LosslessOptions struct {
	Predictor      int // number of the prediction formula, 1 to 7
	PointTransform int // number of low bits to remove from each sample; with 0, no data is lost
}

// EncodeOptions describes a picture and controls the encoder. Zero values select the defaults of libjpeg-turbo.
type EncodeOptions struct {
	Width, Height int
	Components    int        // number of samples for each pixel
	Precision     int        // number of bits of a sample: 8 (default) or 12, and 2 to 16 for lossless compression
	InputColor    ColorSpace // color space of the pixels that the program gives

	// ColorSpace is the color space of the file. ColorUnknown selects YCbCr for RGB pixels, and the color space of the
	// pixels in the other cases.
	ColorSpace ColorSpace
	// Quality is a number from 1 to 100. The default is 75.
	Quality int
	// ChromaQuality is a different quality for the second quantization table, which YCbCr uses for the colors.
	ChromaQuality int
	// WideQuantTables permits divisors larger than 255, which a baseline decoder cannot read. This has an effect only
	// for a very low quality.
	WideQuantTables bool
	// QuantTables replaces the tables that the quality selects, if they are not nil.
	QuantTables [numTables]*QuantTable
	// TableNumbers holds the number of the quantization table of each component. The default is 0 for the luminance and
	// 1 for the colors.
	TableNumbers []int
	// Sampling holds the horizontal and vertical sampling factors of the components. The default for YCbCr and YCCK is
	// 2x2 for the luminance and 1x1 for the colors.
	Sampling [][2]int
	// DCT is the algorithm of the forward transform.
	DCT DCTMethod
	// Optimize calculates the best Huffman tables. The file becomes smaller, but the encoder must store the picture.
	Optimize bool
	// Progressive writes the picture in several scans with increasing quality.
	Progressive bool
	// Arithmetic uses arithmetic coding, not Huffman coding. Many programs cannot read such files.
	Arithmetic bool
	// Lossless selects lossless compression, if it is not nil.
	Lossless *LosslessOptions
	// RestartInterval is the number of MCUs between two restart markers, or 0.
	RestartInterval int
	// RestartRows is the number of MCU rows between two restart markers. If it is not 0, it replaces RestartInterval.
	RestartRows int
	// Density is the pixel density for the JFIF marker. The default is an aspect ratio of 1:1.
	Density Density
	// ForceJFIF writes a JFIF marker also for color spaces that JFIF does not permit.
	ForceJFIF bool
}

// scanParams describes one scan of a file.
type scanParams struct {
	comps          []int
	ss, se, ah, al int
}

// Encoder writes one JPEG picture. Call NewEncoder, WriteMarker for the optional markers, WriteRows and Close in this
// sequence.
type Encoder struct {
	geometry
	opts     EncodeOptions
	w        io.Writer
	bw       bitWriter
	comps    []component
	quant    [numTables]*QuantTable
	tables   encoderTables
	script   []scanParams
	scan     scan
	entropy  scanEncoder
	optimize bool // each scan needs a pass that counts the symbols
	buffered bool // the scans start after the last row
	started  bool // the first row is in the encoder
	closed   bool
	interval int             // restart interval of the last DRI marker
	rows8    rowSink[uint8]  // stages for 8 or fewer bits
	rows16   rowSink[uint16] // stages for more than 8 bits
	nextRow  int
	err      error
}

// rowSink gets the rows of a picture. The type parameter is the sample type.
type rowSink[S sample] interface {
	// addRow gives the next row to the encoder.
	addRow(src []S) error
	// finish writes the remaining data after the last row.
	finish() error
}

// NewEncoder makes an encoder and writes the first markers.
//
// Parameters: w gets the file; opts describes the picture and controls the encoder.
func NewEncoder(w io.Writer, opts EncodeOptions) (*Encoder, error) {
	e := &Encoder{opts: opts, w: w}
	if err := e.setup(); err != nil {
		return nil, err
	}
	e.writeFileHeader()
	return e, nil
}

// setup examines the options and prepares all stages.
func (e *Encoder) setup() error {
	o := &e.opts
	if o.Precision == 0 {
		o.Precision = 8
	}
	switch {
	case o.Width < 1 || o.Height < 1 || o.Width > maxDimension || o.Height > maxDimension:
		return usageErrorf("incorrect picture size %dx%d", o.Width, o.Height)
	case o.Components < 1 || o.Components > maxCompsInScan && !o.Progressive || o.Components > maxComponents:
		return usageErrorf("incorrect number of components %d", o.Components)
	case o.InputColor > ColorYCCK || o.ColorSpace > ColorYCCK || o.DCT > DCTFloat:
		return UsageError("incorrect encode option")
	case o.InputColor != ColorUnknown && o.InputColor.components() != o.Components:
		return usageErrorf("the color space %v does not have %d components", o.InputColor, o.Components)
	case o.Quality < 0 || o.Quality > 100 || o.ChromaQuality < 0 || o.ChromaQuality > 100:
		return UsageError("the quality must be from 1 to 100")
	case o.RestartInterval < 0 || o.RestartInterval > 0xFFFF || o.RestartRows < 0:
		return UsageError("incorrect restart interval")
	}
	e.width, e.height, e.unit = o.Width, o.Height, dctSize
	if l := o.Lossless; l != nil {
		e.unit = 1
		if o.Progressive || o.Arithmetic || o.Precision < 2 || o.Precision > maxSupportedBits ||
			l.Predictor < 1 || l.Predictor > 7 || l.PointTransform < 0 || l.PointTransform >= o.Precision {
			return UsageError("incorrect options for a lossless picture")
		}
	} else if o.Precision != 8 && o.Precision != 12 {
		return usageErrorf("a precision of %d bits is only possible for lossless pictures", o.Precision)
	}
	if err := e.setupComponents(); err != nil {
		return err
	}
	if err := e.setupQuantTables(); err != nil {
		return err
	}
	e.setupScript()
	e.scan.precision, e.scan.progress = o.Precision, o.Progressive
	// The standard Huffman tables are only for sequential pictures with 8 bits.
	e.optimize = !o.Arithmetic && (o.Optimize || o.Progressive || o.Precision > 8 || o.Lossless != nil)
	e.buffered = e.optimize || len(e.script) > 1
	e.tables.huffman = [2][numTables]*HuffmanTable{{&stdDCLuma, &stdDCChroma}, {&stdACLuma, &stdACChroma}}
	huffman := huffOutput{w: &e.bw, tables: &e.tables, scan: &e.scan}
	switch {
	case o.Arithmetic:
		e.entropy = &arithEncoder{w: &e.bw, scan: &e.scan}
	case o.Progressive:
		e.entropy = &progressiveEncoder{huffOutput: huffman}
	default:
		e.entropy = &huffmanEncoder{huffOutput: huffman}
	}
	if o.Precision <= 8 {
		sink, err := newRowSink[uint8](e)
		e.rows8 = sink
		return err
	}
	sink, err := newRowSink[uint16](e)
	e.rows16 = sink
	return err
}

// newRowSink makes the stages for the rows.
//
// Parameters: e is the encoder.
func newRowSink[S sample](e *Encoder) (rowSink[S], error) {
	if e.opts.Lossless != nil {
		return newLosslessEncoder[S](e)
	}
	return newBlockSink[S](e)
}

// setupComponents selects the components of the file for the color space.
func (e *Encoder) setupComponents() error {
	o := &e.opts
	if o.ColorSpace == ColorUnknown {
		o.ColorSpace = o.InputColor
		if o.InputColor == ColorRGB && o.Lossless == nil {
			o.ColorSpace = ColorYCbCr
		}
	}
	if o.Lossless != nil && o.ColorSpace != o.InputColor {
		return UsageError("a lossless picture permits no color conversion")
	}
	n := o.ColorSpace.components()
	if n == 0 {
		n = o.Components
	}
	e.comps = make([]component, n)
	for i := range e.comps {
		c := &e.comps[i]
		c.index = i
		c.ID, c.H, c.V = uint8(i), 1, 1
	}
	// Each entry has the identifier, the sampling factor and the number of the tables.
	set := func(params ...[3]int) {
		for i, p := range params {
			c := &e.comps[i]
			c.ID, c.H, c.V = uint8(p[0]), p[1], p[1]
			c.QuantTable, c.dcTable, c.acTable = p[2], p[2], p[2]
		}
	}
	switch o.ColorSpace {
	case ColorGray:
		set([3]int{1, 1, 0})
	case ColorRGB:
		set([3]int{'R', 1, 0}, [3]int{'G', 1, 0}, [3]int{'B', 1, 0})
	case ColorYCbCr:
		set([3]int{1, 2, 0}, [3]int{2, 1, 1}, [3]int{3, 1, 1})
	case ColorCMYK:
		set([3]int{'C', 1, 0}, [3]int{'M', 1, 0}, [3]int{'Y', 1, 0}, [3]int{'K', 1, 0})
	case ColorYCCK:
		set([3]int{1, 2, 0}, [3]int{2, 1, 1}, [3]int{3, 1, 1}, [3]int{4, 2, 0})
	}
	if len(o.Sampling) > n {
		return UsageError("too many sampling factors")
	}
	for i, s := range o.Sampling {
		e.comps[i].H, e.comps[i].V = s[0], s[1]
	}
	if len(o.TableNumbers) > n {
		return UsageError("too many table numbers")
	}
	for i, t := range o.TableNumbers {
		if t < 0 || t >= numTables {
			return usageErrorf("incorrect quantization table number %d", t)
		}
		e.comps[i].QuantTable = t
	}
	if o.Lossless != nil {
		for i := range e.comps {
			e.comps[i].H, e.comps[i].V = 1, 1
		}
	}
	if err := e.measure(e.comps); err != nil {
		return UsageError("incorrect sampling factors")
	}
	return nil
}

// setupQuantTables calculates the quantization tables.
func (e *Encoder) setupQuantTables() error {
	o := &e.opts
	if o.Lossless != nil {
		return nil
	}
	if o.Quality == 0 {
		o.Quality = 75
	}
	if o.ChromaQuality == 0 {
		o.ChromaQuality = o.Quality
	}
	e.quant[0] = ScaledQuantTable((*QuantTable)(&stdLumaQuant), o.Quality, o.WideQuantTables)
	e.quant[1] = ScaledQuantTable((*QuantTable)(&stdChromaQuant), o.ChromaQuality, o.WideQuantTables)
	for i, t := range o.QuantTables {
		if t == nil {
			continue
		}
		e.quant[i] = t
		for _, q := range t {
			if q == 0 {
				return UsageError("a quantization table contains a zero")
			}
		}
	}
	for _, c := range e.comps {
		if e.quant[c.QuantTable] == nil {
			return usageErrorf("the quantization table %d is missing", c.QuantTable)
		}
	}
	return nil
}

// ScaledQuantTable changes a quantization table for a quality. A quality of 50 gives the same table.
//
// Parameters: base is the table; quality is a number from 1 to 100; wide permits values larger than 255.
func ScaledQuantTable(base *QuantTable, quality int, wide bool) *QuantTable {
	quality = min(max(quality, 1), 100)
	scale := 200 - 2*quality
	if quality < 50 {
		scale = 5000 / quality
	}
	limit := 255
	if wide {
		limit = 32767
	}
	t := new(QuantTable)
	for i, q := range base {
		t[i] = uint16(min(max((int(q)*scale+50)/100, 1), limit))
	}
	return t
}

// StandardQuantTables returns the tables for a quality of 50: one for the luminance and one for the colors.
func StandardQuantTables() [2]QuantTable { return [2]QuantTable{stdLumaQuant, stdChromaQuant} }

// setupScript selects the scans of the file.
func (e *Encoder) setupScript() {
	all := make([]int, len(e.comps))
	for i := range all {
		all[i] = i
	}
	if l := e.opts.Lossless; l != nil {
		e.script = []scanParams{{all, l.Predictor, 0, 0, l.PointTransform}}
		return
	}
	if !e.opts.Progressive {
		e.script = []scanParams{{all, 0, blockSize - 1, 0, 0}}
		return
	}
	dc := func(ah, al int) {
		if len(all) <= maxCompsInScan {
			e.script = append(e.script, scanParams{all, 0, 0, ah, al})
			return
		}
		for i := range all {
			e.script = append(e.script, scanParams{all[i : i+1], 0, 0, ah, al})
		}
	}
	// ac adds one scan for each component of the list.
	ac := func(comps []int, ss, se, ah, al int) {
		for _, c := range comps {
			e.script = append(e.script, scanParams{all[c : c+1], ss, se, ah, al})
		}
	}
	dc(0, 1)
	if e.opts.ColorSpace == ColorYCbCr {
		// The luminance is more important, thus its scans have more steps. Cr comes before Cb.
		ac([]int{0}, 1, 5, 0, 2)
		ac([]int{2, 1}, 1, 63, 0, 1)
		ac([]int{0}, 6, 63, 0, 2)
		ac([]int{0}, 1, 63, 2, 1)
		dc(1, 0)
		ac([]int{2, 1, 0}, 1, 63, 1, 0)
		return
	}
	ac(all, 1, 5, 0, 2)
	ac(all, 6, 63, 0, 2)
	ac(all, 1, 63, 2, 1)
	dc(1, 0)
	ac(all, 1, 63, 1, 0)
}

// WriteMarker writes an application marker or a comment. It must come before the first row.
//
// Parameters: code is the code of the marker, 0xE0 to 0xEF or 0xFE; data holds a maximum of 65533 bytes.
func (e *Encoder) WriteMarker(code uint8, data []byte) error {
	switch {
	case e.err != nil:
		return e.err
	case e.started || e.closed:
		return UsageError("write the markers before the first row")
	case code != markerCOM && (code < markerAPP0 || code > markerAPP15):
		return usageErrorf("0x%02x is not an application marker", code)
	case len(data) > 0xFFFF-2:
		return UsageError("the data is too long for a marker")
	}
	e.bw.segment(int(code), len(data))
	e.bw.out = append(e.bw.out, data...)
	return nil
}

// WriteRows encodes the next rows of a picture with 8 or fewer bits for each sample.
//
// Parameters: src holds the samples; stride is the distance between the starts of two rows; rows is the number of rows.
func (e *Encoder) WriteRows(src []byte, stride, rows int) error {
	return writeRows(e, src, stride, rows, e.rows8)
}

// WriteRows16 encodes the next rows of a picture with more than 8 bits for each sample.
//
// Parameters: src holds the samples; stride is the distance between the starts of two rows in samples; rows is the
// number of rows.
func (e *Encoder) WriteRows16(src []uint16, stride, rows int) error {
	return writeRows(e, src, stride, rows, e.rows16)
}

// writeRows does the work of WriteRows and WriteRows16.
//
// Parameters: e is the encoder; src, stride and rows are the same as for WriteRows; sink gets the rows, and is nil if
// the type of the samples is incorrect.
func writeRows[S sample](e *Encoder, src []S, stride, rows int, sink rowSink[S]) error {
	if e.err != nil {
		return e.err
	}
	width := e.width * e.opts.Components
	switch {
	case sink == nil:
		return usageErrorf("incorrect sample type for a precision of %d bits", e.opts.Precision)
	case e.closed || rows < 0 || rows > e.height-e.nextRow:
		return UsageError("too many rows")
	case rows == 0:
		return nil
	case stride < width || len(src) < (rows-1)*stride+width:
		return UsageError("the source for the rows is too small")
	}
	if !e.started {
		e.started = true
		if !e.buffered {
			if e.err = e.beginScan(0); e.err != nil {
				return e.err
			}
			e.entropy.start(false)
		}
	}
	for i := range rows {
		if e.err = sink.addRow(src[i*stride:][:width]); e.err != nil {
			return e.err
		}
		e.nextRow++
	}
	return nil
}

// flush gives the finished bytes to the writer.
//
// Parameters: limit is the number of bytes that can stay in memory.
func (e *Encoder) flush(limit int) error {
	if len(e.bw.out) <= limit {
		return nil
	}
	_, err := e.w.Write(e.bw.out)
	e.bw.out = e.bw.out[:0]
	return err
}

// Close writes the remaining data of the picture. It does not close the writer.
func (e *Encoder) Close() error {
	if e.err != nil || e.closed {
		return e.err
	}
	if e.nextRow < e.height {
		return usageErrorf("the picture has %d rows, but only %d were written", e.height, e.nextRow)
	}
	if e.rows8 != nil {
		e.err = e.rows8.finish()
	} else {
		e.err = e.rows16.finish()
	}
	if e.err == nil {
		e.bw.marker(markerEOI)
		e.err = e.flush(0)
	}
	e.closed = true
	return e.err
}

// beginScan sets the parameters of a scan and writes the frame header before the first one.
//
// Parameters: n is the number of the scan.
func (e *Encoder) beginScan(n int) error {
	p, s := &e.script[n], &e.scan
	s.comps = s.comps[:0]
	for _, i := range p.comps {
		s.comps = append(s.comps, &e.comps[i])
	}
	s.ss, s.se, s.ah, s.al = p.ss, p.se, p.ah, p.al
	if err := e.layout(s); err != nil {
		return err
	}
	s.restart = e.opts.RestartInterval
	if e.opts.RestartRows > 0 {
		s.restart = min(e.opts.RestartRows*s.mcusPerRow, 0xFFFF)
	}
	if !e.optimize {
		e.writeScanHeaders(n)
	}
	return nil
}

// writeScanHeaders writes the markers before the data of a scan.
//
// Parameters: n is the number of the scan.
func (e *Encoder) writeScanHeaders(n int) {
	if n == 0 {
		e.writeFrameHeader()
	}
	e.writeScanHeader()
}

// encodeRow encodes one iMCU row of the current scan from the coefficients.
//
// Parameters: row is the number of the iMCU row.
func (e *Encoder) encodeRow(row int) error {
	s := &e.scan
	var blocks [maxBlocksInMCU]*block
	for y := range e.mcuRows(s, row) {
		for x := range s.mcusPerRow {
			if err := e.entropy.encodeMCU(s.mcu(&blocks, row, y, x)); err != nil {
				return err
			}
		}
	}
	return e.flush(1 << 16)
}

// encodeScans encodes all scans from the stored coefficients.
func (e *Encoder) encodeScans() error {
	for n := range e.script {
		if err := e.beginScan(n); err != nil {
			return err
		}
		if e.optimize {
			// A scan with more bits of DC coefficients has no symbols to count.
			if !e.scan.progress || e.scan.ss != 0 || e.scan.ah == 0 {
				if err := e.encodeScan(true); err != nil {
					return err
				}
			}
			e.writeScanHeaders(n)
		}
		if err := e.encodeScan(false); err != nil {
			return err
		}
	}
	return nil
}

// encodeScan encodes the current scan from the stored coefficients.
//
// Parameters: gather selects a pass that only counts the symbols.
func (e *Encoder) encodeScan(gather bool) error {
	e.entropy.start(gather)
	for row := range e.imcuRows {
		if err := e.encodeRow(row); err != nil {
			return err
		}
	}
	e.entropy.finish()
	return nil
}
