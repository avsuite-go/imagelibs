// Copyright (c) 2002-2014, Universite catholique de Louvain (UCL), Belgium
// Copyright (c) 2002-2014, Professor Benoit Macq
// Copyright (c) 2001-2003, David Janssens
// Copyright (c) 2002-2003, Yannick Verschueren
// Copyright (c) 2003-2007, Francois-Olivier Devaux
// Copyright (c) 2003-2014, Antonin Descampe
// Copyright (c) 2005, Herve Drolon, FreeImage Team
// Use of this source code is governed by the BSD license in the LICENSE file.
//
// Ported from OpenJPEG 2.5.4: src/lib/openjp2/bio.c

package openjpeg

// bitStuffing is the state that the reader and the writer of packet headers share.
// After a byte with the value 0xFF, the next byte has only 7 bits.
type bitStuffing struct {
	buf  []byte
	pos  int    // Index of the next byte.
	last uint32 // The current byte, and the byte before it in bits 8-15.
	left uint   // Bits that remain in the current byte.
}

// next makes room for a new byte.
func (b *bitStuffing) next() {
	b.last = b.last << 8 & 0xffff
	b.left = 8
	if b.last == 0xff00 {
		b.left = 7
	}
}

// bitReader reads the bits of a packet header. After the end of the data it gives
// zeros.
type bitReader struct{ bitStuffing }

// newBitReader makes a reader.
//
// Parameters:
//   - buf: the data.
func newBitReader(buf []byte) bitReader {
	return bitReader{bitStuffing{buf: buf}}
}

// load gets the next byte. The result is false at the end of the data.
func (r *bitReader) load() bool {
	r.next()
	if r.pos >= len(r.buf) {
		return false
	}
	r.last |= uint32(r.buf[r.pos])
	r.pos++
	return true
}

// bit reads one bit.
func (r *bitReader) bit() uint32 {
	if r.left == 0 {
		r.load()
	}
	r.left--
	return r.last >> r.left & 1
}

// read reads a number, most significant bit first.
//
// Parameters:
//   - n: number of bits, 32 maximum.
func (r *bitReader) read(n int) uint32 {
	var v uint32
	for range n {
		v = v<<1 | r.bit()
	}
	return v
}

// align goes to the end of the current byte, and skips the byte that must follow a
// 0xFF. The result is false if that byte is missing.
func (r *bitReader) align() bool {
	r.left = 0
	if r.last&0xff == 0xff {
		ok := r.load()
		r.left = 0
		return ok
	}
	return true
}

// bitWriter writes the bits of a packet header. Its buffer has a fixed size: the rate
// control uses this to find the layers that are too large.
type bitWriter struct{ bitStuffing }

// newBitWriter makes a writer.
//
// Parameters:
//   - buf: the buffer for the output.
func newBitWriter(buf []byte) bitWriter {
	return bitWriter{bitStuffing{buf: buf, left: 8}}
}

// store writes the current byte. The result is false if the buffer is full.
func (w *bitWriter) store() bool {
	w.next()
	if w.pos >= len(w.buf) {
		return false
	}
	w.buf[w.pos] = byte(w.last >> 8)
	w.pos++
	return true
}

// bit writes one bit.
//
// Parameters:
//   - v: the bit, 0 or 1.
func (w *bitWriter) bit(v uint32) {
	if w.left == 0 {
		w.store()
	}
	w.left--
	w.last |= v << w.left
}

// write writes a number, most significant bit first.
//
// Parameters:
//   - v: the number.
//   - n: number of bits.
func (w *bitWriter) write(v uint32, n int) {
	for i := n - 1; i >= 0; i-- {
		w.bit(v >> uint(i) & 1)
	}
}

// flush writes the bits that remain. The result is false if the buffer is full.
func (w *bitWriter) flush() bool {
	if !w.store() {
		return false
	}
	return w.left != 7 || w.store()
}
