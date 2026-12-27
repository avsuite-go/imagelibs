// Ported to Go from libjpeg-turbo 3.2.2: src/jdcoefct.c, src/jdmainct.c, src/jdpostct.c
//
// Copyright (C) 1994-1997, Thomas G. Lane.
// Copyright 2009 Pierre Ossman <ossman@cendio.se> for Cendio AB
// Copyright (C) 2010, 2015-2016, 2019-2020, 2022-2026, D. R. Commander.
// Copyright (C) 2015, 2020, Google, Inc.
// Copyright (C) 1994-1996, Thomas G. Lane.
// Copyright (C) 2010, 2016, 2022, 2024, 2026, D. R. Commander.
// Copyright (C) 2022-2024, 2026, D. R. Commander.
// Go port: Copyright (C) 2026, the imagelibs authors. This file is an altered version of the originals.
// For conditions of distribution and use, see the LICENSE file.

package jpeg

// plane holds the samples of one component. It has all rows of the picture or only the last ones.
type plane[S sample] struct {
	data   []S
	stride int
	rows   int // number of rows in data, a multiple of the rows of an iMCU
	height int // number of rows of the component
}

// newPlane makes a plane.
//
// Parameters: stride is the number of samples in a row; rows is the number of rows in memory; height is the number of
// rows of the component.
func newPlane[S sample](stride, rows, height int) plane[S] {
	return plane[S]{data: make([]S, stride*rows), stride: stride, rows: rows, height: height}
}

// row returns a row. The first and the last row also stand for the rows outside the picture.
//
// Parameters: y is the number of the row.
func (p *plane[S]) row(y int) []S {
	y = min(max(y, 0), p.height-1) % p.rows
	return p.data[y*p.stride:][:p.stride:p.stride]
}

// at returns the data of a plane from a position. The position must be in the rows that are in memory.
//
// Parameters: x and y give the position.
func (p *plane[S]) at(x, y int) []S { return p.data[y%p.rows*p.stride+x:] }

// rowDecoder decodes the samples of one row of interleaved MCUs (iMCU row) into the planes.
type rowDecoder interface {
	decodeRow(row int) error
}

// pipeline contains the stages of the decoder from the coefficients to the pixels.
type pipeline[S sample] struct {
	d       *Decoder
	planes  []plane[S]
	source  rowDecoder
	ready   int  // number of iMCU rows that are in the planes
	context bool // the upsampling needs rows of the adjacent iMCU rows
	up      []upsampler[S]
	upRows  [][]S // rows of all components after upsampling
	convert colorConverter[S]
	palette quantizer[S] // nil if the output has no palette
	pixels  []S          // one row before the color quantization
	indexed []S          // all rows with a two-pass quantizer
}

// newPipeline makes the stages for one picture.
//
// Parameters: d is the decoder.
func newPipeline[S sample](d *Decoder) (*pipeline[S], error) {
	h, comps := &d.reader.header, d.reader.comps
	p := &pipeline[S]{d: d}
	if h.Lossless && h.ColorSpace != d.opts.ColorSpace {
		return nil, UsageError("a lossless picture permits no color conversion")
	}
	var err error
	if p.convert, err = newColorConverter[S](h.ColorSpace, &d.output, comps); err != nil {
		return nil, err
	}
	p.up = make([]upsampler[S], len(comps))
	p.upRows = make([][]S, len(comps))
	p.planes = make([]plane[S], len(comps))
	for i := range comps {
		c := &comps[i]
		if !c.needed {
			continue
		}
		up, context, err := newUpsampler(d, c, &p.planes[i])
		if err != nil {
			return nil, err
		}
		p.up[i] = up
		p.context = p.context || context
	}
	for i := range comps {
		c := &comps[i]
		stride := roundUp(c.blocksW, c.H) * c.idctSize
		rows := c.V * c.idctSize
		if h.Lossless && d.multiScan {
			rows *= d.imcuRows // the scans supply the components one after the other
		} else if p.context {
			rows *= 3
		}
		if c.needed || h.Lossless {
			p.planes[i] = newPlane[S](stride, rows, c.height)
		}
	}
	if o := d.opts.Palette; o != nil {
		if h.Lossless {
			return nil, UsageError("a lossless picture permits no color palette")
		}
		if p.palette, err = newQuantizer[S](o, &d.output); err != nil {
			return nil, err
		}
		p.pixels = make([]S, d.output.Width*d.output.Components)
		d.output.Components = 1
	}
	if h.Lossless {
		l := newLosslessDecoder(d, p.planes)
		d.starter, p.source = l, l
	}
	return p, nil
}

