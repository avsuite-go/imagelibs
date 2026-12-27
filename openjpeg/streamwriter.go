// Copyright (c) 2002-2014, Universite catholique de Louvain (UCL), Belgium
// Copyright (c) 2002-2014, Professor Benoit Macq
// Copyright (c) 2001-2003, David Janssens
// Copyright (c) 2002-2003, Yannick Verschueren
// Copyright (c) 2003-2007, Francois-Olivier Devaux
// Copyright (c) 2003-2014, Antonin Descampe
// Copyright (c) 2005, Herve Drolon, FreeImage Team
// Copyright (c) 2008, Jerome Fimes, Communications & Systemes <jerome.fimes@c-s.fr>
// Copyright (c) 2006-2007, Parvatha Elangovan
// Copyright (c) 2010-2011, Kaori Hagihara
// Copyright (c) 2011-2012, Centre National d'Etudes Spatiales (CNES), France
// Copyright (c) 2012, CS Systemes d'Information, France
// Copyright (c) 2017, IntoPIX SA
// Use of this source code is governed by the BSD license in the LICENSE file.
//
// Ported from OpenJPEG 2.5.4: src/lib/openjp2/j2k.c

package openjpeg

import (
	"iter"
	"math"
)

// streamWriter writes the code stream.
type streamWriter struct {
	byteWriter
	plan *encodePlan
}

// encodedTile is the result of a tile.
type encodedTile struct {
	data    []byte
	lengths []int // Length of each tile-part.
}

// writeStream writes the full code stream.
func (w *streamWriter) writeStream() error {
	p := w.plan
	tiles := make([]*tileEncoder, p.tilesX*p.tilesY)
	numParts := 0
	for i := range tiles {
		var err error
		if tiles[i], err = newTileEncoder(p, i); err != nil {
			return err
		}
		numParts += len(tiles[i].parts)
	}
	lengths, err := w.writeMainHeader(tiles[0], numParts)
	if err != nil {
		return err
	}

	// Many tiles are encoded at the same time. If there are only some, the encoder of each
	// tile uses more goroutines.
	outer, inner := p.workers, 1
	if len(tiles) < p.workers {
		outer, inner = 1, p.workers
	}
	space, header := p.tileSpace(tiles), len(w.data)
	results := make([]encodedTile, len(tiles))
	var failure firstError
	parallel(outer, len(tiles), 1, func(items iter.Seq[int]) {
		for i := range items {
			tiles[i].workers = inner
			var err error
			if results[i], err = tiles[i].encode(space, header); err != nil {
				failure.set(i, errorf("tile %d: %w", i, err))
				return
			}
			tiles[i] = nil // The memory is not necessary now.
		}
	})
	if failure.err != nil {
		return failure.err
	}

	total := 2
	for _, r := range results {
		total += len(r.data)
	}
	w.grow(total)
	for i, r := range results {
		w.data = append(w.data, r.data...)
		if p.options.TLM {
			for _, n := range r.lengths {
				lengths = w.setPartLength(lengths, numParts, i, n)
			}
		}
	}
	w.uint(markerEOC, 2)
	return nil
}

// segment writes a marker segment.
//
// Parameters:
//   - marker: the marker.
//   - content: writes the content of the segment.
func (w *byteWriter) segment(marker int, content func()) error {
	start := len(w.data)
	w.uints(2, marker, 0)
	content()
	n := len(w.data) - start - 2
	if n > 0xffff {
		return errorf("the marker segment %#x is too large", marker)
	}
	w.setUint(start+2, n, 2)
	return nil
}

