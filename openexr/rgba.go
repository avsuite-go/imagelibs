// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) Contributors to the OpenEXR Project.
//
// Ported from OpenEXR 3.5.5: src/lib/OpenEXR/ImfRgbaFile.cpp, src/lib/OpenEXR/ImfRgbaYca.cpp

package openexr

import "io"

// RGBA is a pixel with linear values. The value 1 is white.
type RGBA struct{ R, G, B, A Half }

// ColorChannels selects the channels that [EncodeRGBA] writes.
type ColorChannels uint8

// The channels. Y is the brightness. C is two color differences with a quarter of the pixels.
const (
	WriteR ColorChannels = 1 << iota
	WriteG
	WriteB
	WriteA
	WriteY
	WriteC
	WriteRGB  = WriteR | WriteG | WriteB
	WriteRGBA = WriteRGB | WriteA
	WriteYC   = WriteY | WriteC
	WriteYA   = WriteY | WriteA
	WriteYCA  = WriteYC | WriteA
)

const (
	filterRadius = 13 // The number of neighbors on each side for a color difference.
	roundLuma    = 7  // The number of bits that stay in the fraction of the brightness.
	roundChroma  = 5  // The number of bits that stay in the fraction of a color difference.
)

// The parts of red, green and blue in the brightness, for the colors of the standard Rec. 709.
const (
	lumaRed   float32 = 0.212639004
	lumaGreen float32 = 0.715168715
	lumaBlue  float32 = 0.0721922889
)

// channels returns the description of the channels.
func (c ColorChannels) channels() []Channel {
	list := []struct {
		bit     ColorChannels
		channel Channel
	}{
		{WriteR, Channel{Name: "R", Type: HalfT}},
		{WriteG, Channel{Name: "G", Type: HalfT}},
		{WriteB, Channel{Name: "B", Type: HalfT}},
		{WriteA, Channel{Name: "A", Type: HalfT}},
		{WriteY, Channel{Name: "Y", Type: HalfT}},
		{WriteC, Channel{Name: "RY", Type: HalfT, Linear: true, XSampling: 2, YSampling: 2}},
		{WriteC, Channel{Name: "BY", Type: HalfT, Linear: true, XSampling: 2, YSampling: 2}},
	}
	if c&(WriteY|WriteC) != 0 {
		c &^= WriteRGB
	}
	var channels []Channel
	for _, e := range list {
		if c&e.bit != 0 {
			channels = append(channels, e.channel)
		}
	}
	return channels
}

// EncodeRGBA writes a picture. The channels have the type [HalfT].
//
// Parameters:
//   - w: receives the file.
//   - pixels: the rows of the picture, one after the other.
//   - width: the number of columns.
//   - channels: the channels to write. The width and the height must be even if C is one of them.
//   - compression: the method.
//   - o: the options, or nil.
func EncodeRGBA(w io.Writer, pixels []RGBA, width int, channels ColorChannels, compression Compression, o *EncodeOptions) error {
	if width <= 0 || len(pixels) == 0 || len(pixels)%width != 0 {
		return ErrInvalid
	}
	height := len(pixels) / width
	h := NewHeader(width, height, channels.channels()...)
	h.Compression = compression
	if channels&WriteC != 0 && (width%2 != 0 || height%2 != 0) {
		return ErrInvalid
	}
	if channels&(WriteY|WriteC) != 0 {
		pixels = toLumaChroma(pixels, width, channels)
	}
	return Encode(w, h, o, func(c *Chunk) error {
		for y := range c.Height {
			row := pixels[(c.Y+y)*width:][:width]
			for i := range c.layout.channels {
				ch := &c.layout.channels[i]
				b := c.Row(i, y)
				if b == nil {
					continue
				}
				value := component(ch.Name)
				for x := range ch.width {
					putHalf(b[2*x:], *value(&row[x*ch.XSampling]))
				}
			}
		}
		return nil
	})
}

