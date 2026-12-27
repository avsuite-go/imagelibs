// Copyright (c) 2002-2014, Universite catholique de Louvain (UCL), Belgium
// Copyright (c) 2002-2014, Professor Benoit Macq
// Copyright (c) 2001-2003, David Janssens
// Copyright (c) 2002-2003, Yannick Verschueren
// Copyright (c) 2003-2007, Francois-Olivier Devaux
// Copyright (c) 2003-2014, Antonin Descampe
// Copyright (c) 2005, Herve Drolon, FreeImage Team
// Use of this source code is governed by the BSD license in the LICENSE file.
//
// Ported from OpenJPEG 2.5.4: src/lib/openjp2/openjpeg.h, image.c

package openjpeg

import "image"

// ColorSpace tells what the components of a picture mean.
type ColorSpace int

// The color spaces.
const (
	ColorUnspecified ColorSpace = iota // The file does not give a color space.
	ColorSRGB
	ColorGray
	ColorSYCC // sRGB as YCbCr.
	ColorEYCC // e-sRGB as YCbCr.
	ColorCMYK
	ColorUnknown // The file has a color space that is not in this list.
)

// ChannelKind tells how to use a component. The values are the same as in the channel
// definition box of a JP2 file.
type ChannelKind uint16

// The kinds of components.
const (
	ChannelColor              ChannelKind = 0
	ChannelOpacity            ChannelKind = 1
	ChannelPremultipliedAlpha ChannelKind = 2
	ChannelUnspecified        ChannelKind = 65535
)

// Image is a picture. Its components can have different sizes and precisions.
type Image struct {
	// Bounds is the position of the picture on the reference grid. The minimum point
	// is usually (0, 0). It cannot be negative.
	Bounds     image.Rectangle
	Components []Component
	ColorSpace ColorSpace
	ICCProfile []byte // The ICC color profile, or nil.
}

// Component is one plane of samples.
type Component struct {
	// Width and Height are the size in samples.
	Width, Height int
	// DX and DY are the distances between two samples on the reference grid. For
	// 4:2:0 pictures, DX and DY of the chroma components are 2. Zero means 1.
	DX, DY    int
	Precision int  // Number of bits of a sample, from 1 to 31.
	Signed    bool // The samples can be negative.
	Kind      ChannelKind

	Samples []int32
	Stride  int // Distance between two rows in Samples, in samples.
}

// Row gives one row of samples.
//
// Parameters:
//   - y: the row number.
func (c *Component) Row(y int) []int32 { return c.Samples[y*c.Stride:][:c.Width] }

// componentRect gives the position of the samples of a component on its own grid.
//
// Parameters:
//   - bounds: the area on the reference grid.
//   - dx, dy: the distances between two samples.
//   - reduce: number of the highest resolutions to ignore.
func componentRect(bounds rect, dx, dy, reduce int) rect {
	return bounds.ceilDiv(dx, dy).ceilDivPow2(reduce)
}

// ByteLayout tells where the samples of one component are in a slice of bytes. It can
// describe packed pixels and separate planes.
type ByteLayout struct {
	Offset int // Position of the first sample.
	Step   int // Distance between two samples in a row, in bytes.
	Stride int // Distance between two rows, in bytes.
	Size   int // Number of bytes of a sample: 1, 2 or 4.
	// BigEndian is the byte order of samples with 2 or 4 bytes.
	BigEndian bool
}

// check tells if all samples are in the slice.
//
// Parameters:
//   - n: length of the slice.
//   - width, height: number of samples.
func (l *ByteLayout) check(n, width, height int) error {
	if l.Size != 1 && l.Size != 2 && l.Size != 4 {
		return errorf("samples of %d bytes are not supported", l.Size)
	}
	if width == 0 || height == 0 {
		return nil
	}
	if l.Offset < 0 || l.Step < 0 || l.Stride < 0 ||
		l.Offset+(height-1)*l.Stride+(width-1)*l.Step+l.Size > n {
		return errorf("the slice of %d bytes is too small for the picture", n)
	}
	return nil
}

// each calls a function for the position of each byte of the samples.
//
// Parameters:
//   - c: the component.
//   - f: gets a row of the component, the position of its first sample, and the bit
//     position of the bytes. It must do all samples of the row.
func (l *ByteLayout) each(c *Component, f func(row []int32, pos int, shift uint)) {
	for y := range c.Height {
		for i := range l.Size {
			shift := uint(8 * i)
			if l.BigEndian {
				shift = uint(8 * (l.Size - 1 - i))
			}
			f(c.Row(y), l.Offset+y*l.Stride+i, shift)
		}
	}
}

// ReadBytes gets the samples from a slice of bytes. It makes Samples if it is nil. If
// the component is signed, the bytes are numbers in two's complement.
//
// Parameters:
//   - src: the bytes.
//   - l: position of the samples in src.
func (c *Component) ReadBytes(src []byte, l ByteLayout) error {
	if err := l.check(len(src), c.Width, c.Height); err != nil {
		return err
	}
	if c.Samples == nil {
		c.allocate()
	}
	for y := range c.Height {
		clear(c.Row(y))
	}
	l.each(c, func(row []int32, pos int, shift uint) {
		for x := range row {
			row[x] |= int32(src[pos]) << shift
			pos += l.Step
		}
	})
	if unused := uint(32 - 8*l.Size); c.Signed && unused > 0 {
		for y := range c.Height {
			row := c.Row(y)
			for x := range row {
				row[x] = row[x] << unused >> unused
			}
		}
	}
	return nil
}

// WriteBytes puts the samples into a slice of bytes. Bits that are too high for the
// size of the samples in dst are lost.
//
// Parameters:
//   - dst: the bytes.
//   - l: position of the samples in dst.
func (c *Component) WriteBytes(dst []byte, l ByteLayout) error {
	if err := l.check(len(dst), c.Width, c.Height); err != nil {
		return err
	}
	l.each(c, func(row []int32, pos int, shift uint) {
		for _, v := range row {
			dst[pos] = byte(v >> shift)
			pos += l.Step
		}
	})
	return nil
}

// allocate makes the slice of samples. It uses the memory of the old slice if this is
// sufficient.
func (c *Component) allocate() {
	c.Stride = c.Width
	n := c.Width * c.Height
	if cap(c.Samples) >= n {
		c.Samples = c.Samples[:n]
		clear(c.Samples)
	} else {
		c.Samples = make([]int32, n)
	}
}

// plane gives the samples as a plane.
//
// Parameters:
//   - r: position of the samples.
func (c *Component) plane(r rect) plane[int32] { return plane[int32]{c.Samples, c.Stride, r} }