// writeMainHeader writes the main header.
//
// Parameters:
//   - first: the first tile.
//   - numParts: number of the tile-parts in the stream.
//
// The result is the position of the lengths of the tile-parts, if they are necessary.
func (w *streamWriter) writeMainHeader(first *tileEncoder, numParts int) (lengths int, err error) {
	p := w.plan
	// add keeps the first error.
	add := func(marker int, content func()) {
		if e := w.segment(marker, content); err == nil {
			err = e
		}
	}
	w.uint(markerSOC, 2)
	add(markerSIZ, w.writeSize)
	add(markerCOD, func() { w.writeStyle(&p.params) })
	add(markerQCD, func() { w.writeQuant(&p.params.comps[0]) })
	for i := range p.params.comps {
		if c := &p.params.comps[i]; c.steps != p.params.comps[0].steps {
			add(markerQCC, func() {
				w.uint(i, p.componentBytes())
				w.writeQuant(c)
			})
		}
	}
	if p.options.TLM {
		add(markerTLM, func() {
			tileBytes := tileNumberBytes(numParts)
			w.uints(1, 0, 0x40|tileBytes<<4)
			lengths = len(w.data)
			w.data = append(w.data, make([]byte, numParts*(tileBytes+4))...)
		})
	}
	if p.profile == Cinema4K {
		w.writeChanges(first.params, p.componentBytes())
	}
	if !p.options.NoComment {
		add(markerCOM, func() {
			w.uint(1, 2) // The comment is a text.
			text := p.options.Comment
			if text == "" {
				text = defaultComment
			}
			w.data = append(w.data, text...)
		})
	}
	if p.custom != nil {
		w.writeMatrix(add)
	}
	return lengths, err
}

// componentBytes gives the number of bytes for a component number.
func (p *encodePlan) componentBytes() int {
	if len(p.comps) <= 256 {
		return 1
	}
	return 2
}

// writeSize writes the content of the SIZ segment.
func (w *streamWriter) writeSize() {
	p := w.plan
	w.uint(int(p.profile), 2)
	w.uints(4, p.x1, p.y1, p.x0, p.y0, p.tileW, p.tileH, p.tileX0, p.tileY0)
	w.uint(len(p.comps), 2)
	for i := range p.comps {
		w.uints(1, p.comps[i].depth(), p.comps[i].dx, p.comps[i].dy)
	}
}

// depth gives the precision and the sign in one byte.
func (c *componentInfo) depth() int {
	if c.signed {
		return c.precision - 1 | 0x80
	}
	return c.precision - 1
}

// writeStyle writes the content of the COD segment.
//
// Parameters:
//   - t: the parameters.
func (w *byteWriter) writeStyle(t *tileParams) {
	c := &t.comps[0]
	w.uints(1, int(t.style), int(t.order))
	w.uint(t.layers, 2)
	reversible := 0
	if c.reversible {
		reversible = 1
	}
	w.uints(1, t.transform, c.numRes-1, c.blockW-2, c.blockH-2, int(c.blockStyle), reversible)
	if c.precincts {
		for r := range c.numRes {
			w.uint(c.precW[r]|c.precH[r]<<4, 1)
		}
	}
}

// writeQuant writes the quantisation steps.
//
// Parameters:
//   - c: the parameters of the component.
func (w *byteWriter) writeQuant(c *componentParams) {
	w.uint(int(c.quant)|c.guardBits<<5, 1)
	for _, s := range c.steps[:3*c.numRes-2] {
		if c.quant == quantNone {
			w.uint(s.exp<<3, 1)
		} else {
			w.uint(s.exp<<11|s.mant, 2)
		}
	}
}

// writeChanges writes the POC segment.
//
// Parameters:
//   - t: the parameters of the tile.
//   - componentBytes: number of bytes for a component number.
func (w *byteWriter) writeChanges(t *tileParams, componentBytes int) {
	// The segment cannot be too large, because the number of changes has a limit.
	w.segment(markerPOC, func() {
		for _, c := range t.changes {
			w.uint(c.res0, 1)
			w.uint(c.comp0, componentBytes)
			w.uint(c.layer1, 2)
			w.uint(c.res1, 1)
			w.uint(c.comp1, componentBytes)
			w.uint(int(c.order), 1)
		}
	})
}

