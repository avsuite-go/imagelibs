// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) Contributors to the OpenEXR Project.
//
// Ported from OpenEXR 3.5.5: src/lib/OpenEXRCore/internal_b44.c, src/lib/OpenEXRCore/internal_b44_table_init.c

package openexr

import (
	"math"
	"sync"
)

const (
	blockSize     = 14 // The number of bytes of a block.
	flatBlockSize = 3  // The number of bytes of a block with one color.
	flatBlock     = 13 << 2
	b44Bias       = 0x20
)

// b44Codec is the methods [B44] and [B44A]. It makes 14 bytes from each block with 4×4 samples of the type [Half]. The other types
// stay as they are.
type b44Codec struct {
	flat        bool // Write blocks with one color in 3 bytes. This is the difference between the two methods.
	planes, out []byte
}

// b44Tables has the exponential function and the logarithm for channels with linear values.
//
// The method makes errors that are proportional to the value. This is not correct for a value such as a color difference. The
// functions change such values before and after the method.
var b44Tables = sync.OnceValue(func() *struct{ exp, log [1 << 16]Half } {
	t := new(struct{ exp, log [1 << 16]Half })
	for i := range 1 << 16 {
		h := Half(i)
		if !h.isFinite() {
			continue
		}
		f := h.Float32()
		if h >= 0x558c && h < halfSign {
			t.exp[i] = 0x7bff
		} else {
			t.exp[i] = HalfOf(float32(math.Exp(float64(f / 8))))
		}
		if h <= halfSign {
			t.log[i] = HalfOf(8 * float32(math.Log(math.Abs(float64(f)))))
		}
	}
	return t
})

// compress makes the blocks. Blocks at the right and at the bottom repeat the last samples.
func (c *b44Codec) compress(l *layout, src []byte) []byte {
	l.separate(resize(&c.planes, len(src)), src)
	tables := b44Tables()
	out := c.out[:0]
	for i := range l.channels {
		ch := &l.channels[i]
		plane := c.planes[ch.offset:][:ch.stride*ch.height]
		if ch.Type != HalfT {
			out = append(out, plane...)
			continue
		}
		var s [16]Half
		for y := 0; y < ch.height; y += 4 {
			for x := 0; x < ch.width; x += 4 {
				for j := range &s {
					row, column := min(y+j/4, ch.height-1), min(x+j%4, ch.width-1)
					s[j] = getHalf(plane[row*ch.stride+2*column:])
					if ch.Linear {
						s[j] = tables.exp[s[j]]
					}
				}
				out = appendBlock(out, &s, c.flat, !ch.Linear)
			}
		}
	}
	c.out = out
	return out
}

// decompress expands the blocks.
func (c *b44Codec) decompress(l *layout, dst, src []byte) error {
	resize(&c.planes, len(dst))
	tables := b44Tables()
	for i := range l.channels {
		ch := &l.channels[i]
		plane := c.planes[ch.offset:][:ch.stride*ch.height]
		if ch.Type != HalfT {
			if len(src) < len(plane) {
				return ErrCorrupt
			}
			src = src[copy(plane, src):]
			continue
		}
		var s [16]Half
		for y := 0; y < ch.height; y += 4 {
			for x := 0; x < ch.width; x += 4 {
				if len(src) < flatBlockSize {
					return ErrCorrupt
				}
				if src[2] >= flatBlock {
					expandFlatBlock(&s, src)
					src = src[flatBlockSize:]
				} else {
					if len(src) < blockSize {
						return ErrCorrupt
					}
					expandBlock(&s, (*[blockSize]byte)(src))
					src = src[blockSize:]
				}
				if ch.Linear {
					for j, h := range &s {
						s[j] = tables.log[h]
					}
				}
				for row := range min(4, ch.height-y) {
					p := plane[(y+row)*ch.stride+2*x:]
					for column := range min(4, ch.width-x) {
						putHalf(p[2*column:], s[4*row+column])
					}
				}
			}
		}
	}
	l.interleave(dst, c.planes)
	return nil
}

