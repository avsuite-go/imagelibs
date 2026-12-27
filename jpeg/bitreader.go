// Ported to Go from libjpeg-turbo 3.2.2: src/jdhuff.h, src/jdhuff.c
//
// Copyright (C) 1991-1997, Thomas G. Lane.
// Copyright (C) 1999, Ken Murchison.
// Copyright (C) 2010-2011, 2015-2016, 2021, D. R. Commander.
// Copyright (C) 2018, Matthias Räncker.
// Copyright (C) 2009-2011, 2016, 2018-2019, 2022, D. R. Commander.
// Go port: Copyright (C) 2026, the imagelibs authors. This file is an altered version of the originals.
// For conditions of distribution and use, see the LICENSE file.

package jpeg

import (
	"encoding/binary"
	"math"
)

const (
	lookBits = 10 // number of bits that select an entry of the fast Huffman table
	// minBits is the number of bits after a call of fill, sufficient for a Huffman code and its extra bits.
	minBits = 32

	errBadHuffman = FormatError("incorrect Huffman table definition")
	errBadCoef    = FormatError("DCT coefficient out of range")
)

// bitReader reads the bits of an entropy-coded segment. After the end of the segment, it supplies zero bits.
type bitReader struct {
	src  *source
	bits uint64 // the next bits, the first one is the most significant bit
	n    int    // number of valid bits, negative if more bits were used than available
}

// fill reads bytes until at least minBits bits are available or the segment ends.
func (b *bitReader) fill() {
	s := b.src
	if s.unreadMarker == 0 && b.n >= 0 && s.pos+8 <= len(s.data) {
		w := binary.BigEndian.Uint64(s.data[s.pos:])
		const low, high = 0x0101010101010101, 0x8080808080808080
		if inv := ^w; (inv-low)&^inv&high == 0 { // no byte is FF
			b.bits |= w >> b.n
			s.pos += (63 - b.n) >> 3
			b.n |= 56
			return
		}
	}
	b.fillBytes()
}

// fillBytes is the slow part of fill. It examines each byte.
func (b *bitReader) fillBytes() {
	s := b.src
	if b.n < 0 {
		b.overrun()
	}
	for b.n <= 56 && s.unreadMarker == 0 {
		c := s.readByte()
		if c == 0xFF {
			for c == 0xFF {
				c = s.readByte()
			}
			if c != 0 {
				s.unreadMarker = int(c)
				return
			}
			c = 0xFF
		}
		b.bits |= uint64(c) << (56 - b.n)
		b.n += 8
	}
}

// overrun records that the decoder needed more bits than the segment has.
func (b *bitReader) overrun() {
	b.n = 0
	if !b.src.insufficient {
		b.src.insufficient = true
		b.src.warn("Corrupt JPEG data: premature end of data segment")
	}
}

// skip removes bits that were already examined.
//
// Parameters: k is the number of bits.
func (b *bitReader) skip(k int) {
	b.bits <<= uint(k)
	b.n -= k
}

// read returns the next bits as a number.
//
// Parameters: k is the number of bits, 0 to 16.
func (b *bitReader) read(k int) int {
	if b.n < k {
		b.fill()
	}
	v := int(b.bits >> 1 >> (63 - uint(k)))
	b.skip(k)
	if b.n < 0 {
		b.overrun()
	}
	return v
}

// signed returns a number in the format of the coefficients: a number with a first bit of 0 is negative.
//
// Parameters: k is the number of bits, 0 to 16. The bits must be available.
func (b *bitReader) signed(k int) int {
	v := int(b.bits >> 1 >> (63 - uint(k)))
	// If the first bit is 0, the mask is -1 and the value is v - (2^k - 1).
	mask := ^int(int64(b.bits) >> 63)
	b.skip(k)
	return v + mask&(1-1<<uint(k))
}

// huffDecoder is a Huffman table in a format for fast decoding.
type huffDecoder struct {
	look    [1 << lookBits]uint16 // code length << 8 | symbol, or 0 for longer codes
	maxCode [18]int32             // largest code of each length, or -1
	offset  [17]int32             // position in values minus the code
	values  [256]uint8
}