// writeMatrix writes the segments for the component transform of the user.
//
// Parameters:
//   - add: writes a segment.
func (w *streamWriter) writeMatrix(add func(marker int, content func())) {
	const (
		matrixIndex, offsetIndex, setIndex = 1, 2, 3
		matrixKind, offsetKind             = 1, 2
		floatNumbers                       = 2
	)
	p := w.plan
	n := len(p.comps)
	add(markerCBD, func() {
		w.uint(n, 2)
		for i := range p.comps {
			w.uint(p.comps[i].depth(), 1)
		}
	})
	array := func(index, kind int, numbers []float32) {
		add(markerMCT, func() {
			w.uints(2, 0, index|kind<<8|floatNumbers<<10, 0)
			for _, v := range numbers {
				w.uint(int(math.Float32bits(v)), 4)
			}
		})
	}
	array(matrixIndex, matrixKind, p.inverse)
	offsets := make([]float32, n)
	for i := range offsets {
		offsets[i] = float32(p.params.comps[i].dcShift)
	}
	array(offsetIndex, offsetKind, offsets)
	add(markerMCC, func() {
		w.uint(0, 2)
		w.uint(setIndex, 1)
		w.uints(2, 0, 1)
		w.uint(1, 1)
		size, flag := 1, 0
		if n > 255 {
			size, flag = 2, 0x8000
		}
		// The input and the output components.
		for range 2 {
			w.uint(n|flag, 2)
			for i := range n {
				w.uint(i, size)
			}
		}
		w.uint(offsetIndex<<8|matrixIndex, 3)
	})
	add(markerMCO, func() { w.uints(1, 1, setIndex) })
}

// tileNumberBytes gives the number of bytes for a tile number in the TLM segment.
//
// Parameters:
//   - numParts: number of the tile-parts in the stream.
func tileNumberBytes(numParts int) int {
	if numParts <= 255 {
		return 1
	}
	return 2
}

// setPartLength stores the length of a tile-part in the TLM segment.
//
// Parameters:
//   - pos: position in the segment.
//   - numParts: number of the tile-parts in the stream.
//   - tile: the tile number.
//   - length: the length.
//
// The result is the position for the next tile-part.
func (w *byteWriter) setPartLength(pos, numParts, tile, length int) int {
	n := tileNumberBytes(numParts)
	w.setUint(pos, tile, n)
	w.setUint(pos+n, length, 4)
	return pos + n + 4
}

// tileSpace gives the space for the packets of a tile. The C library has an output buffer
// with this size. This encoder does not have a limit, but the rate control must have the same
// result.
//
// Parameters:
//   - tiles: all tiles.
func (p *encodePlan) tileSpace(tiles []*tileEncoder) int {
	bits := 0
	for _, c := range p.comps {
		bits += ceilDiv(p.tileW, c.dx) * ceilDiv(p.tileH, c.dy) * c.precision
	}
	parts, changes, packets := 0, 1, 0
	for _, t := range tiles {
		parts = max(parts, len(t.parts))
		changes = max(changes, len(t.params.changes))
		packets = max(packets, t.grid.numPackets())
	}
	// These are the sizes of the headers. Some of them are never in a tile header.
	headers := 12*parts + 4 + 9*changes
	if !p.profile.isCinema() {
		style := 6 + 5
		if p.params.comps[0].precincts {
			style += p.options.Resolutions
		}
		headers += 2 * style * (len(p.comps) - 1)
	}
	if p.options.PLT {
		headers += 5 * packets
	}
	return int(float64(bits)*1.4/8) + 500 + headers - 12 - 4
}

