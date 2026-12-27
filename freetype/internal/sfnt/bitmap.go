// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/sfnt/ttsbit.c and src/base/ftobjs.c of FreeType 2.14.3.

package sfnt

import (
	"github.com/avsuite-go/imagelibs/freetype/internal/data"
	"github.com/avsuite-go/imagelibs/freetype/internal/fixed"
	"github.com/avsuite-go/imagelibs/freetype/internal/font"
)

// strike is a set of glyph pictures for one size.
type strike struct {
	xppem, yppem int
	table        data.Bytes // the table with the positions of the pictures
	index, count int        // the position and the number of the ranges in this table
	depth        int        // the number of bits in a pixel
	images       data.Bytes // the table with the pictures
	metrics      font.SizeMetrics
}

// firstTable returns the first table that the font has, or nil.
func (f *Font) firstTable(tags ...string) data.Bytes {
	for _, tag := range tags {
		if t := f.Table(tag); t != nil {
			return t
		}
	}
	return nil
}

// readStrikes finds all sizes for which the font has pictures. It does not read color pictures in the table "sbix".
func (f *Font) readStrikes() {
	const recordSize = 48
	locations := f.firstTable("CBLC", "EBLC", "bloc")
	images := f.firstTable("CBDT", "EBDT", "bdat")
	if len(locations) < 8 || images == nil {
		return
	}
	count := min(int(locations.U32(4)), (len(locations)-8)/recordSize)
	for i := range count {
		r := locations[8+recordSize*i:][:recordSize]
		s := strike{xppem: r.U8(44), yppem: r.U8(45), table: locations, images: images,
			index: int(r.U32(0)), count: int(r.U32(8)), depth: r.U8(46)}
		if s.xppem == 0 || s.yppem == 0 {
			continue
		}
		s.metrics = f.strikeMetrics(r, s.xppem, s.yppem)
		f.strikes = append(f.strikes, s)
	}
}

// strikeMetrics returns the size of the font for a set of pictures.
//
// Parameters:
//   - r: the record in the table with the positions.
//   - xppem, yppem: the size of the em square in pixels.
func (f *Font) strikeMetrics(r data.Bytes, xppem, yppem int) font.SizeMetrics {
	m := font.SizeMetrics{XPPEM: xppem, YPPEM: yppem,
		XScale: fixed.Div(int64(xppem)*64, f.UnitsPerEM), YScale: fixed.Div(int64(yppem)*64, f.UnitsPerEM)}
	ascender, descender, before, after := r.I8(16), r.I8(17), r.I8(24), r.I8(25)
	switch {
	case descender > 0 && after < 0:
		descender = -descender
	case descender == 0 && ascender == 0 && (before != 0 || after != 0):
		ascender, descender = before, after
	case descender == 0 && ascender == 0:
		ascender = yppem
	}
	height := ascender - descender
	if height == 0 {
		height = yppem
		descender = ascender - height
	}
	m.Ascender, m.Descender, m.Height = int64(ascender)*64, int64(descender)*64, int64(height)*64
	m.MaxAdvance = int64(r.I8(22)+r.U8(18)+r.I8(23)) * 64
	return m
}

// SelectSize calculates the size of the font. If the font has pictures for this size, the size changes to the exact size
// of the pictures.
//
// Parameters:
//   - width, height: the size of the em square in 1/64 pixel.
//
// The second result is the number of the set of pictures, or -1. A font without outlines needs such a set.
func (f *Font) SelectSize(width, height int64) (font.SizeMetrics, int, error) {
	size, err := font.NewSize(&f.Info, width, height)
	if width == 0 {
		width = height
	}
	if height == 0 {
		height = width
	}
	for i := range f.strikes {
		s := &f.strikes[i]
		if fixed.PixRound(width) != int64(s.xppem)*64 || fixed.PixRound(height) != int64(s.yppem)*64 {
			continue
		}
		size = s.metrics
		if f.Scalable {
			size.Scale(&f.Info)
		}
		return size, i, nil
	}
	if !f.Scalable {
		return size, -1, font.ErrSize
	}
	return size, -1, err
}