// component returns the function that finds the value of a channel in a pixel. The function [toLumaChroma] puts the brightness in G and
// the color differences in R and B.
func component(name string) func(p *RGBA) *Half {
	switch name {
	case "R", "RY":
		return func(p *RGBA) *Half { return &p.R }
	case "B", "BY":
		return func(p *RGBA) *Half { return &p.B }
	case "A":
		return func(p *RGBA) *Half { return &p.A }
	}
	return func(p *RGBA) *Half { return &p.G }
}

// toLumaChroma changes the pixels to a brightness and two color differences.
//
// Parameters:
//   - pixels, width: the picture. The function does not change it.
//   - channels: the channels that the file will have.
func toLumaChroma(pixels []RGBA, width int, channels ColorChannels) []RGBA {
	out := make([]RGBA, len(pixels))
	for i, p := range pixels {
		out[i] = lumaChroma(p)
	}
	if channels&WriteC == 0 {
		return out
	}
	height := len(pixels) / width
	horizontal := make([]RGBA, len(pixels))
	for y := range height {
		row := out[y*width:][:width]
		for x := range width {
			p := row[x]
			if x%2 == 0 {
				p.R, p.B = decimate(row, x, 1, width)
			}
			horizontal[y*width+x] = p
		}
	}
	// The C library filters the rows only if the picture has at least 13 rows.
	for y := range height {
		for x := range width {
			p := horizontal[y*width+x]
			if x%2 == 0 && y%2 == 0 {
				if height >= filterRadius {
					p.R, p.B = decimate(horizontal[x:], y, width, height)
				}
				if channels&WriteY != 0 {
					p.R, p.B = p.R.round(roundChroma), p.B.round(roundChroma)
				}
			}
			if channels&WriteY != 0 {
				p.G = p.G.round(roundLuma)
			}
			out[y*width+x] = p
		}
	}
	return out
}

// lumaChroma returns the brightness in G and the color differences in R and B. Negative values, infinity and NaN become zero.
func lumaChroma(p RGBA) RGBA {
	for _, v := range []*Half{&p.R, &p.G, &p.B} {
		if !v.isFinite() || *v&halfSign != 0 && *v != halfSign {
			*v = 0
		}
	}
	r, g, b := p.R.Float32(), p.G.Float32(), p.B.Float32()
	if r == g && g == b {
		return RGBA{0, p.G, 0, p.A}
	}
	luma := HalfOf(float32(float32(r*lumaRed)+float32(g*lumaGreen)) + float32(b*lumaBlue))
	y := luma.Float32()
	// difference returns the relative difference between a color and the brightness.
	difference := func(v float32) Half {
		d := v - y
		if max(d, -d) < float32(maxHalf*y) {
			return HalfOf(d / y)
		}
		return 0
	}
	return RGBA{difference(r), luma, difference(b), p.A}
}

// decimateFilter has the weights of the neighbors with the distances 13, 11, 9 and so on. The filter keeps the low frequencies. It
// makes a picture with half of the size.
var decimateFilter = [7]float32{0.001064, -0.003771, 0.009801, -0.021586, 0.043978, -0.093067, 0.313659}

// decimate calculates the filter for the two color differences.
//
// Parameters:
//   - pixels: the pixels.
//   - i: the pixel in the middle.
//   - step: the distance between two pixels in the slice.
//   - count: the number of pixels in the row or in the column.
func decimate(pixels []RGBA, i, step, count int) (red, blue Half) {
	// at returns a pixel. The pixels before the first are equal to the first. The pixels after the last are equal to the
	// last but one, because that pixel has a color difference in the file.
	at := func(i int) *RGBA {
		if i < 0 {
			i = 0
		} else if i >= count {
			i = count - 2
		}
		return &pixels[i*step]
	}
	var r, b float32
	add := func(i int, weight float32) {
		p := at(i)
		r += float32(p.R.Float32() * weight)
		b += float32(p.B.Float32() * weight)
	}
	for j, weight := range decimateFilter {
		add(i-filterRadius+2*j, weight)
	}
	add(i, 0.499846)
	for j := range decimateFilter {
		add(i+1+2*j, decimateFilter[6-j])
	}
	return HalfOf(r), HalfOf(b)
}