// appendBlock adds a block with 16 samples to a slice.
//
// The block has the first sample, a number of bits, and 15 differences with 6 bits. This number is the number of low bits that
// the differences do not have.
//
// Parameters:
//   - flat: write only 3 bytes if all differences are zero.
//   - exactMaximum: change the first sample so that the largest sample does not have an error.
func appendBlock(out []byte, s *[16]Half, flat, exactMaximum bool) []byte {
	// Change the numbers to integers in the same order.
	var t [16]int
	maximum := 0
	for i, h := range s {
		switch {
		case !h.isFinite():
			t[i] = 0x8000
		case h&halfSign != 0:
			t[i] = int(^h)
		default:
			t[i] = int(h | halfSign)
		}
		maximum = max(maximum, t[i])
	}

	// Find the smallest number of low bits to remove, so that all differences have a maximum of 6 bits.
	var r [15]int
	var d [16]int
	shift := -1
	for low, high := -1, 0; low < 0 || high > 0x3f; {
		shift++
		for i := range &d {
			d[i] = shiftAndRound(maximum-t[i], shift)
		}
		// The first column has differences from top to bottom. The other columns have differences from left to right.
		for i := range 3 {
			r[i] = d[4*i] - d[4*i+4] + b44Bias
		}
		for i := range 12 {
			column, row := i/4, i%4
			r[3+i] = d[4*row+column] - d[4*row+column+1] + b44Bias
		}
		low, high = r[0], r[0]
		for _, v := range r[1:] {
			low, high = min(low, v), max(high, v)
		}
		if flat && low == b44Bias && high == b44Bias {
			return append(out, byte(t[0]>>8), byte(t[0]), 0xfc)
		}
	}
	first := t[0]
	if exactMaximum {
		first = maximum - d[0]<<shift
	}
	out = append(out, byte(first>>8), byte(first), byte(shift<<2|r[0]>>4), byte(r[0]<<4|r[1]>>2), byte(r[1]<<6|r[2]))
	for i := 3; i < 15; i += 4 {
		out = append(out, byte(r[i]<<2|r[i+1]>>4), byte(r[i+1]<<4|r[i+2]>>2), byte(r[i+2]<<6|r[i+3]))
	}
	return out
}

// shiftAndRound divides by a power of 2 and rounds to the nearest number. The middle goes to an even number.
func shiftAndRound(x, shift int) int {
	x <<= 1
	odd := x >> (shift + 1) & 1
	return (x + 1<<shift - 1 + odd) >> (shift + 1)
}

// expandBlock is the opposite of [appendBlock].
func expandBlock(s *[16]Half, b *[blockSize]byte) {
	shift := b[2] >> 2
	bias := uint32(b44Bias) << shift
	// next adds a difference to a value. The difference is in the low 6 bits.
	next := func(value uint16, difference uint32) uint16 {
		return uint16(uint32(value) + difference&0x3f<<shift - bias)
	}
	var t [16]uint16
	t[0] = uint16(b[0])<<8 | uint16(b[1])
	first := uint32(b[2])<<16 | uint32(b[3])<<8 | uint32(b[4])
	t[4] = next(t[0], first>>12)
	t[8] = next(t[4], first>>6)
	t[12] = next(t[8], first)
	for column := range 3 {
		p := b[5+3*column:][:3]
		differences := uint32(p[0])<<16 | uint32(p[1])<<8 | uint32(p[2])
		t[column+1] = next(t[column], differences>>18)
		t[column+5] = next(t[column+4], differences>>12)
		t[column+9] = next(t[column+8], differences>>6)
		t[column+13] = next(t[column+12], differences)
	}
	for i, v := range &t {
		s[i] = fromOrdered(v)
	}
}

// expandFlatBlock fills the samples with one value.
func expandFlatBlock(s *[16]Half, b []byte) {
	h := fromOrdered(uint16(b[0])<<8 | uint16(b[1]))
	for i := range s {
		s[i] = h
	}
}

// fromOrdered changes an integer from [appendBlock] back to a number.
func fromOrdered(v uint16) Half {
	if v&halfSign != 0 {
		return Half(v &^ halfSign)
	}
	return ^Half(v)
}
