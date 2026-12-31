// Ported from libass 0.17.5: ass_bitmap.c and c_blend_bitmaps.c.
// Copyright (C) 2006 Evgeniy Stepanov <eugeni.stepanov@gmail.com>
// Copyright (C) 2009-2015 Grigori Goronzy <greg@chown.ath.cx>
// Copyright (C) 2011-2014 Yu Zhuohuang <yuzhuohuang@qq.com>

// Package raster draws outlines, and makes the pictures less sharp.
package raster

import "github.com/avsuite-go/imagelibs/ass/internal/outline"

// MaxSize is the largest number of pixels of a bitmap. The package does not draw a
// larger one, because a damaged script must not use all the memory.
const MaxSize = 1 << 26

// Bitmap is a picture with one byte for each pixel. The byte tells how much of the
// pixel is covered.
type Bitmap struct {
	Left, Top     int // The position of the first pixel.
	Width, Height int
	Pix           []byte // The rows, from top to bottom.
}

// NewBitmap returns an empty bitmap.
//
// Parameters:
//   - left, top: the position of the first pixel.
//   - width, height: the size.
func NewBitmap(left, top, width, height int) *Bitmap {
	return &Bitmap{left, top, width, height, make([]byte, width*height)}
}

// Clone returns an independent copy. The copy of nil is nil.
func (b *Bitmap) Clone() *Bitmap {
	if b == nil {
		return nil
	}
	c := *b
	c.Pix = append([]byte(nil), b.Pix...)
	return &c
}

// row returns a row of the bitmap.
func (b *Bitmap) row(y int) []byte { return b.Pix[y*b.Width:][:b.Width] }

// Overlap calls a function for each row of the area that two bitmaps have in common.
//
// Parameters:
//   - o: the other bitmap.
//   - f: gets the row of b and the row of o. They have the same length.
func (b *Bitmap) Overlap(o *Bitmap, f func(row, other []byte)) {
	left, right := max(b.Left, o.Left), min(b.Left+b.Width, o.Left+o.Width)
	top, bottom := max(b.Top, o.Top), min(b.Top+b.Height, o.Top+o.Height)
	if left >= right {
		return
	}
	for y := top; y < bottom; y++ {
		f(b.row(y - b.Top)[left-b.Left:right-b.Left], o.row(y - o.Top)[left-o.Left:right-o.Left])
	}
}

// Add adds another bitmap.
func (b *Bitmap) Add(o *Bitmap) {
	b.Overlap(o, func(row, other []byte) {
		for x, v := range other {
			row[x] = byte(min(int(row[x])+int(v), 255))
		}
	})
}

// CutOut removes the letters from the bitmap of their edge.
//
// Parameters:
//   - letters: the bitmap of the letters.
func (b *Bitmap) CutOut(letters *Bitmap) {
	b.Overlap(letters, func(row, other []byte) {
		for x, v := range other {
			if row[x] > v {
				row[x] -= v / 2
			} else {
				row[x] = 0
			}
		}
	})
}

// Shift moves the contents by less than one pixel to the right and down.
//
// Parameters:
//   - x, y: the distance in 1/64 pixel, from 0 to 63.
func (b *Bitmap) Shift(x, y int) {
	move := func(from, to *byte, distance int) {
		part := byte(int(*from) * distance >> 6)
		*from -= part
		*to += part
	}
	if x != 0 {
		for i := range b.Height {
			row := b.row(i)
			for j := len(row) - 1; j > 0; j-- {
				move(&row[j-1], &row[j], x)
			}
		}
	}
	if y != 0 {
		for i := b.Height - 1; i > 0; i-- {
			row, previous := b.row(i), b.row(i-1)
			for j := range row {
				move(&previous[j], &row[j], y)
			}
		}
	}
}

// Bounds returns the rectangle of the bitmap in pixels.
func (b *Bitmap) Bounds() outline.Rect {
	return outline.Rect{
		MinX: int32(b.Left), MinY: int32(b.Top), MaxX: int32(b.Left + b.Width), MaxY: int32(b.Top + b.Height),
	}
}
