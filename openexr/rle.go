// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) Contributors to the OpenEXR Project.
//
// Ported from OpenEXR 3.5.5: src/lib/OpenEXRCore/internal_rle.c, src/lib/OpenEXRCore/internal_zip.c

package openexr

const (
	minRun = 3
	maxRun = 127
)

// rleCodec is the method [RLE].
type rleCodec struct{ scratch, out []byte }

// compress makes runs of the equal bytes.
func (c *rleCodec) compress(l *layout, src []byte) []byte {
	predict(resize(&c.scratch, len(src)), src)
	c.out = appendRuns(c.out[:0], c.scratch)
	return c.out
}

// decompress expands the runs.
func (c *rleCodec) decompress(l *layout, dst, src []byte) error {
	if len(dst) == 0 {
		return ErrCorrupt
	}
	if expandRuns(resize(&c.scratch, len(dst)), src) != len(dst) {
		return ErrCorrupt
	}
	restore(dst, c.scratch)
	return nil
}

// appendRuns adds runs of equal bytes and blocks of different bytes to a slice. The first byte of a run is its length minus 1. The
// first byte of a block is its length as a negative number.
func appendRuns(out, src []byte) []byte {
	for start, end := 0, 1; start < len(src); end++ {
		for end < len(src) && src[start] == src[end] && end-start-1 < maxRun {
			end++
		}
		if end-start >= minRun {
			out = append(out, byte(end-start-1), src[start])
			start = end
			continue
		}
		// Continue the block until a run of three bytes starts.
		for count := end - start; end < len(src) && count < maxRun; count++ {
			if end+1 < len(src) && src[end] == src[end+1] && end+2 < len(src) && src[end+1] == src[end+2] {
				break
			}
			end++
		}
		out = append(out, byte(start-end))
		out = append(out, src[start:end]...)
		start = end
	}
	return out
}

// expandRuns is the opposite of [appendRuns]. It returns the number of bytes in dst, or -1 if the runs are not correct.
func expandRuns(dst, src []byte) int {
	n := 0
	for len(src) > 0 {
		count := int(int8(src[0]))
		src = src[1:]
		if count < 0 {
			count = -count
			if count > len(src) || count > len(dst)-n {
				return -1
			}
			copy(dst[n:], src[:count])
			src = src[count:]
		} else {
			count++
			if len(src) == 0 || count > len(dst)-n {
				return -1
			}
			value := src[0]
			for i := range dst[n : n+count] {
				dst[n+i] = value
			}
			src = src[1:]
		}
		n += count
	}
	return n
}

// zipCodec is the methods [ZIP] and [ZIPS].
type zipCodec struct {
	deflater
	scratch []byte
}

// compress uses Deflate for the differences of the bytes.
func (c *zipCodec) compress(l *layout, src []byte) []byte {
	predict(resize(&c.scratch, len(src)), src)
	c.out.Reset()
	c.deflate(c.scratch)
	return c.out.Bytes()
}

// decompress expands the bytes and adds the differences.
func (c *zipCodec) decompress(l *layout, dst, src []byte) error {
	if len(dst) == 0 {
		return ErrCorrupt
	}
	if err := c.inflateAll(resize(&c.scratch, len(dst)), src); err != nil {
		return err
	}
	restore(dst, c.scratch)
	return nil
}