// init makes the fast table.
//
// Parameters: t is the table from the file; maxSymbol is the largest permitted symbol.
func (h *huffDecoder) init(t *HuffmanTable, maxSymbol uint8) error {
	*h = huffDecoder{values: t.Values}
	code, p := int32(0), 0
	for l := 1; l <= 16; l++ {
		n := int(t.Bits[l])
		if p+n > 256 {
			return errBadHuffman
		}
		h.maxCode[l] = -1
		h.offset[l] = int32(p) - code
		for range n {
			if t.Values[p] > maxSymbol {
				return errBadHuffman
			}
			if l <= lookBits && int(code) < 1<<l {
				entry := uint16(l)<<8 | uint16(t.Values[p])
				first := int(code) << (lookBits - l)
				for i := range 1 << (lookBits - l) {
					h.look[first+i] = entry
				}
			}
			h.maxCode[l] = code
			code++
			p++
		}
		// A code with only 1 bits is not permitted.
		if code >= 1<<l && t.remaining(l) {
			return errBadHuffman
		}
		code <<= 1
	}
	h.maxCode[17] = math.MaxInt32
	return nil
}

// remaining tells if the table has codes with a length of l bits or more.
//
// Parameters: l is the code length.
func (t *HuffmanTable) remaining(l int) bool {
	for _, n := range t.Bits[l:] {
		if n != 0 {
			return true
		}
	}
	return false
}

// symbol decodes the next symbol. At least 17 bits must be available, or the end of the segment must be near.
//
// Parameters: h is the Huffman table.
func (b *bitReader) symbol(h *huffDecoder) int {
	if e := h.look[b.bits>>(64-lookBits)]; e != 0 {
		b.skip(int(e >> 8))
		return int(e & 0xFF)
	}
	return b.longSymbol(h)
}

// longSymbol decodes a symbol with a code that is longer than lookBits.
//
// Parameters: h is the Huffman table.
func (b *bitReader) longSymbol(h *huffDecoder) int {
	l := lookBits + 1
	for int32(b.bits>>(64-uint(l))) > h.maxCode[l] {
		l++
	}
	code := int32(b.bits >> (64 - uint(l)))
	b.skip(l)
	if l > 16 {
		b.src.warn("Corrupt JPEG data: bad Huffman code")
		return 0
	}
	return int(h.values[uint8(code+h.offset[l])])
}

// huffScan is the part that all Huffman decoders have: the bit reader, the tables and the restart intervals.
type huffScan struct {
	bitReader
	r         *headerReader
	dc, ac    [numTables]*huffDecoder
	lastDC    [maxCompsInScan]int // last DC value of each component of the scan
	eobRun    int                 // number of blocks without more coefficients (progressive only)
	untilNext int                 // number of MCUs until the next restart marker
}

// table prepares a Huffman table for the scan.
//
// Parameters: n is the number of the table in the file; dc selects a DC table; maxSymbol is the largest permitted
// symbol.
func (e *huffScan) table(n int, dc bool, maxSymbol uint8) error {
	defined, ready := &e.r.acTabs, &e.ac
	if dc {
		defined, ready = &e.r.dcTabs, &e.dc
	}
	if n >= numTables || defined[n] == nil {
		return formatErrorf("Huffman table 0x%02x was not defined", n)
	}
	if ready[n] == nil {
		ready[n] = new(huffDecoder)
	}
	return ready[n].init(defined[n], maxSymbol)
}

// reset sets the state at the start of a scan.
func (e *huffScan) reset() {
	e.bitReader = bitReader{src: &e.r.source}
	e.src.insufficient = false
	e.lastDC = [maxCompsInScan]int{}
	e.eobRun = 0
	e.untilNext = e.r.scan.restart
}

// beginMCU counts the MCUs and reads a restart marker if it is time for one.
func (e *huffScan) beginMCU() {
	if e.r.scan.restart == 0 {
		return
	}
	if e.untilNext == 0 {
		e.restart()
	}
	e.untilNext--
}

// restart reads a restart marker and sets the state to the start of a segment.
func (e *huffScan) restart() {
	s := e.src
	insufficient := s.insufficient
	s.discarded += max(e.n, 0) / 8
	s.readRestartMarker()
	e.reset()
	// Without a correct restart marker, the segment has no data for the decoder.
	s.insufficient = insufficient && s.unreadMarker != 0
}
