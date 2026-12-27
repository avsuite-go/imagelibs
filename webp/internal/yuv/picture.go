// Package yuv converts pictures between RGB and the planes of the format VP8. The planes have the color space of BT.601,
// and one value of U and V for each 2x2 pixels.
//
// Ported from libwebp 1.6.0: src/enc/picture_{csp,tools}_enc.c, src/dsp/{yuv.h,upsampling.c}, src/utils/random_utils.c
// and sharpyuv. The result is equal.
// Copyright 2010-2022 Google Inc. All Rights Reserved.
package yuv

import "slices"

// Picture has the planes of a picture. It has the same fields as webp.Planes.
type Picture struct {
	Width, Height              int
	Y, U, V                    []byte
	A                          []byte // The alpha values, or nil for a picture without them.
	YStride, UVStride, AStride int    // The number of bytes from one row to the next.
}

// newPicture makes a picture with space for the planes.
//
// Parameters:
//   - width, height: the size.
//   - hasAlpha: true for a picture with alpha values.
func newPicture(width, height int, hasAlpha bool) *Picture {
	p := &Picture{Width: width, Height: height, YStride: width, UVStride: (width + 1) / 2}
	uvSize := p.UVStride * ((height + 1) / 2)
	p.Y, p.U, p.V = make([]byte, width*height), make([]byte, uvSize), make([]byte, uvSize)
	if hasAlpha {
		p.A, p.AStride = make([]byte, width*height), width
	}
	return p
}

// HasTransparency tells if the picture has a pixel that is not opaque.
func (p *Picture) HasTransparency() bool {
	if p.A == nil {
		return false
	}
	for y := range p.Height {
		if slices.ContainsFunc(p.A[y*p.AStride:][:p.Width], func(a byte) bool { return a != 0xff }) {
			return true
		}
	}
	return false
}

// Simplify returns a picture that needs less space, because its transparent areas have only one color.
func (p *Picture) Simplify() *Picture {
	if !p.HasTransparency() {
		return p
	}
	clone := *p
	clone.Y, clone.U, clone.V = slices.Clone(p.Y), slices.Clone(p.U), slices.Clone(p.V)
	const size = 8
	for y := 0; y < p.Height; y += size {
		var color [3]byte
		isFirst := true
		for x := 0; x < p.Width; x += size {
			luma, chroma := y*p.YStride+x, y/2*p.UVStride+x/2
			width, height := min(size, p.Width-x), min(size, p.Height-y)
			isTransparent := clone.smoothLuma(x, y, width, height)
			if !isTransparent || width < size || height < size {
				isFirst = true
				continue
			}
			if isFirst { // The next transparent areas in this row get the same color.
				color = [3]byte{clone.Y[luma], clone.U[chroma], clone.V[chroma]}
				isFirst = false
			}
			fill(clone.Y[luma:], p.YStride, size, color[0])
			fill(clone.U[chroma:], p.UVStride, size/2, color[1])
			fill(clone.V[chroma:], p.UVStride, size/2, color[2])
		}
	}
	return &clone
}

// smoothLuma gives the average luma of an area to its transparent pixels. It returns true, and changes nothing, if all
// pixels are transparent.
//
// Parameters:
//   - x, y, width, height: the area.
func (p *Picture) smoothLuma(x, y, width, height int) (isTransparent bool) {
	sum, count := 0, 0
	for j := y; j < y+height; j++ {
		alpha, luma := p.A[j*p.AStride+x:][:width], p.Y[j*p.YStride+x:][:width]
		for i, a := range alpha {
			if a != 0 {
				count++
				sum += int(luma[i])
			}
		}
	}
	if count == 0 || count == width*height {
		return count == 0
	}
	average := byte(sum / count)
	for j := y; j < y+height; j++ {
		alpha, luma := p.A[j*p.AStride+x:][:width], p.Y[j*p.YStride+x:][:width]
		for i, a := range alpha {
			if a == 0 {
				luma[i] = average
			}
		}
	}
	return false
}

// fill gives one value to a square.
//
// Parameters:
//   - p: the pixels.
//   - stride: the number of bytes from one row to the next.
//   - size: the width and the height.
//   - v: the value.
func fill(p []byte, stride, size int, v byte) {
	for y := range size {
		row := p[y*stride:][:size]
		for x := range row {
			row[x] = v
		}
	}
}