// prepare implements rowSource.
func (p *pipeline[S]) prepare() error {
	d := p.d
	if !d.reader.header.Lossless {
		stage := newBlockStage(d, p.planes)
		if d.multiScan {
			if err := d.decodeCoefficients(); err != nil {
				return err
			}
			p.source = newStoredBlocks(stage)
		} else {
			p.source = &directBlocks[S]{blockStage: stage}
		}
		stage.makeTransforms()
	} else if d.multiScan {
		if err := p.decodeLosslessScans(); err != nil {
			return err
		}
	}
	if two, ok := p.palette.(twoPassQuantizer[S]); ok {
		return p.quantizeAll(two)
	}
	if p.palette != nil {
		d.output.Palette = p.palette.colors()
	}
	return nil
}

// decodeLosslessScans decodes all scans of a lossless picture into the planes.
func (p *pipeline[S]) decodeLosslessScans() error {
	for more := true; more; {
		for row := range p.d.imcuRows {
			if err := p.source.decodeRow(row); err != nil {
				return err
			}
		}
		var err error
		if more, err = p.d.nextScan(); err != nil {
			return err
		}
	}
	p.ready = p.d.imcuRows
	return nil
}

// quantizeAll decodes the picture, selects the palette and stores the color numbers of all pixels.
//
// Parameters: q is the quantizer.
func (p *pipeline[S]) quantizeAll(q twoPassQuantizer[S]) error {
	o := &p.d.output
	stride := len(p.pixels)
	all := make([]S, stride*o.Height)
	for y := range o.Height {
		row := all[y*stride:][:stride]
		if err := p.pixelRow(row, y); err != nil {
			return err
		}
		q.count(row)
	}
	q.selectColors()
	o.Palette = q.colors()
	p.indexed = make([]S, o.Width*o.Height)
	for y := range o.Height {
		q.quantize(p.indexed[y*o.Width:][:o.Width], all[y*stride:][:stride])
	}
	return nil
}

// row implements rowSource.
func (p *pipeline[S]) row(dst []S, y int) error {
	switch {
	case p.indexed != nil:
		copy(dst, p.indexed[y*len(dst):])
	case p.palette != nil:
		if err := p.pixelRow(p.pixels, y); err != nil {
			return err
		}
		p.palette.quantize(dst, p.pixels)
	default:
		return p.pixelRow(dst, y)
	}
	return nil
}

// pixelRow calculates one row of pixels.
//
// Parameters: dst gets the pixels; y is the number of the row. The rows must be in sequence.
func (p *pipeline[S]) pixelRow(dst []S, y int) error {
	d := p.d
	need := y/(d.maxV*d.minIDCT) + 1
	if p.context {
		need++
	}
	for need = min(need, d.imcuRows); p.ready < need; p.ready++ {
		if err := p.source.decodeRow(p.ready); err != nil {
			return err
		}
	}
	for i, up := range p.up {
		if up != nil {
			p.upRows[i] = up.row(y)
		}
	}
	p.convert.convert(dst, p.upRows)
	return nil
}

// blockStage is the common part of the sources that transform blocks to samples.
type blockStage[S sample] struct {
	d      *Decoder
	planes []plane[S]
	idct   []inverseDCT[S]
}

// newBlockStage makes a blockStage. makeTransforms must follow when the quantization tables are known.
//
// Parameters: d is the decoder; planes get the samples.
func newBlockStage[S sample](d *Decoder, planes []plane[S]) *blockStage[S] {
	return &blockStage[S]{d: d, planes: planes, idct: make([]inverseDCT[S], len(planes))}
}

// makeTransforms makes the inverse transform of each component.
func (b *blockStage[S]) makeTransforms() {
	for i := range b.d.reader.comps {
		c := &b.d.reader.comps[i]
		b.idct[i] = newInverseDCT[S](c.idctSize, b.d.opts.DCT, c.quant, b.d.reader.header.Precision)
	}
}

// directBlocks decodes a picture with only one scan. It transforms each MCU immediately.
type directBlocks[S sample] struct {
	*blockStage[S]
	coefs [maxBlocksInMCU]block
}

