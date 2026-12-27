// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) Contributors to the OpenEXR Project.
//
// Ported from OpenEXR 3.5.5: src/lib/OpenEXRCore/internal_piz.c

package openexr

import "encoding/binary"

// bitmapSize is the number of bytes of a bitmap with one bit for each value with 16 bits.
const bitmapSize = 1 << 13

// pizCodec is the method [PIZ]. It has these steps:
//
//  1. Replace the values with their position in the list of used values. This removes the values that do not occur.
//  2. Make a wavelet transform of each channel. The result has many small numbers.
//  3. Compress the numbers with Huffman codes.
type pizCodec struct {
	planes  []byte
	values  []uint16
	lut     [1 << 16]uint16
	bitmap  [bitmapSize]byte
	out     []byte
	encoder *huffmanEncoder
	decoder *huffmanDecoder
}

// transform applies a wavelet function to each channel. A channel with 32 bits has two planes with 16 bits.
//
// Parameters:
//   - wavelet: the function, which gets the first value, the size and the distances of the values in the plane.
func (c *pizCodec) transform(l *layout, wavelet func(v []uint16, nx, ox, ny, oy int)) {
	for i := range l.channels {
		ch := &l.channels[i]
		if ch.width == 0 || ch.height == 0 {
			continue
		}
		n := ch.Type.Size() / 2
		plane := c.values[ch.offset/2:][:ch.stride*ch.height/2]
		for j := range n {
			wavelet(plane[j:], ch.width, n, ch.height, n*ch.width)
		}
	}
}

// compress does the steps in the description of the type.
func (c *pizCodec) compress(l *layout, src []byte) []byte {
	l.separate(resize(&c.planes, len(src)), src)
	values := resize(&c.values, len(src)/2)
	clear(c.bitmap[:])
	for i := range values {
		v := binary.LittleEndian.Uint16(c.planes[2*i:])
		values[i] = v
		c.bitmap[v>>3] |= 1 << (v & 7)
	}
	c.bitmap[0] &^= 1 // The value 0 is always in the list.

	first, last := bitmapSize-1, 0
	for i, b := range &c.bitmap {
		if b != 0 {
			first, last = min(first, i), i
		}
	}
	maximum := c.forwardTable()
	for i, v := range values {
		values[i] = c.lut[v]
	}
	if maximum < 1<<14 {
		c.transform(l, waveletEncode[wavelet14])
	} else {
		c.transform(l, waveletEncode[wavelet16])
	}

	out := binary.LittleEndian.AppendUint16(c.out[:0], uint16(first))
	out = binary.LittleEndian.AppendUint16(out, uint16(last))
	if first <= last {
		out = append(out, c.bitmap[first:last+1]...)
	}
	size := len(out)
	out = append(out, 0, 0, 0, 0)
	if c.encoder == nil {
		c.encoder = new(huffmanEncoder)
	}
	c.out = c.encoder.append(out, values)
	binary.LittleEndian.PutUint32(c.out[size:], uint32(len(c.out)-size-4))
	return c.out
}

// decompress does the steps in the opposite order.
func (c *pizCodec) decompress(l *layout, dst, src []byte) error {
	if len(src) < 4 {
		return ErrCorrupt
	}
	first, last := int(binary.LittleEndian.Uint16(src)), int(binary.LittleEndian.Uint16(src[2:]))
	src = src[4:]
	if last >= bitmapSize {
		return ErrCorrupt
	}
	clear(c.bitmap[:])
	if first <= last {
		if last-first+1 > len(src) {
			return ErrCorrupt
		}
		src = src[copy(c.bitmap[first:last+1], src):]
	}
	maximum := c.reverseTable()

	if len(src) < 4 {
		return ErrCorrupt
	}
	size := binary.LittleEndian.Uint32(src)
	src = src[4:]
	if uint64(size) > uint64(len(src)) {
		return ErrCorrupt
	}
	if c.decoder == nil {
		c.decoder = new(huffmanDecoder)
	}
	values := resize(&c.values, len(dst)/2)
	if err := c.decoder.decode(values, src[:size]); err != nil {
		return err
	}
	if maximum < 1<<14 {
		c.transform(l, waveletDecode[wavelet14])
	} else {
		c.transform(l, waveletDecode[wavelet16])
	}
	resize(&c.planes, len(dst))
	for i, v := range values {
		binary.LittleEndian.PutUint16(c.planes[2*i:], c.lut[v])
	}
	l.interleave(dst, c.planes)
	return nil
}

// forwardTable makes the table that gives the position of a value in the list of used values. It returns the last position.
func (c *pizCodec) forwardTable() int {
	n := 0
	for i := range c.lut {
		if i == 0 || c.bitmap[i>>3]>>(i&7)&1 != 0 {
			c.lut[i] = uint16(n)
			n++
		} else {
			c.lut[i] = 0
		}
	}
	return n - 1
}

// reverseTable makes the list of used values and returns its last position.
func (c *pizCodec) reverseTable() int {
	n := 0
	for i := range c.lut {
		if i == 0 || c.bitmap[i>>3]>>(i&7)&1 != 0 {
			c.lut[n] = uint16(i)
			n++
		}
	}
	clear(c.lut[n:])
	return n - 1
}
