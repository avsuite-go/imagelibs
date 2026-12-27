// Ported to Go from libjpeg-turbo 3.2.2: src/jchuff.c
//
// Copyright (C) 1991-1997, Thomas G. Lane.
// Copyright (C) 1999, Ken Murchison.
// Copyright (C) 2009-2011, 2014-2016, 2018-2026, D. R. Commander.
// Copyright (C) 2015, Matthieu Darbois.
// Copyright (C) 2018, Matthias Räncker.
// Copyright (C) 2020, Arm Limited.
// Copyright (C) 2022, Felix Hanau.
// Go port: Copyright (C) 2026, the imagelibs authors. This file is an altered version of the originals.
// For conditions of distribution and use, see the LICENSE file.

package jpeg

import "encoding/binary"

// bitWriter collects the bytes of the file. It joins codes of different length to bytes.
type bitWriter struct {
	out  []byte
	bits uint64 // the last n bits are not in out
	n    uint
}

// put adds bits. It inserts a zero byte after each byte FF, because FF starts a marker.
//
// Parameters: v holds the bits, and the bits above them must be 0; size is the number of bits, 0 to 32.
func (w *bitWriter) put(v uint64, size uint) {
	w.bits = w.bits<<size | v
	w.n += size
	if w.n < 32 {
		return
	}
	w.n -= 32
	word := uint32(w.bits >> w.n)
	if inv := ^word; (inv-0x01010101)&^inv&0x80808080 == 0 { // no byte is FF
		w.out = binary.BigEndian.AppendUint32(w.out, word)
		return
	}
	for shift := 24; shift >= 0; shift -= 8 {
		w.putByte(byte(word >> shift))
	}
}

// putByte adds a complete byte of compressed data.
//
// Parameters: b is the byte.
func (w *bitWriter) putByte(b byte) {
	w.out = append(w.out, b)
	if b == 0xFF {
		w.out = append(w.out, 0)
	}
}

// align fills the last byte with bits of value 1 and writes it.
func (w *bitWriter) align() {
	if w.n%8 != 0 {
		pad := 8 - w.n%8
		w.bits = w.bits<<pad | (1<<pad - 1)
		w.n += pad
	}
	for w.n > 0 {
		w.n -= 8
		w.putByte(byte(w.bits >> w.n))
	}
}

// marker writes a marker without parameters.
//
// Parameters: code is the second byte of the marker.
func (w *bitWriter) marker(code int) { w.out = append(w.out, 0xFF, byte(code)) }

// uint16 writes a number with 16 bits.
//
// Parameters: v is the number.
func (w *bitWriter) uint16(v int) { w.out = binary.BigEndian.AppendUint16(w.out, uint16(v)) }

// segment writes a marker and the length of its parameters.
//
// Parameters: code is the second byte of the marker; length is the number of bytes of the parameters.
func (w *bitWriter) segment(code, length int) {
	w.marker(code)
	w.uint16(length + 2)
}
