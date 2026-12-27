package webp

import (
	"fmt"
	"image"
	"io"
)

// AnimationDecoder decodes the frames of an animation and draws them on a canvas.
//
// Origin: src/demux/anim_decode.c.
type AnimationDecoder struct {
	demuxer *Demuxer
	options DecodeOptions
	canvas  []byte // The current picture.
	// disposed is the canvas after the disposal of the previous frame. The next frame starts with it.
	disposed         []byte
	buffer           image.NRGBA
	next             int // The number of the next frame.
	timestamp        int
	previousWasFirst bool // True if the previous frame does not depend on the frames before it.
}

// NewAnimationDecoder opens a file. A file without an animation gives one frame.
//
// Parameters:
//   - data: the file. The decoder keeps the slice, so do not change it.
//   - threads: true to use more than one goroutine.
func NewAnimationDecoder(data []byte, threads bool) (*AnimationDecoder, error) {
	if _, err := GetFeatures(data); err != nil {
		return nil, err
	}
	demuxer, err := NewDemuxer(data)
	if err != nil {
		return nil, err
	}
	size := uint64(demuxer.Width) * uint64(demuxer.Height) * 4
	if size != uint64(int(size)) {
		return nil, fmt.Errorf("%w: the canvas is too large", ErrInvalidData)
	}
	return &AnimationDecoder{
		demuxer: demuxer, options: DecodeOptions{Threads: threads},
		canvas: make([]byte, size), disposed: make([]byte, size),
	}, nil
}

// Demuxer returns the structure of the file, with the size, the frames and the metadata.
func (d *AnimationDecoder) Demuxer() *Demuxer { return d.demuxer }

// Reset goes back to the first frame.
func (d *AnimationDecoder) Reset() {
	d.next, d.timestamp, d.previousWasFirst = 0, 0, false
}

// Next decodes the next frame and returns the complete canvas. The error is io.EOF after the last frame.
//
// The canvas has the bytes R, G, B and A for each pixel, without space between the rows. It is valid until the next
// call. The timestamp is the end of the frame in milliseconds.
func (d *AnimationDecoder) Next() (canvas []byte, timestamp int, err error) {
	if d.next >= len(d.demuxer.Frames) {
		return nil, 0, io.EOF
	}
	frame := &d.demuxer.Frames[d.next]
	var previous Frame
	if d.next > 0 {
		previous = d.demuxer.Frames[d.next-1]
	}
	isFirst := d.isIndependent(frame, &previous)
	if isFirst {
		clear(d.canvas)
	} else {
		copy(d.canvas, d.disposed)
	}
	stride := 4 * d.demuxer.Width
	area := d.canvas[frame.Y*stride+4*frame.X:]
	if err := decodeRGBA(frame.Data, area, stride, &d.options, &d.buffer); err != nil {
		return nil, 0, err
	}
	if !isFirst && frame.Blend == BlendAlpha {
		d.blend(frame, &previous)
	}

	d.next++
	d.timestamp += frame.Duration
	d.previousWasFirst = isFirst
	copy(d.disposed, d.canvas)
	if frame.Dispose == DisposeBackground {
		for y := range frame.Height {
			clear(d.disposed[(frame.Y+y)*stride+4*frame.X:][:4*frame.Width])
		}
	}
	return d.canvas, d.timestamp, nil
}

// isIndependent tells if a frame does not depend on the frames before it.
//
// Parameters:
//   - frame: the frame.
//   - previous: the frame before it.
func (d *AnimationDecoder) isIndependent(frame, previous *Frame) bool {
	if d.next == 0 || (!frame.HasAlpha || frame.Blend == BlendNone) && d.fillsCanvas(frame) {
		return true
	}
	return previous.Dispose == DisposeBackground && (d.fillsCanvas(previous) || d.previousWasFirst)
}

// fillsCanvas tells if a frame has the size of the canvas.
//
// Parameters:
//   - f: the frame.
func (d *AnimationDecoder) fillsCanvas(f *Frame) bool {
	return f.Width == d.demuxer.Width && f.Height == d.demuxer.Height
}

// blend mixes a frame on the canvas with the pixels below it.
//
// Parameters:
//   - frame: the frame.
//   - previous: the frame before it. Its area has no pixels if its disposal is DisposeBackground.
func (d *AnimationDecoder) blend(frame, previous *Frame) {
	for y := frame.Y; y < frame.Y+frame.Height; y++ {
		left, right := frame.X, frame.X+frame.Width
		emptyLeft, emptyRight := previous.X, previous.X+previous.Width
		isOutside := y < previous.Y || y >= previous.Y+previous.Height || left >= emptyRight || right <= emptyLeft
		if previous.Dispose == DisposeNone || isOutside {
			d.blendRow(y, left, right)
			continue
		}
		d.blendRow(y, left, emptyLeft)
		d.blendRow(y, emptyRight, right)
	}
}

// blendRow mixes a part of a row with the pixels below it.
//
// Parameters:
//   - y: the row on the canvas.
//   - left, right: the first pixel, and the pixel after the last one. The range can be empty.
func (d *AnimationDecoder) blendRow(y, left, right int) {
	if left >= right {
		return
	}
	row := 4 * y * d.demuxer.Width
	src, dst := d.canvas[row+4*left:row+4*right], d.disposed[row+4*left:row+4*right]
	for i := 0; i < len(src); i += 4 {
		blendPixel(src[i:i+4:i+4], dst[i:i+4:i+4])
	}
}

// blendPixel puts a pixel above another pixel and writes the result to the first one.
//
// Parameters:
//   - src: the pixel on top, which receives the result.
//   - dst: the pixel below it.
func blendPixel(src, dst []byte) {
	alpha := uint32(src[3])
	switch alpha {
	case 0xff:
		return
	case 0:
		copy(src, dst)
		return
	}
	// The division by 256 is an approximation, the same as in C.
	below := uint32(dst[3]) * (256 - alpha) >> 8
	sum := alpha + below
	scale := (1 << 24) / sum
	for i := range 3 {
		src[i] = byte((uint32(src[i])*alpha + uint32(dst[i])*below) * scale >> 24)
	}
	src[3] = byte(sum)
}