// HasStrikes tells if the font has pictures of glyphs.
func (f *Font) HasStrikes() bool { return len(f.strikes) > 0 }

// bitmapMetrics has the size and the position of a picture. The unit is the pixel.
type bitmapMetrics struct {
	width, height                         int
	horiX, horiY, horiAdvance             int
	vertX, vertY, vertAdvance, recordSize int
}

// readBitmapMetrics reads a metrics record.
//
// Parameters:
//   - b: the record.
//   - big: the record has metrics for vertical text.
func readBitmapMetrics(b data.Bytes, big bool) (m bitmapMetrics, ok bool) {
	m = bitmapMetrics{height: b.U8(0), width: b.U8(1), horiX: b.I8(2), horiY: b.I8(3), horiAdvance: b.U8(4), recordSize: 5}
	if big {
		m.vertX, m.vertY, m.vertAdvance, m.recordSize = b.I8(5), b.I8(6), b.U8(7), 8
	}
	return m, b.Has(0, m.recordSize)
}

// bitmapDecoder reads the picture of one glyph.
type bitmapDecoder struct {
	*strike
	metrics bitmapMetrics
	known   bool // the metrics are known
	bitmap  *font.Bitmap
}

// imageRange is the position of a picture in the table with the pictures.
type imageRange struct{ format, start, size int }

// locate finds the picture of a glyph. The result is false if the glyph has no picture.
func (d *bitmapDecoder) locate(g int) (r imageRange, ok bool) {
	array := d.table.From(d.index)
	for i := range d.count {
		p := 8 * i
		if !array.Has(p, 8) {
			return r, false
		}
		first, last := array.U16(p), array.U16(p+2)
		if g < first || g > last {
			continue
		}
		sub := array.From(int(array.U32(p + 4)))
		if !sub.Has(0, 8) {
			return r, false
		}
		r.format = sub.U16(2)
		start, end, ok := d.locateInRange(sub.U16(0), sub[8:], g-first, g)
		r.start, r.size = int(sub.U32(4))+start, end-start
		return r, ok && r.size > 0
	}
	return r, false
}

// locateInRange finds the start and the end of a picture in a range of glyphs.
//
// Parameters:
//   - format: the format of the range.
//   - b: the data of the range.
//   - i: the index of the glyph in the range.
//   - g: the glyph.
func (d *bitmapDecoder) locateInRange(format int, b data.Bytes, i, g int) (start, end int, ok bool) {
	switch format {
	case 1:
		return int(b.U32(4 * i)), int(b.U32(4*i + 4)), b.Has(4*i, 8)
	case 3:
		return b.U16(2 * i), b.U16(2*i + 2), b.Has(2*i, 4)
	case 4:
		for n := range min(int(b.U32(0)), len(b)/4) {
			if p := 4 + 4*n; b.U16(p) == g {
				return b.U16(p + 2), b.U16(p + 6), b.Has(p, 8)
			}
		}
		return 0, 0, false
	case 2, 5, 19:
		// All pictures have the same size.
		size := int(b.U32(0))
		d.metrics, d.known = readBitmapMetrics(b.From(4), true)
		if format == 2 {
			return size * i, size*i + size, d.known
		}
		for n := range min(int(b.U32(12)), len(b)/2) {
			if p := 16 + 2*n; b.Has(p, 2) && b.U16(p) == g {
				return size * n, size*n + size, d.known
			}
		}
	}
	return 0, 0, false
}

