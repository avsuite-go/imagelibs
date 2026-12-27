// Ported to Go from libjpeg-turbo 3.2.2: src/jcprepct.c, src/jcsample.c, src/jccolor.c, src/jccoefct.c
//
// Copyright (C) 1994-1996, Thomas G. Lane.
// Copyright (C) 1999, Ken Murchison.
// Copyright (C) 2022, 2024-2026, D. R. Commander.
// Copyright (C) 1991-1996, Thomas G. Lane.
// Copyright 2009 Pierre Ossman <ossman@cendio.se> for Cendio AB
// Copyright (C) 2015, 2019, 2022, 2024-2026, D. R. Commander.
// Copyright (C) 2009-2012, 2015, 2022, 2024-2025, D. R. Commander.
// Copyright (C) 1994-1997, Thomas G. Lane.
// Copyright (C) 2022, 2024-2025, D. R. Commander.
// Go port: Copyright (C) 2026, the imagelibs authors. This file is an altered version of the originals.
// For conditions of distribution and use, see the LICENSE file.

package jpeg

// blockSink changes rows of pixels to coefficients: color conversion, reduction of the resolution, and forward
// transform. It implements rowSink.
type blockSink[S sample] struct {
	e       *Encoder
	convert colorSplitter[S]
	full    []plane[S]       // the components with the full resolution, for one iMCU row
	reduced []plane[S]       // the components with their own resolution, for one iMCU row
	dst     [][]S            // rows of full for the color conversion
	reduce  []downsampler[S] // nil for a component with the full resolution
	fdct    []forwardDCT[S]
	row     int // number of rows in full
	imcu    int // number of finished iMCU rows
}

// newBlockSink makes a blockSink.
//
// Parameters: e is the encoder.
func newBlockSink[S sample](e *Encoder) (rowSink[S], error) {
	n := len(e.comps)
	b := &blockSink[S]{
		e: e, full: make([]plane[S], n), reduced: make([]plane[S], n), dst: make([][]S, n),
		reduce: make([]downsampler[S], n), fdct: make([]forwardDCT[S], n),
	}
	var err error
	if b.convert, err = newColorSplitter[S](&e.opts); err != nil {
		return nil, err
	}
	imcuRows := 1
	if e.buffered {
		imcuRows = e.imcuRows
	}
	width := roundUp(e.width, e.maxH*dctSize)
	for i := range e.comps {
		c := &e.comps[i]
		if e.maxH%c.H != 0 || e.maxV%c.V != 0 {
			return nil, UsageError("fractional sampling factors are not supported")
		}
		c.allocate(imcuRows)
		b.full[i] = newPlane[S](width, e.maxV*dctSize, e.maxV*dctSize)
		b.reduced[i] = b.full[i]
		if h, v := e.maxH/c.H, e.maxV/c.V; h != 1 || v != 1 {
			b.reduce[i] = newDownsampler[S](h, v)
			b.reduced[i] = newPlane[S](width/h, c.V*dctSize, c.V*dctSize)
		}
		b.fdct[i] = newForwardDCT[S](e.opts.DCT, e.quant[c.QuantTable], e.opts.Precision)
	}
	return b, nil
}

// addRow implements rowSink.
func (b *blockSink[S]) addRow(src []S) error {
	e := b.e
	for i := range b.dst {
		b.dst[i] = b.full[i].row(b.row)[:e.width]
	}
	b.convert.split(b.dst, src)
	for i := range b.full {
		row := b.full[i].row(b.row)
		last := row[e.width-1]
		for x := e.width; x < len(row); x++ {
			row[x] = last
		}
	}
	b.row++
	if b.row < e.maxV*dctSize && e.nextRow < e.height-1 {
		return nil
	}
	return b.finishRow()
}

// repeatLast copies the last row of a plane into the rows below it.
//
// Parameters: rows is the number of rows with data; until is the number of rows that must have data.
func (p *plane[S]) repeatLast(rows, until int) {
	for y := rows; y < until; y++ {
		copy(p.row(y), p.row(rows-1))
	}
}

// finishRow calculates the coefficients of an iMCU row.
func (b *blockSink[S]) finishRow() error {
	e := b.e
	groups := ceilDiv(b.row, e.maxV) // number of rows of the smallest component
	for i := range e.comps {
		c := &e.comps[i]
		b.full[i].repeatLast(b.row, groups*e.maxV)
		if b.reduce[i] != nil {
			v := e.maxV / c.V
			for y := range groups * c.V {
				rows := b.full[i].data[y*v*b.full[i].stride:]
				b.reduce[i].reduce(b.reduced[i].row(y), rows, b.full[i].stride)
			}
		}
		b.reduced[i].repeatLast(groups*c.V, c.V*dctSize)
		b.transform(c)
	}
	if !e.buffered {
		if err := e.encodeRow(b.imcu); err != nil {
			return err
		}
	}
	b.row = 0
	b.imcu++
	return nil
}

// transform calculates the blocks of a component in the current iMCU row. The blocks outside the picture complete the
// last MCUs. They get the DC coefficient of the block before them, because this needs the fewest bits.
//
// Parameters: c is the component.
func (b *blockSink[S]) transform(c *component) {
	p, t := &b.reduced[c.index], b.fdct[c.index]
	rows := b.e.blockRows(c, b.imcu)
	for y := range c.V {
		line := c.line(0, b.imcu*c.V+y)[:c.coefW]
		if y >= rows {
			above := c.line(0, b.imcu*c.V+y-1)[:c.coefW]
			for x := range line {
				line[x] = block{above[x-x%c.H+c.H-1][0]} // the last block of the MCU above
			}
			continue
		}
		for x := range c.blocksW {
			t.transform(&line[x], p.at(x*dctSize, y*dctSize), p.stride)
		}
		for x := c.blocksW; x < c.coefW; x++ {
			line[x] = block{line[x-1][0]}
		}
	}
}