// decodeRow implements rowDecoder.
func (b *directBlocks[S]) decodeRow(row int) error {
	d, s := b.d, &b.d.reader.scan
	last := row == d.imcuRows-1
	var blocks [maxBlocksInMCU]*block
	for i := range blocks {
		blocks[i] = &b.coefs[i]
	}
	for yOffset := range d.mcuRows(s, row) {
		for mcu := range s.mcusPerRow {
			clear(b.coefs[:s.blocks])
			if !d.reader.insufficient {
				d.lastGood = row
			}
			if err := d.entropy.decodeMCU(blocks[:s.blocks]); err != nil {
				return err
			}
			first := 0 // first block of the component
			for _, c := range s.comps {
				if c.needed {
					b.transformMCU(c, b.coefs[first:], row, yOffset, mcu, last)
				}
				first += c.mcuW * c.mcuH
			}
		}
	}
	return nil
}

// transformMCU transforms the blocks of one component of an MCU. It ignores the blocks outside the picture.
//
// Parameters: c is the component; blocks are its blocks; row is the iMCU row; yOffset is the MCU row in the iMCU row;
// mcu is the number of the MCU in its row; last tells that this is the last iMCU row.
func (b *directBlocks[S]) transformMCU(c *component, blocks []block, row, yOffset, mcu int, last bool) {
	p, t := &b.planes[c.index], b.idct[c.index]
	cols := c.mcuW
	if mcu == b.d.reader.scan.mcusPerRow-1 {
		cols = c.lastColWidth
	}
	for y := range c.mcuH {
		if last && yOffset+y >= c.lastHeight {
			break
		}
		dst := p.at(mcu*c.mcuW*c.idctSize, (row*c.V+yOffset+y)*c.idctSize)
		for x := range cols {
			t.transform(&blocks[y*c.mcuW+x], dst[x*c.idctSize:], p.stride)
		}
	}
}

// decodeCoefficients decodes all scans and stores the coefficients.
func (d *Decoder) decodeCoefficients() error {
	for i := range d.reader.comps {
		d.reader.comps[i].allocate(d.imcuRows)
	}
	for more := true; more; {
		for row := range d.imcuRows {
			if err := d.decodeScanRow(row); err != nil {
				return err
			}
		}
		var err error
		if more, err = d.nextScan(); err != nil {
			return err
		}
	}
	return nil
}

// decodeScanRow decodes one iMCU row of the current scan into the stored coefficients.
//
// Parameters: row is the number of the iMCU row.
func (d *Decoder) decodeScanRow(row int) error {
	s := &d.reader.scan
	var blocks [maxBlocksInMCU]*block
	for y := range d.mcuRows(s, row) {
		for x := range s.mcusPerRow {
			if !d.reader.insufficient {
				d.lastGood = row
			}
			if err := d.entropy.decodeMCU(s.mcu(&blocks, row, y, x)); err != nil {
				return err
			}
		}
	}
	return nil
}

// storedBlocks transforms the coefficients of a picture with more than one scan.
type storedBlocks[S sample] struct {
	*blockStage[S]
	smoother *smoother // nil if the coefficients are complete
}

// newStoredBlocks makes a storedBlocks.
//
// Parameters: stage is the common part.
func newStoredBlocks[S sample](stage *blockStage[S]) *storedBlocks[S] {
	b := &storedBlocks[S]{blockStage: stage}
	if d := stage.d; d.reader.header.Progressive && !d.opts.NoBlockSmoothing {
		b.smoother = newSmoother(d)
	}
	return b
}

// decodeRow implements rowDecoder.
func (b *storedBlocks[S]) decodeRow(row int) error {
	for i := range b.d.reader.comps {
		c := &b.d.reader.comps[i]
		if !c.needed {
			continue
		}
		p, t := &b.planes[i], b.idct[i]
		rows := b.d.blockRows(c, row)
		for y := range rows {
			dst := p.at(0, (row*c.V+y)*c.idctSize)
			if b.smoother != nil {
				b.smoother.start(c, row, y, rows)
			}
			line := c.line(0, row*c.V+y)[:c.blocksW]
			for x := range line {
				coef := &line[x]
				if b.smoother != nil {
					coef = b.smoother.block(x)
				}
				t.transform(coef, dst[x*c.idctSize:], p.stride)
			}
		}
	}
	return nil
}
