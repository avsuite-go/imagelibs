// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) Contributors to the OpenEXR Project.
//
// Ported from OpenEXR 3.5.5: src/lib/OpenEXRCore/internal_pxr24.c

package openexr

import "encoding/binary"

// pxr24Codec is the method [PXR24]. It stores the differences of the samples in a row. The first bytes of all differences are together,
// then the second bytes, and so on.
type pxr24Codec struct {
	deflater
	scratch []byte
}

// float24 removes the last 8 bits of a number with 32 bits, and rounds it.
func float24(b uint32) uint32 {
	sign, exponent, fraction := b&0x80000000, b&0x7f800000, b&0x007fffff
	b &= 0x7fffffff
	switch {
	case exponent == 0x7f800000:
		b >>= 8
		if fraction != 0 && fraction>>8 == 0 {
			b |= 1 // A NaN must not become infinity.
		}
	case (b+fraction&0x80)>>8 >= 0x7f8000:
		b >>= 8 // A large number must not become infinity.
	default:
		b = (b + fraction&0x80) >> 8
	}
	return sign>>8 | b
}

// planes returns the number of bytes that the method stores for a sample.
func (pxr24Codec) planes(t PixelType) int {
	if t == HalfT {
		return 2
	} else if t == Float {
		return 3
	}
	return 4
}

// compress calculates the differences and uses Deflate.
func (c *pxr24Codec) compress(l *layout, src []byte) []byte {
	out := resize(&c.scratch, len(src))
	n := 0
	for ch, r := range l.rows() {
		samples, w := src[r.start:][:ch.stride], ch.width
		previous := uint32(0)
		p := out[n : n+w*c.planes(ch.Type)]
		n += len(p)
		switch ch.Type {
		case Uint:
			for x := range w {
				v := binary.LittleEndian.Uint32(samples[4*x:])
				d := v - previous
				previous = v
				p[x], p[w+x], p[2*w+x], p[3*w+x] = byte(d>>24), byte(d>>16), byte(d>>8), byte(d)
			}
		case HalfT:
			for x := range w {
				v := uint32(binary.LittleEndian.Uint16(samples[2*x:]))
				d := v - previous
				previous = v
				p[x], p[w+x] = byte(d>>8), byte(d)
			}
		case Float:
			for x := range w {
				v := float24(binary.LittleEndian.Uint32(samples[4*x:]))
				d := v - previous
				previous = v
				p[x], p[w+x], p[2*w+x] = byte(d>>16), byte(d>>8), byte(d)
			}
		}
	}
	c.out.Reset()
	c.deflate(out[:n])
	return c.out.Bytes()
}

// pxr24Reserve is the number of additional bytes that a chunk can have. The C library ignores them.
const pxr24Reserve = 786440

// decompress adds the differences.
func (c *pxr24Codec) decompress(l *layout, dst, src []byte) error {
	n, err := c.inflate(resize(&c.scratch, len(dst)+pxr24Reserve), src)
	if err != nil {
		return err
	}
	in := c.scratch[:n]
	for ch, r := range l.rows() {
		samples, w := dst[r.start:][:ch.stride], ch.width
		size := w * c.planes(ch.Type)
		if size > len(in) {
			return ErrCorrupt
		}
		p := in[:size]
		in = in[size:]
		value := uint32(0)
		switch ch.Type {
		case Uint:
			for x := range w {
				value += uint32(p[x])<<24 | uint32(p[w+x])<<16 | uint32(p[2*w+x])<<8 | uint32(p[3*w+x])
				binary.LittleEndian.PutUint32(samples[4*x:], value)
			}
		case HalfT:
			for x := range w {
				value += uint32(p[x])<<8 | uint32(p[w+x])
				binary.LittleEndian.PutUint16(samples[2*x:], uint16(value))
			}
		case Float:
			for x := range w {
				value += uint32(p[x])<<24 | uint32(p[w+x])<<16 | uint32(p[2*w+x])<<8
				binary.LittleEndian.PutUint32(samples[4*x:], value)
			}
		}
	}
	return nil
}
