// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) Contributors to the OpenEXR Project.
//
// Ported from OpenEXR 3.5.5: src/lib/OpenEXR/ImfHeader.cpp, src/lib/OpenEXR/ImfOutputFile.cpp

package openexr

import (
	"encoding/binary"
	"io"
	"runtime"
	"slices"
	"sync"
)

// EncodeOptions has the options of the writer.
type EncodeOptions struct {
	// DWALevel is the loss of the methods [DWAA] and [DWAB]. The value 0 selects the usual value, 45. A negative number
	// selects the smallest loss.
	DWALevel float32
	// Goroutines is the number of goroutines. The value 0 uses all processors.
	Goroutines int
}

// Encode writes a file with one part and scan lines.
//
// Parameters:
//   - w: receives the file.
//   - h: the description. The function ignores the name, the tiles and the order of the lines.
//   - o: the options, or nil.
//   - fill: puts the samples into a chunk. The function [Chunk.Row] gives the memory for a row. More than one goroutine can call
//     the function at the same time, for different chunks.
func Encode(w io.Writer, h *Header, o *EncodeOptions, fill func(c *Chunk) error) error {
	if o == nil {
		o = &EncodeOptions{}
	}
	header := *h
	header.Storage, header.LineOrder, header.Tiles = ScanLines, IncreasingY, nil
	header.Channels = nil
	for _, c := range h.Channels {
		c.XSampling, c.YSampling = max(c.XSampling, 1), max(c.YSampling, 1)
		if len(c.Name) > longName || !header.addChannel(c) {
			return ErrInvalid
		}
	}
	if header.check(&Options{}) != nil {
		return ErrInvalid
	}
	if h.Compression != None && newCodec(h.Compression, o) == nil {
		return ErrUnsupported
	}

	flags := uint32(version)
	if header.hasLongName() {
		flags |= flagLongName
	}
	out := binary.LittleEndian.AppendUint32(nil, magic)
	out = header.append(binary.LittleEndian.AppendUint32(out, flags))

	chunks, err := encodeChunks(&header, o, fill)
	if err != nil {
		return err
	}
	position := uint64(len(out) + 8*len(chunks))
	for _, c := range chunks {
		out = binary.LittleEndian.AppendUint64(out, position)
		position += uint64(len(c))
	}
	if _, err := w.Write(out); err != nil {
		return err
	}
	for _, c := range chunks {
		if _, err := w.Write(c); err != nil {
			return err
		}
	}
	return nil
}

// encodeChunks compresses the chunks with some goroutines. The parameters are those of [Encode].
func encodeChunks(h *Header, o *EncodeOptions, fill func(c *Chunk) error) ([][]byte, error) {
	rows := h.Compression.rows()
	width, height := h.DataWindow.Width(), h.DataWindow.Height()
	chunks := make([][]byte, (height+rows-1)/rows)
	count := o.Goroutines
	if count <= 0 {
		count = runtime.GOMAXPROCS(0)
	}
	count = min(count, len(chunks))

	errors := make([]error, count)
	var group sync.WaitGroup
	for worker := range count {
		group.Go(func() {
			method := newCodec(h.Compression, o)
			var c Chunk
			for i := worker; i < len(chunks); i += count {
				y := i * rows
				c.place(h, 0, y, width, min(rows, height-y))
				c.Data = slices.Grow(c.Data[:0], c.layout.size)[:c.layout.size]
				clear(c.Data)
				if err := fill(&c); err != nil {
					errors[worker] = err
					return
				}
				chunks[i] = encodeChunk(method, h.DataWindow.MinY+y, &c)
			}
		})
	}
	group.Wait()
	for _, err := range errors {
		if err != nil {
			return nil, err
		}
	}
	return chunks, nil
}

// encodeChunk returns the bytes of a chunk. The samples stay as they are if the compressed form is not smaller.
//
// Parameters:
//   - method: the compression, or nil.
//   - y: the number of the first row.
func encodeChunk(method codec, y int, c *Chunk) []byte {
	data := c.Data
	if method != nil && len(data) > 0 {
		if packed := method.compress(c.layout, data); len(packed) < len(data) {
			data = packed
		}
	}
	out := make([]byte, 0, 8+len(data))
	out = binary.LittleEndian.AppendUint32(out, uint32(y))
	out = binary.LittleEndian.AppendUint32(out, uint32(len(data)))
	return append(out, data...)
}
