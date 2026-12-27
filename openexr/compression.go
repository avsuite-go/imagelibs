// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) Contributors to the OpenEXR Project.
//
// Ported from OpenEXR 3.5.5: src/lib/OpenEXRCore/openexr_compression.h, src/lib/OpenEXRCore/compression.c

package openexr

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"io"
)

// Compression is the method that makes the samples smaller.
type Compression uint8

// The methods, with the numbers that they have in a file.
const (
	None  Compression = iota
	RLE               // Runs of equal bytes.
	ZIPS              // Deflate for each row.
	ZIP               // Deflate for blocks of 16 rows.
	PIZ               // Wavelets and Huffman codes. This is good for pictures with noise.
	PXR24             // Deflate. Numbers of the type float32 lose their last 8 bits.
	B44               // Blocks of 4×4 samples with a fixed size, with loss.
	B44A              // The same, but blocks with one color are smaller.
	DWAA              // Cosine transform for blocks of 32 rows, with loss.
	DWAB              // The same for blocks of 256 rows.
	HTJ2K256
	HTJ2K32
	LJ2K
	ZSTD
	compressionEnd
)

// names has the name of each method.
var names = [compressionEnd]string{"none", "rle", "zips", "zip", "piz", "pxr24", "b44", "b44a", "dwaa", "dwab", "htj2k256", "htj2k32",
	"lj2k", "zstd"}

// String returns the name of the method.
func (c Compression) String() string {
	if c < compressionEnd {
		return names[c]
	}
	return fmt.Sprintf("Compression(%d)", uint8(c))
}

// rows returns the number of rows in a chunk.
func (c Compression) rows() int {
	switch c {
	case ZIP, PXR24:
		return 16
	case PIZ, B44, B44A, DWAA, HTJ2K32:
		return 32
	case DWAB, HTJ2K256, LJ2K:
		return 256
	}
	return 1
}

// codec compresses the samples of a chunk. It has buffers, thus only one goroutine can use it.
type codec interface {
	// compress returns the compressed form of the interleaved samples. The result is correct until the next call. It is nil
	// if the samples cannot become smaller.
	compress(l *layout, src []byte) []byte
	// decompress calculates the interleaved samples. The length of dst is the size of the layout.
	decompress(l *layout, dst, src []byte) error
}

// newCodec returns the functions for a method, or nil if the module does not have it.
//
// Parameters:
//   - c: the method.
//   - o: the options of the writer. The value nil is sufficient for a reader.
func newCodec(c Compression, o *EncodeOptions) codec {
	level := float32(defaultDWALevel)
	if o != nil && o.DWALevel != 0 {
		level = max(o.DWALevel, 0)
	}
	switch c {
	case RLE:
		return &rleCodec{}
	case ZIPS, ZIP:
		return &zipCodec{}
	case PIZ:
		return &pizCodec{}
	case PXR24:
		return &pxr24Codec{}
	case B44, B44A:
		return &b44Codec{flat: c == B44A}
	case DWAA, DWAB:
		return &dwaCodec{level: level}
	}
	return nil
}

// decompress calculates the samples of a chunk. A chunk with the size of its samples is not compressed.
func decompress(c codec, l *layout, dst, src []byte) error {
	if len(src) == len(dst) {
		copy(dst, src)
		return nil
	}
	if c == nil {
		return ErrCorrupt
	}
	return c.decompress(l, dst, src)
}

// resize returns a slice with n elements, and uses the memory of the old slice if it is large enough. The elements can have
// any value.
func resize[T any](s *[]T, n int) []T {
	if cap(*s) < n {
		*s = make([]T, n)
	}
	*s = (*s)[:n]
	return *s
}

// deflater compresses and expands bytes with the method Deflate and keeps its buffers.
type deflater struct {
	out    bytes.Buffer
	writer *zlib.Writer
	in     bytes.Reader
	reader io.ReadCloser
}

// deflate adds the compressed form of the bytes to the output buffer.
func (d *deflater) deflate(src []byte) {
	if d.writer == nil {
		d.writer = zlib.NewWriter(&d.out)
	} else {
		d.writer.Reset(&d.out)
	}
	// A bytes.Buffer never returns an error.
	d.writer.Write(src)
	d.writer.Close()
}

// inflate expands bytes.
//
// It returns the number of bytes that it wrote. It is an error if dst is too small, or if src has more data after the end.
func (d *deflater) inflate(dst, src []byte) (int, error) {
	d.in.Reset(src)
	var err error
	if d.reader == nil {
		d.reader, err = zlib.NewReader(&d.in)
	} else {
		err = d.reader.(zlib.Resetter).Reset(&d.in, nil)
	}
	if err != nil {
		return 0, ErrCorrupt
	}
	n := 0
	for err == nil {
		if n < len(dst) {
			var more int
			more, err = d.reader.Read(dst[n:])
			n += more
			continue
		}
		// Read the end of the stream, which makes sure that the checksum is correct.
		var rest [1]byte
		var more int
		if more, err = d.reader.Read(rest[:]); more != 0 {
			return n, ErrCorrupt
		}
	}
	if err != io.EOF || d.in.Len() != 0 {
		return n, ErrCorrupt
	}
	return n, nil
}

// inflateAll expands bytes that must fill dst.
func (d *deflater) inflateAll(dst, src []byte) error {
	n, err := d.inflate(dst, src)
	if err == nil && n != len(dst) {
		err = ErrCorrupt
	}
	return err
}

// predict puts the bytes at even positions before those at odd positions, and replaces each byte with its difference from the byte
// before it. This makes numbers with 16 bits easier to compress.
func predict(dst, src []byte) {
	low, high := dst[:(len(src)+1)/2], dst[(len(src)+1)/2:len(src)]
	for i := range high {
		low[i], high[i] = src[2*i], src[2*i+1]
	}
	if len(low) > len(high) {
		low[len(high)] = src[len(src)-1]
	}
	previous := dst[0]
	for i := 1; i < len(src); i++ {
		dst[i], previous = dst[i]-previous+128, dst[i]
	}
}

// restore is the opposite of [predict]. It changes src.
func restore(dst, src []byte) {
	src = src[:len(dst)]
	previous := src[0]
	for i := 1; i < len(src); i++ {
		previous += src[i] - 128
		src[i] = previous
	}
	low, high := src[:(len(src)+1)/2], src[(len(src)+1)/2:]
	for i, h := range high {
		dst[2*i], dst[2*i+1] = low[i], h
	}
	if len(low) > len(high) {
		dst[len(dst)-1] = low[len(high)]
	}
}
