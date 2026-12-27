// Copyright (c) 2002-2014, Universite catholique de Louvain (UCL), Belgium
// Copyright (c) 2002-2014, Professor Benoit Macq
// Copyright (c) 2001-2003, David Janssens
// Copyright (c) 2002-2003, Yannick Verschueren
// Copyright (c) 2003-2007, Francois-Olivier Devaux
// Copyright (c) 2003-2014, Antonin Descampe
// Copyright (c) 2005, Herve Drolon, FreeImage Team
// Copyright (c) 2008, 2011-2012, Centre National d'Etudes Spatiales (CNES), FR
// Copyright (c) 2012, CS Systemes d'Information, France
// Copyright (c) 2017, IntoPIX SA
// Use of this source code is governed by the BSD license in the LICENSE file.
//
// Ported from OpenJPEG 2.5.4: src/lib/openjp2/t2.c

package openjpeg

// encBlock is a code block of the encoder.
type encBlock struct {
	codeBlock
	data   []byte
	passes []codingPass
	layers []blockLayer
	// included is the number of passes in the packets before the current one.
	included int
	// allocated is the number of passes in the layers before the current one, during
	// the rate allocation.
	allocated int
}

// codingPass is a coding pass of the encoder.
type codingPass struct {
	rate       int     // Bytes that are necessary to decode this and all earlier passes.
	length     int     // Bytes of this pass.
	distortion float64 // Decrease of the distortion for this and all earlier passes.
	terminated bool    // The codeword segment ends after the pass.
}

// blockLayer is the part of a code block in one quality layer.
type blockLayer struct {
	passes     int
	start      int // Position in the data of the block.
	length     int
	distortion float64
}

// packetEncoder writes the packets of a tile into a buffer with a fixed size.
type packetEncoder struct {
	tile   *tile[encBlock]
	params *tileParams
	buf    []byte
	pos    int
	packet int // Number of the packet, for the SOP marker.
	// dry tells to calculate only the size. The buffer then does not get the data of
	// the code blocks.
	dry bool
}

// errNoSpace tells that the packets do not fit into the buffer.
var errNoSpace = errorf("the compressed tile is larger than its buffer")

// encode writes one packet.
//
// Parameters:
//   - id: the packet.
func (e *packetEncoder) encode(id packetID) error {
	res := &e.tile.comps[id.comp].res[id.res]
	if e.params.style&styleSOP != 0 {
		if !e.put(0xff, 0x91, 0, 4, byte(e.packet>>8), byte(e.packet)) {
			return errNoSpace
		}
	}
	if id.layer == 0 {
		for i := range res.bands {
			b := &res.bands[i]
			if b.empty() {
				continue
			}
			p := &b.precincts[id.precinct]
			p.inclusion.reset()
			p.zeros.reset()
			for j := range p.blocks {
				p.blocks[j].included = 0
				p.zeros.set(j, int32(b.numBPS-p.blocks[j].numBPS))
			}
		}
	}
	w := newBitWriter(e.buf[e.pos:])
	w.bit(1) // The packet has data.
	for i := range res.bands {
		if !res.bands[i].empty() {
			precinctHeader(&w, &res.bands[i].precincts[id.precinct], id.layer)
		}
	}
	if !w.flush() {
		return errNoSpace
	}
	e.pos += w.pos
	if e.params.style&styleEPH != 0 && !e.put(0xff, 0x92) {
		return errNoSpace
	}
	for i := range res.bands {
		if res.bands[i].empty() {
			continue
		}
		p := &res.bands[i].precincts[id.precinct]
		for j := range p.blocks {
			b := &p.blocks[j]
			l := &b.layers[id.layer]
			if l.length > len(e.buf)-e.pos {
				return errNoSpace
			}
			if !e.dry {
				copy(e.buf[e.pos:], b.data[l.start:l.start+l.length])
			}
			e.pos += l.length
			b.included += l.passes
		}
	}
	return nil
}

// reserve makes the buffer large enough for a packet.
//
// Parameters:
//   - id: the packet.
func (e *packetEncoder) reserve(id packetID) {
	// These numbers are more than the largest size of the markers, of the parts of the tag
	// trees for a block, and of the length of a segment.
	const markers, tree, segment = 32, 24, 5
	size := markers
	res := &e.tile.comps[id.comp].res[id.res]
	for i := range res.bands {
		if res.bands[i].empty() {
			continue
		}
		blocks := res.bands[i].precincts[id.precinct].blocks
		for j := range blocks {
			l := &blocks[j].layers[id.layer]
			size += tree + segment*l.passes + l.length
		}
	}
	if len(e.buf)-e.pos < size {
		buf := make([]byte, max(e.pos+size, 2*len(e.buf)))
		copy(buf, e.buf[:e.pos])
		e.buf = buf
	}
}

// put writes bytes. The result is false if the buffer is full.
//
// Parameters:
//   - v: the bytes.
func (e *packetEncoder) put(v ...byte) bool {
	if len(e.buf)-e.pos < len(v) {
		return false
	}
	e.pos += copy(e.buf[e.pos:], v)
	return true
}

// precinctHeader writes the part of a packet header for the code blocks of one band.
//
// Parameters:
//   - w: the output.
//   - p: the precinct.
//   - layer: the layer of the packet.
func precinctHeader(w *bitWriter, p *precinct[encBlock], layer int) {
	for j := range p.blocks {
		b := &p.blocks[j]
		if b.included == 0 && b.layers[layer].passes != 0 {
			p.inclusion.set(j, int32(layer))
		}
	}
	for j := range p.blocks {
		b := &p.blocks[j]
		l := &b.layers[layer]
		switch {
		case b.included == 0:
			p.inclusion.encode(w, j, int32(layer+1))
		case l.passes != 0:
			w.bit(1)
		default:
			w.bit(0)
		}
		if l.passes == 0 {
			continue
		}
		if b.included == 0 {
			b.lenBits = 3
			p.zeros.encode(w, j, tagUnknown)
		}
		writeNumPasses(w, l.passes)
		passes := b.passes[b.included : b.included+l.passes]
		increment := 0
		forSegments(passes, func(n, length int) {
			increment = max(increment, floorLog2(length)+1-(b.lenBits+floorLog2(n)))
		})
		for range increment {
			w.bit(1)
		}
		w.bit(0)
		b.lenBits += increment
		forSegments(passes, func(n, length int) {
			w.write(uint32(length), b.lenBits+floorLog2(n))
		})
	}
}

// forSegments calls a function for each codeword segment in a list of passes.
//
// Parameters:
//   - passes: the passes of one packet.
//   - f: the function. It gets the number of passes and of bytes.
func forSegments(passes []codingPass, f func(n, length int)) {
	n, length := 0, 0
	for i := range passes {
		n++
		length += passes[i].length
		if passes[i].terminated || i == len(passes)-1 {
			f(n, length)
			n, length = 0, 0
		}
	}
}

// writeNumPasses writes the number of new coding passes.
//
// Parameters:
//   - w: the output.
//   - n: the number, from 1 to 164.
func writeNumPasses(w *bitWriter, n int) {
	switch {
	case n == 1:
		w.write(0, 1)
	case n == 2:
		w.write(2, 2)
	case n <= 5:
		w.write(uint32(0xc|(n-3)), 4)
	case n <= 36:
		w.write(uint32(0x1e0|(n-6)), 9)
	default:
		w.write(uint32(0xff80|(n-37)), 16)
	}
}