// layerSizes changes the compression ratios of a tile into sizes in bytes.
//
// Parameters:
//   - header: size of the main header.
func (t *tileEncoder) layerSizes(header int) []float32 {
	p := t.plan
	if len(p.options.Rates) == 0 {
		return nil
	}
	sizes := append([]float32(nil), p.options.Rates...)
	first := &p.comps[0]
	bits := float64(len(p.comps)*first.precision) * float64(t.grid.width()) * float64(t.grid.height())
	empty := float32(8 * first.dx * first.dy)
	// The headers of the tile-parts also need space.
	var partHeaders float32
	if p.options.TileParts != TilePartsOff {
		partHeaders = float32((len(t.parts)-1)*14) / float32(len(sizes))
	}
	mainHeader := float32(header) / float32(p.tilesX*p.tilesY)
	last := len(sizes) - 1
	for i, ratio := range sizes {
		if ratio <= 1 {
			sizes[i] = 0 // No limit.
			continue
		}
		// The conversions give the same rounding as in the C library.
		size := float32(bits/float64(float32(ratio*empty))) - partHeaders
		if size <= 0 {
			sizes[i] = size
			continue
		}
		remove := mainHeader
		if i > 0 && i == last {
			remove += 2
		}
		size -= remove
		if i == 0 {
			size = max(size, 30)
		} else if size < sizes[i-1]+10 {
			size = sizes[i-1] + 20
		}
		sizes[i] = size
	}
	return sizes
}

// encode encodes the tile.
//
// Parameters:
//   - space: the result of tileSpace.
//   - header: size of the main header.
func (t *tileEncoder) encode(space, header int) (encodedTile, error) {
	if err := t.encodeBlocks(); err != nil {
		return encodedTile{}, err
	}
	o := &t.plan.options
	var changes byteWriter
	if len(t.params.changes) > 0 && !t.plan.profile.isCinema() {
		changes.writeChanges(t.params, t.plan.componentBytes())
	}
	t.allocate(t.layerSizes(header), space-len(changes.data))

	var out encodedTile
	w := byteWriter{}
	e := packetEncoder{tile: t.tile, params: t.params}
	for i, r := range t.parts {
		start := len(w.data)
		w.uints(2, markerSOT, 10, t.number)
		w.uint(0, 4) // The length.
		w.uints(1, i, len(t.parts))
		if i == 0 {
			w.data = append(w.data, changes.data...)
		}
		e.pos = 0
		var lengths []int
		for id := range t.grid.packets(r) {
			before := e.pos
			e.reserve(id)
			if err := e.encode(id); err != nil {
				return out, err
			}
			e.packet++
			lengths = append(lengths, e.pos-before)
		}
		if o.PLT {
			if err := w.writePacketLengths(lengths); err != nil {
				return out, err
			}
		}
		w.uint(markerSOD, 2)
		w.data = append(w.data, e.buf[:e.pos]...)
		n := len(w.data) - start
		if n > math.MaxUint32 {
			return out, errorf("a tile-part is larger than 4 GB")
		}
		w.setUint(start+6, n, 4)
		out.lengths = append(out.lengths, n)
	}
	out.data = w.data
	if e.packet != t.grid.count() {
		return out, errorf("the progression changes contain only %d of %d packets", e.packet, t.grid.count())
	}
	return out, nil
}

// writePacketLengths writes the PLT segments.
//
// Parameters:
//   - lengths: the length of each packet.
func (w *byteWriter) writePacketLengths(lengths []int) error {
	for index := 0; index == 0 || len(lengths) > 0; index++ {
		if index > 255 {
			return errorf("a tile-part has too many packets for the PLT markers")
		}
		err := w.segment(markerPLT, func() {
			w.uint(index, 1)
			start := len(w.data)
			for len(lengths) > 0 {
				v := lengths[0]
				// Each byte has 7 bits. All bytes but the last one have the high bit.
				n := floorLog2(v)/7 + 1
				if len(w.data)-start+n > 0xffff-3 {
					return
				}
				for i := n - 1; i > 0; i-- {
					w.uint(v>>uint(7*i)&0x7f|0x80, 1)
				}
				w.uint(v&0x7f, 1)
				lengths = lengths[1:]
			}
		})
		if err != nil {
			return err
		}
	}
	return nil
}
