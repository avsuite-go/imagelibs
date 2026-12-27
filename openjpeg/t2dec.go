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

// decBlock is a code block of the decoder.
type decBlock struct {
	codeBlock
	segs        []segment
	numSegs     int      // Number of segments in use.
	realNumSegs int      // Number of segments with data in chunks.
	newPasses   int      // Passes in the current packet.
	chunks      [][]byte // Parts of the compressed data, one for each packet.
	corrupted   bool     // Some data is missing. The block decodes as zeros.
}

// segment is a codeword segment of a code block.
type segment struct {
	length        int // Number of bytes in the chunks.
	numPasses     int
	realNumPasses int // Number of passes with data in the chunks.
	maxPasses     int // After this number of passes, a new segment starts.
	newPasses     int // Passes in the current packet.
	newLength     int // Bytes in the current packet.
}

// appendBytes joins the chunks.
//
// Parameters:
//   - dst: the function appends the bytes to this slice.
func (b *decBlock) appendBytes(dst []byte) []byte {
	for _, c := range b.chunks {
		dst = append(dst, c...)
	}
	return dst
}

// startSegment makes a new segment.
//
// Parameters:
//   - i: index of the segment. It is not more than the length of b.segs.
//   - style: the code-block style bits.
func (b *decBlock) startSegment(i int, style uint8) {
	if i == len(b.segs) {
		b.segs = append(b.segs, segment{})
	}
	s := segment{maxPasses: 109} // One segment has all the passes.
	switch {
	case style&styleTermAll != 0:
		s.maxPasses = 1
	case style&styleBypass != 0 && i == 0:
		s.maxPasses = 10
	case style&styleBypass != 0:
		// Raw segments with 2 passes and MQ segments with 1 pass come in turn.
		s.maxPasses = 1
		if before := b.segs[i-1].maxPasses; before == 1 || before == 10 {
			s.maxPasses = 2
		}
	}
	b.segs[i] = s
}

// packetDecoder reads the packets of a tile. It finds the data of each code block, but
// does not decode the data.
type packetDecoder struct {
	tile   *tile[decBlock]
	params *tileParams
	// headers has the packet headers if they are not together with the data (PPM and
	// PPT markers). If not, it is nil.
	headers *[]byte
	strict  bool // Report truncated data as an error.
}

// decode reads one packet.
//
// Parameters:
//   - id: the packet.
//   - src: the data. It starts at the packet and can have more packets.
//   - skip: read the header, but ignore the data.
//
// The result is the number of bytes of the packet.
func (d *packetDecoder) decode(id packetID, src []byte, skip bool) (int, error) {
	res := &d.tile.comps[id.comp].res[id.res]
	n, present, err := d.header(id, res, src)
	if err != nil || !present {
		return n, err
	}
	m, err := d.body(id, res, src[n:], skip)
	return n + m, err
}

// header reads a packet header.
//
// Parameters:
//   - id: the packet.
//   - res: the resolution that contains the precinct.
//   - src: the data.
//
// The results are the number of bytes to skip in src, and if the packet has data.
func (d *packetDecoder) header(id packetID, res *resolution[decBlock], src []byte) (n int, present bool, err error) {
	if id.layer == 0 {
		for i := range res.bands {
			b := &res.bands[i]
			if b.empty() {
				continue
			}
			if id.precinct >= len(b.precincts) {
				return 0, false, errorf("precinct %d does not exist", id.precinct)
			}
			p := &b.precincts[id.precinct]
			p.inclusion.reset()
			p.zeros.reset()
			for j := range p.blocks {
				p.blocks[j].numSegs, p.blocks[j].realNumSegs = 0, 0
			}
		}
	}
	// The SOP marker is optional, even if the coding style has it.
	if d.params.style&styleSOP != 0 && len(src) >= 6 && src[0] == 0xff && src[1] == 0x91 {
		n = 6
	}
	in := src[n:]
	if d.headers != nil {
		in = *d.headers
	}
	r := newBitReader(in)
	present = r.bit() != 0
	if present {
		style := d.params.comps[id.comp].blockStyle
		for i := range res.bands {
			b := &res.bands[i]
			if b.empty() {
				continue
			}
			p := &b.precincts[id.precinct]
			for j := range p.blocks {
				if err := blockHeader(&r, p, j, id.layer, b.numBPS, style); err != nil {
					return 0, false, err
				}
			}
		}
	}
	if !r.align() && present {
		return 0, false, errorf("packet header is truncated")
	}
	used := r.pos
	if d.params.style&styleEPH != 0 {
		if len(in)-used < 2 || in[used] != 0xff || in[used+1] != 0x92 {
			return 0, false, errorf("EPH marker is missing")
		}
		used += 2
	}
	if d.headers != nil {
		*d.headers = in[used:]
		return n, present, nil
	}
	return n + used, present, nil
}

