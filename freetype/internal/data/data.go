// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/base/ftstream.c of FreeType 2.14.3.

// Package data reads numbers from font files.
package data

// Bytes is a part of a font file. The numbers in it have the high byte first.
//
// A number outside the data has the value 0. Thus a damaged font cannot stop the program.
type Bytes []byte

// Has tells if n bytes are available at the position off.
func (b Bytes) Has(off, n int) bool {
	return off >= 0 && n >= 0 && off <= len(b) && n <= len(b)-off
}

// From returns the bytes from the position off to the end.
func (b Bytes) From(off int) Bytes {
	if off < 0 || off > len(b) {
		return nil
	}
	return b[off:]
}

// Slice returns n bytes from the position off, or nil if they are not available.
func (b Bytes) Slice(off, n int) Bytes {
	if !b.Has(off, n) {
		return nil
	}
	return b[off : off+n : off+n]
}

// U8 returns the byte at the position off.
func (b Bytes) U8(off int) int {
	if !b.Has(off, 1) {
		return 0
	}
	return int(b[off])
}

// I8 returns the signed byte at the position off.
func (b Bytes) I8(off int) int { return int(int8(b.U8(off))) }

// U16 returns the unsigned number with 16 bits at the position off.
func (b Bytes) U16(off int) int {
	if !b.Has(off, 2) {
		return 0
	}
	return int(b[off])<<8 | int(b[off+1])
}

// I16 returns the signed number with 16 bits at the position off.
func (b Bytes) I16(off int) int { return int(int16(b.U16(off))) }

// U24 returns the unsigned number with 24 bits at the position off.
func (b Bytes) U24(off int) int {
	if !b.Has(off, 3) {
		return 0
	}
	return int(b[off])<<16 | int(b[off+1])<<8 | int(b[off+2])
}

// U32 returns the unsigned number with 32 bits at the position off.
func (b Bytes) U32(off int) uint32 {
	if !b.Has(off, 4) {
		return 0
	}
	return uint32(b[off])<<24 | uint32(b[off+1])<<16 | uint32(b[off+2])<<8 | uint32(b[off+3])
}

// I32 returns the signed number with 32 bits at the position off.
func (b Bytes) I32(off int) int { return int(int32(b.U32(off))) }
