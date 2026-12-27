// Ported to Go from libjpeg-turbo 3.2.2: src/jdcolor.c
//
// Copyright (C) 1991-1997, Thomas G. Lane.
// Modified 2011 by Guido Vollbeding.
// Copyright 2009 Pierre Ossman <ossman@cendio.se> for Cendio AB
// Copyright (C) 2009, 2011-2012, 2014-2015, 2022, 2024-2025, D. R. Commander.
// Copyright (C) 2013, Linaro Limited.
// Go port: Copyright (C) 2026, the imagelibs authors. This file is an altered version of the originals.
// For conditions of distribution and use, see the LICENSE file.

package jpeg

const (
	colorBits = 16                   // number of fraction bits of the color constants
	colorHalf = 1 << (colorBits - 1) // 0.5 for rounding
)

// The factors of the conversion from YCbCr to RGB as multiples of 1/65536.
const (
	crToR = 91881  // 1.40200
	cbToB = 116130 // 1.77200
	crToG = 46802  // 0.71414
	cbToG = 22554  // 0.34414
)

// The factors of the luminance as multiples of 1/65536.
const (
	rToY = 19595 // 0.29900
	gToY = 38470 // 0.58700
	bToY = 7471  // 0.11400
)

// colorConverter changes separate rows of components to pixels.
type colorConverter[S sample] interface {
	// convert writes one row.
	//
	// Parameters: dst gets the pixels; src holds the rows of the components. They can be longer than necessary.
	convert(dst []S, src [][]S)
}

// newColorConverter selects the conversion. It also marks the components that are not necessary.
//
// Parameters: from is the color space of the file; out is the format of the output; comps are the components.
func newColorConverter[S sample](from ColorSpace, out *OutputFormat, comps []component) (colorConverter[S], error) {
	base := colorBase{max: 1<<out.Precision - 1, center: 1 << (out.Precision - 1)}
	to := out.ColorSpace
	switch {
	case to == ColorGray && (from == ColorGray || from == ColorYCbCr):
		for i := range comps[1:] {
			comps[i+1].needed = false // the luminance is sufficient
		}
		return interleaver[S]{}, nil
	case to == from:
		return interleaver[S]{}, nil
	case to == ColorGray && from == ColorRGB:
		return rgbToGray[S]{}, nil
	case to == ColorRGB && from == ColorGray:
		return grayToRGB[S]{}, nil
	case to == ColorRGB && from == ColorYCbCr:
		return &yccToRGB[S]{base}, nil
	case to == ColorCMYK && from == ColorYCCK:
		return &ycckToCMYK[S]{base}, nil
	}
	return nil, usageErrorf("no conversion from %v to %v", from, to)
}

// colorBase holds the values that depend on the sample precision.
type colorBase struct {
	max, center int
}

// clamp limits a value to the range of a sample.
//
// Parameters: v is the value.
func (b *colorBase) clamp(v int) int { return min(max(v, 0), b.max) }

// interleaver joins the components without a conversion.
type interleaver[S sample] struct{}

// convert implements colorConverter.
func (interleaver[S]) convert(dst []S, src [][]S) {
	n := 0
	for _, row := range src {
		if row != nil {
			n++
		}
	}
	if n == 1 {
		copy(dst, src[0])
		return
	}
	for i, row := range src {
		row = row[:len(dst)/n]
		for x, s := range row {
			dst[x*n+i] = s
		}
	}
}

// rgbToGray calculates the luminance.
type rgbToGray[S sample] struct{}

// convert implements colorConverter.
func (rgbToGray[S]) convert(dst []S, src [][]S) {
	r, g, b := src[0][:len(dst)], src[1][:len(dst)], src[2][:len(dst)]
	for x := range dst {
		dst[x] = S((int(r[x])*rToY + int(g[x])*gToY + int(b[x])*bToY + colorHalf) >> colorBits)
	}
}

// grayToRGB repeats the gray value.
type grayToRGB[S sample] struct{}

// convert implements colorConverter.
func (grayToRGB[S]) convert(dst []S, src [][]S) {
	for x, s := range src[0][:len(dst)/3] {
		p := dst[x*3:][:3]
		p[0], p[1], p[2] = s, s, s
	}
}

// yccToRGB converts YCbCr to RGB.
type yccToRGB[S sample] struct{ colorBase }

// convert implements colorConverter.
func (c *yccToRGB[S]) convert(dst []S, src [][]S) {
	n := len(dst) / 3
	done := yccRowToRGB(dst, src[0][:n], src[1][:n], src[2][:n])
	yccPixels(&c.colorBase, dst[done*3:], src[0][done:n], src[1][done:n], src[2][done:n], 3, 0)
}

// yccPixels is the general conversion from YCbCr to RGB or CMY.
//
// Parameters: base holds the limits; dst gets the pixels; y, cb and cr are the components; step is the number of
// samples for each pixel; invert is 0 for RGB, or the largest sample value for CMY.
func yccPixels[S sample](base *colorBase, dst []S, y, cb, cr []S, step, invert int) {
	cb, cr = cb[:len(y)], cr[:len(y)]
	for x := range y {
		l, b, r := int(y[x]), int(cb[x])-base.center, int(cr[x])-base.center
		red := base.clamp(l + (r*crToR+colorHalf)>>colorBits)
		green := base.clamp(l + (colorHalf-b*cbToG-r*crToG)>>colorBits)
		blue := base.clamp(l + (b*cbToB+colorHalf)>>colorBits)
		p := dst[x*step:][:3]
		p[0], p[1], p[2] = S(red^invert), S(green^invert), S(blue^invert)
	}
}

// ycckToCMYK converts YCCK to CMYK. The black component does not change.
type ycckToCMYK[S sample] struct{ colorBase }

// convert implements colorConverter.
func (c *ycckToCMYK[S]) convert(dst []S, src [][]S) {
	n := len(dst) / 4
	yccPixels(&c.colorBase, dst, src[0][:n], src[1][:n], src[2][:n], 4, c.max)
	for x, k := range src[3][:n] {
		dst[x*4+3] = k
	}
}