// blockHeader reads the part of a packet header for one code block.
//
// Parameters:
//   - r: the input.
//   - p: the precinct.
//   - j: index of the block in the precinct.
//   - layer: the layer of the packet.
//   - numBPS: number of bit planes of the band.
//   - style: the code-block style bits.
func blockHeader(r *bitReader, p *precinct[decBlock], j, layer, numBPS int, style uint8) error {
	b := &p.blocks[j]
	b.newPasses = 0
	if b.numSegs == 0 {
		if !p.inclusion.decode(r, j, int32(layer+1)) {
			return nil
		}
		zeros := int32(0)
		for !p.zeros.decode(r, j, zeros) {
			zeros++
		}
		b.numBPS = numBPS + 1 - int(zeros)
		b.lenBits = 3
	} else if r.bit() == 0 {
		return nil
	}
	b.newPasses = readNumPasses(r)
	for r.bit() != 0 {
		b.lenBits++
	}
	seg := max(0, b.numSegs-1)
	if b.numSegs == 0 {
		b.startSegment(seg, style)
	} else if b.segs[seg].numPasses == b.segs[seg].maxPasses {
		seg++
		b.startSegment(seg, style)
	}
	for n := b.newPasses; ; seg++ {
		s := &b.segs[seg]
		switch {
		case style&styleHT == 0:
			s.newPasses = min(s.maxPasses-s.numPasses, n)
		case seg == 0:
			s.newPasses = 1 // The cleanup pass of an HT block is alone.
		default:
			s.newPasses = n
		}
		lenBits := b.lenBits + floorLog2(s.newPasses)
		if s.newPasses <= 0 || lenBits > 32 {
			return errorf("packet header has a segment length of %d bits", lenBits)
		}
		s.newLength = int(r.read(lenBits))
		if n -= s.newPasses; n <= 0 {
			return nil
		}
		b.startSegment(seg+1, style)
	}
}

// readNumPasses reads the number of new coding passes.
//
// Parameters:
//   - r: the input.
func readNumPasses(r *bitReader) int {
	// Each line of the code starts after the largest value of the line before.
	for _, c := range [...]struct{ bits, first int }{{1, 1}, {1, 2}, {2, 3}, {5, 6}} {
		if v := int(r.read(c.bits)); v != 1<<uint(c.bits)-1 {
			return c.first + v
		}
	}
	return 37 + int(r.read(7))
}

// body finds the data of the code blocks in a packet.
//
// Parameters:
//   - id: the packet.
//   - res: the resolution that contains the precinct.
//   - src: the data after the packet header.
//   - skip: ignore the data.
//
// The result is the number of bytes of the data.
func (d *packetDecoder) body(id packetID, res *resolution[decBlock], src []byte, skip bool) (int, error) {
	pos := 0
	truncated := false
	for i := range res.bands {
		band := &res.bands[i]
		if band.empty() {
			continue
		}
		p := &band.precincts[id.precinct]
		for j := range p.blocks {
			b := &p.blocks[j]
			if b.newPasses == 0 {
				continue
			}
			if !skip && (truncated || b.corrupted) {
				b.corrupted = true
				continue
			}
			if b.numSegs == 0 || b.segs[b.numSegs-1].numPasses == b.segs[b.numSegs-1].maxPasses {
				b.numSegs++
			}
			for {
				s := &b.segs[b.numSegs-1]
				if s.newLength > len(src)-pos {
					if d.strict {
						return 0, errorf("code block %d of component %d, resolution %d, precinct %d needs %d bytes, but the tile has only %d",
							j, id.comp, id.res, id.precinct, s.newLength, len(src)-pos)
					}
					if skip {
						return len(src), nil
					}
					truncated, b.corrupted = true, true
					break
				}
				if !skip {
					b.chunks = append(b.chunks, src[pos:pos+s.newLength])
					s.length += s.newLength
					s.realNumPasses = s.numPasses + s.newPasses
				}
				pos += s.newLength
				s.numPasses += s.newPasses
				if b.newPasses -= s.newPasses; b.newPasses <= 0 {
					break
				}
				b.numSegs++
			}
			if !skip {
				b.realNumSegs = b.numSegs
			}
		}
	}
	if truncated {
		return len(src), nil
	}
	return pos, nil
}