// finish implements rowSink.
func (b *blockSink[S]) finish() error {
	if b.e.buffered {
		return b.e.encodeScans()
	}
	b.e.entropy.finish()
	return nil
}

// downsampler reduces the resolution of a component.
type downsampler[S sample] interface {
	// reduce calculates one row.
	//
	// Parameters: dst gets the samples; src starts with the first of the input rows; stride is the distance between
	// two input rows.
	reduce(dst, src []S, stride int)
}

// newDownsampler selects a downsampler.
//
// Parameters: h and v are the numbers of input samples in each direction for one output sample.
func newDownsampler[S sample](h, v int) downsampler[S] {
	switch {
	case h == 2 && v == 1:
		return halfWidth[S]{}
	case h == 2 && v == 2:
		return halfSize[S]{}
	}
	return areaAverage[S]{h, v}
}

// halfWidth calculates the mean of two samples. The rounding changes from sample to sample, which prevents a systematic
// error.
type halfWidth[S sample] struct{}

// reduce implements downsampler.
func (halfWidth[S]) reduce(dst, src []S, _ int) {
	src = src[:2*len(dst)]
	for x := range dst {
		dst[x] = S((int(src[2*x]) + int(src[2*x+1]) + x&1) >> 1)
	}
}

// halfSize calculates the mean of 2x2 samples with changing rounding.
type halfSize[S sample] struct{}

// reduce implements downsampler.
func (halfSize[S]) reduce(dst, src []S, stride int) {
	below := src[stride:][:2*len(dst)]
	src = src[:2*len(dst)]
	for x := range dst {
		dst[x] = S((int(src[2*x]) + int(src[2*x+1]) + int(below[2*x]) + int(below[2*x+1]) + 1 + x&1) >> 2)
	}
}

// areaAverage calculates the mean of any number of samples.
type areaAverage[S sample] struct{ h, v int }

// reduce implements downsampler.
func (a areaAverage[S]) reduce(dst, src []S, stride int) {
	n := a.h * a.v
	for x := range dst {
		sum := n / 2
		for y := range a.v {
			for _, s := range src[y*stride+x*a.h:][:a.h] {
				sum += int(s)
			}
		}
		dst[x] = S(sum / n)
	}
}

// colorSplitter changes pixels to separate rows of components.
type colorSplitter[S sample] interface {
	// split converts one row.
	//
	// Parameters: dst gets the rows of the components; src holds the pixels.
	split(dst [][]S, src []S)
}

// newColorSplitter selects the conversion.
//
// Parameters: o are the options with the two color spaces.
func newColorSplitter[S sample](o *EncodeOptions) (colorSplitter[S], error) {
	from, to := o.InputColor, o.ColorSpace
	base := colorBase{max: 1<<o.Precision - 1, center: 1 << (o.Precision - 1)}
	switch {
	case from == to, to == ColorGray && from == ColorYCbCr:
		return separator[S]{o.Components}, nil
	case from == ColorRGB && (to == ColorYCbCr || to == ColorGray):
		return &rgbToYCC[S]{base, 3, 0}, nil
	case from == ColorCMYK && to == ColorYCCK:
		return &rgbToYCC[S]{base, 4, base.max}, nil
	}
	return nil, usageErrorf("no conversion from %v to %v", from, to)
}

// separator copies the components without a conversion. If there are fewer output rows, it uses the first components.
type separator[S sample] struct{ step int }

// split implements colorSplitter.
func (s separator[S]) split(dst [][]S, src []S) {
	for i, row := range dst {
		if s.step == 1 {
			copy(row, src)
			continue
		}
		for x := range row {
			row[x] = src[x*s.step+i]
		}
	}
}

// rgbToYCC converts RGB to YCbCr or gray, and CMYK to YCCK.
type rgbToYCC[S sample] struct {
	colorBase
	step   int // number of samples for each pixel
	invert int // the largest sample value for CMYK, which is the inverse of RGB, or 0
}

// The factors of the color differences as multiples of 1/65536.
const (
	rToCb = 11059 // 0.16874
	gToCb = 21709 // 0.33126
	bToCb = 32768 // 0.50000, also from red to Cr
	gToCr = 27439 // 0.41869
	bToCr = 5329  // 0.08131
)

// split implements colorSplitter.
func (c *rgbToYCC[S]) split(dst [][]S, src []S) {
	luma := dst[0]
	if len(dst) == 1 {
		for x := range luma {
			p := src[x*c.step:][:3]
			luma[x] = S((int(p[0])*rToY + int(p[1])*gToY + int(p[2])*bToY + colorHalf) >> colorBits)
		}
		return
	}
	cb, cr := dst[1][:len(luma)], dst[2][:len(luma)]
	// The rounding value is a little less than 0.5, thus the largest result stays in the range.
	offset := c.center<<colorBits + colorHalf - 1
	done := 0
	if c.step == 3 {
		done = rgbRowToYCC(luma, cb, cr, src)
	}
	for x := done; x < len(luma); x++ {
		p := src[x*c.step:][:3]
		r, g, b := int(p[0])^c.invert, int(p[1])^c.invert, int(p[2])^c.invert
		luma[x] = S((r*rToY + g*gToY + b*bToY + colorHalf) >> colorBits)
		cb[x] = S((b*bToCb - r*rToCb - g*gToCb + offset) >> colorBits)
		cr[x] = S((r*bToCb - g*gToCr - b*bToCr + offset) >> colorBits)
	}
	if c.step == 4 {
		black := dst[3]
		for x := range black {
			black[x] = src[x*4+3]
		}
	}
}