// load draws the picture of a glyph.
//
// Parameters:
//   - g: the glyph.
//   - x, y: the position in the bitmap.
//   - depth: the number of glyphs that contain this glyph.
func (d *bitmapDecoder) load(g, x, y, depth int) bool {
	r, ok := d.locate(g)
	if !ok || depth > 100 {
		return false
	}
	b := d.images.Slice(r.start, r.size)
	if b == nil {
		return false
	}
	switch r.format {
	case 1, 2, 8:
		d.metrics, d.known = readBitmapMetrics(b, false)
		b = b.From(d.metrics.recordSize)
	case 6, 7, 9:
		d.metrics, d.known = readBitmapMetrics(b, true)
		b = b.From(d.metrics.recordSize)
	}
	if !d.known || d.depth != 1 && d.depth != 2 && d.depth != 4 && d.depth != 8 {
		return false
	}
	if d.bitmap == nil {
		m := d.metrics
		d.bitmap = &font.Bitmap{Width: m.width, Height: m.height, Levels: 1 << d.depth, Pix: make([]byte, m.width*m.height)}
	}
	rowBits := d.metrics.width * d.depth
	switch r.format {
	case 1, 6:
		return d.draw(b, x, y, (rowBits+7)&^7)
	case 2, 5, 7:
		// Some fonts fill the last byte of each row, although this is not correct for these formats.
		if bytes := d.metrics.height * ((d.metrics.width + 7) / 8); r.format != 5 && bytes == len(b) &&
			(d.metrics.width*d.metrics.height+7)/8 < bytes {
			rowBits = (rowBits + 7) &^ 7
		}
		return d.draw(b, x, y, rowBits)
	case 8:
		return d.compound(b.From(1), x, y, depth)
	case 9:
		return d.compound(b, x, y, depth)
	}
	return false
}

// draw copies the pixels of a picture.
//
// Parameters:
//   - b: the pixels.
//   - x, y: the position in the bitmap.
//   - rowBits: the number of bits from one row to the next.
func (d *bitmapDecoder) draw(b data.Bytes, x, y, rowBits int) bool {
	m := d.metrics
	if x < 0 || y < 0 || x+m.width > d.bitmap.Width || y+m.height > d.bitmap.Height || (rowBits*m.height+7)/8 > len(b) {
		return false
	}
	mask := byte(1<<d.depth - 1)
	for row := range m.height {
		dst := d.bitmap.Pix[(y+row)*d.bitmap.Width+x:][:m.width]
		bit := row * rowBits
		for i := range dst {
			dst[i] |= b[bit/8] >> (8 - d.depth - bit%8) & mask
			bit += d.depth
		}
	}
	return true
}

// compound draws a picture that consists of other pictures.
//
// Parameters:
//   - b: the list of the parts.
//   - x, y: the position in the bitmap.
//   - depth: the number of glyphs that contain this glyph.
func (d *bitmapDecoder) compound(b data.Bytes, x, y, depth int) bool {
	metrics := d.metrics
	count := b.U16(0)
	if !b.Has(2, 4*count) {
		return false
	}
	for i := range count {
		p := 2 + 4*i
		if !d.load(b.U16(p), x+b.I8(p+2), y+b.I8(p+3), depth+1) {
			return false
		}
	}
	d.metrics = metrics
	d.metrics.width, d.metrics.height = d.bitmap.Width, d.bitmap.Height
	return true
}

// LoadBitmap loads the picture of a glyph. The result is false if the font has no picture for this glyph.
//
// Parameters:
//   - set: the number of the set of pictures, from SelectSize.
//   - g: the glyph.
//   - vertical: use the position for vertical text.
//   - glyph: receives the picture and the metrics.
func (f *Font) LoadBitmap(set, g int, vertical bool, glyph *font.Glyph) bool {
	d := bitmapDecoder{strike: &f.strikes[set]}
	if !d.load(g, 0, 0, 0) {
		return false
	}
	m := &d.metrics
	glyph.Metrics = font.Metrics{
		Width: int64(m.width) * 64, Height: int64(m.height) * 64,
		BearingX: int64(m.horiX) * 64, BearingY: int64(m.horiY) * 64, Advance: int64(m.horiAdvance) * 64,
		VertBearingX: int64(m.vertX) * 64, VertBearingY: int64(m.vertY) * 64, VertAdvance: int64(m.vertAdvance) * 64,
	}
	glyph.Bitmap = d.bitmap
	d.bitmap.Left, d.bitmap.Top = m.horiX, m.horiY
	if vertical {
		d.bitmap.Left, d.bitmap.Top = m.vertX, m.vertY
	}
	return true
}
