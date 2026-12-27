// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) Contributors to the OpenEXR Project.
//
// Ported from OpenEXR 3.5.5: src/lib/OpenEXRCore/internal_coding.h, src/lib/OpenEXRCore/coding.c, src/lib/OpenEXRCore/internal_util.h

package openexr

import "iter"

// PixelType is the type of the samples of a channel.
type PixelType int32

// The types of the samples.
const (
	Uint  PixelType = iota // Integers with 32 bits and no sign.
	HalfT                  // Numbers of the type [Half].
	Float                  // Numbers of the type float32.
)

// Size returns the number of bytes of a sample.
func (t PixelType) Size() int {
	if t == HalfT {
		return 2
	}
	return 4
}

// Channel describes one channel of a part.
type Channel struct {
	Name string
	Type PixelType
	// Linear tells the lossy methods that the values are already equal steps for the eye, such as those of a color difference.
	Linear bool
	// XSampling and YSampling are the distances between the samples. The value 1 is usual. The writer reads 0 as 1.
	XSampling, YSampling int
}

// layout describes the samples of one chunk. A chunk is a part of the picture that is compressed on its own. The samples are
// interleaved: each row has the samples of the first channel, then those of the second channel, and so on.
type layout struct {
	y, width, height int
	channels         []channelLayout
	size             int // The number of bytes of the samples.
}

// channelLayout describes the samples of one channel in a chunk.
type channelLayout struct {
	*Channel
	index         int // The position in the list of channels.
	width, height int // The number of samples, which is smaller than that of the picture for a channel with sampling.
	stride        int // The number of bytes of a row.
	offset        int // The position of the first sample if the channels are not interleaved.
}

// sampledHeight returns the number of rows that have samples.
//
// Parameters:
//   - height: the number of rows.
//   - sampling: the distance between the rows with samples.
//   - y: the number of the first row.
func sampledHeight(height, sampling, y int) int {
	if sampling <= 1 {
		return height
	}
	offset := y % sampling
	if offset < 0 {
		offset = -offset
	} else if offset > 0 {
		offset = sampling - offset
	}
	if height <= offset {
		return 0
	}
	return (height-offset-1)/sampling + 1
}

// sampledWidth returns the number of samples in a row. The first column always has a sample.
func sampledWidth(width, sampling int) int {
	if sampling <= 1 || width == 1 {
		return width
	}
	return width / sampling
}

// newLayout calculates the positions of the samples of a chunk.
func newLayout(channels []Channel, y, width, height int) *layout {
	l := &layout{y: y, width: width, height: height, channels: make([]channelLayout, len(channels))}
	for i := range channels {
		c := &l.channels[i]
		c.Channel, c.index = &channels[i], i
		c.width = sampledWidth(width, c.XSampling)
		c.height = sampledHeight(height, c.YSampling, y)
		c.stride = c.width * c.Type.Size()
		c.offset = l.size
		l.size += c.stride * c.height
	}
	return l
}

// row is one row of one channel in a chunk.
type row struct {
	index int // The number of the row in the channel.
	start int // The position in the interleaved samples.
}

// rows gives each row of each channel in the order of the interleaved samples.
func (l *layout) rows() iter.Seq2[*channelLayout, row] {
	return func(yield func(*channelLayout, row) bool) {
		start := 0
		for y := range l.height {
			for i := range l.channels {
				c := &l.channels[i]
				index := y
				if c.YSampling > 1 {
					if (l.y+y)%c.YSampling != 0 {
						continue
					}
					index /= c.YSampling
				}
				if !yield(c, row{index, start}) {
					return
				}
				start += c.stride
			}
		}
	}
}

// separate copies interleaved samples to one block for each channel.
func (l *layout) separate(dst, src []byte) {
	for c, r := range l.rows() {
		copy(dst[c.offset+r.index*c.stride:][:c.stride], src[r.start:])
	}
}

// interleave is the opposite of [layout.separate].
func (l *layout) interleave(dst, src []byte) {
	for c, r := range l.rows() {
		copy(dst[r.start:][:c.stride], src[c.offset+r.index*c.stride:])
	}
}
