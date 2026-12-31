// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/base/ftobjs.c of FreeType 2.14.3.

// Package freetype reads font files and draws their glyphs. It is a port of the C library FreeType to Go, and gives
// the same outlines, distances and pictures.
//
// The unit of most distances is 1/64 pixel. The y axis goes up. Scales and matrices have 16 bits after the binary
// point, thus the value 65536 is 1.
package freetype

import (
	"errors"

	"github.com/avsuite-go/imagelibs/freetype/internal/autofit"
	"github.com/avsuite-go/imagelibs/freetype/internal/cff"
	"github.com/avsuite-go/imagelibs/freetype/internal/fixed"
	"github.com/avsuite-go/imagelibs/freetype/internal/font"
	"github.com/avsuite-go/imagelibs/freetype/internal/outline"
	"github.com/avsuite-go/imagelibs/freetype/internal/sfnt"
	"github.com/avsuite-go/imagelibs/freetype/internal/truetype"
	"github.com/avsuite-go/imagelibs/freetype/internal/type1"
)

// These errors tell why a font or a glyph is not usable.
var (
	ErrFormat = font.ErrFormat
	ErrFont   = font.ErrFont
	ErrGlyph  = font.ErrGlyph
	ErrSize   = font.ErrSize
	ErrHints  = font.ErrHints

	// ErrCharmap tells that a font has no character map with the necessary encoding.
	ErrCharmap = errors.New("freetype: the font has no such character map")
)

// One is the number 1 in the format of scales and matrices.
const One = fixed.One

type (
	// Info has the properties of a font that do not depend on the size.
	Info = font.Info
	// SizeMetrics has the properties of a font at a size.
	SizeMetrics = font.SizeMetrics
	// Charmap is a table that connects characters with glyphs.
	Charmap = font.Charmap
	// Encoding is the set of characters of a Charmap.
	Encoding = font.Encoding
	// Name is an entry of the table "name" of a font.
	Name = font.Name
	// OS2 has fields of the table "OS/2" of a font.
	OS2 = font.OS2
	// Vector is a point or a distance.
	Vector = fixed.Vector
	// Matrix is a linear transformation.
	Matrix = fixed.Matrix
)

// These are the encodings of character maps.
var (
	EncodingUnicode       = font.EncodingUnicode
	EncodingSymbol        = font.EncodingSymbol
	EncodingAppleRoman    = font.EncodingAppleRoman
	EncodingSJIS          = font.EncodingSJIS
	EncodingPRC           = font.EncodingPRC
	EncodingBig5          = font.EncodingBig5
	EncodingWansung       = font.EncodingWansung
	EncodingJohab         = font.EncodingJohab
	EncodingAdobeStandard = font.EncodingAdobeStandard
	EncodingAdobeExpert   = font.EncodingAdobeExpert
	EncodingAdobeCustom   = font.EncodingAdobeCustom
	EncodingLatin1        = font.EncodingLatin1
)

// Font is an open font file. Do not use a Font in two goroutines at the same time.
type Font struct {
	driver  font.Driver
	charmap *font.Charmap
	size    font.SizeMetrics
	matrix  fixed.Matrix
	delta   fixed.Vector
	hinter  *autofit.Hinter
}

// Open reads a font. The font uses the slice file, so do not change its contents.
//
// Parameters:
//   - file: the contents of a font file.
//   - index: the number of the font in a collection. The first font is 0.
func Open(file []byte, index int) (*Font, error) {
	driver, err := openDriver(file, index)
	if err != nil {
		return nil, err
	}
	return &Font{driver: driver, charmap: font.UnicodeCharmap(driver.Info().Charmaps), matrix: fixed.Identity}, nil
}

// openDriver finds the format of a font and makes its driver.
func openDriver(file []byte, index int) (font.Driver, error) {
	tables, err := sfnt.Open(file, index)
	switch {
	case err == ErrFormat:
		if t, err := type1.Open(file, index); err != ErrFormat {
			return orNil(t, err)
		}
		return orNil(cff.Open(file, index))
	case err != nil:
		return nil, err
	case tables.FormatTag == sfnt.TagOTTO:
		return orNil(cff.New(tables))
	}
	return orNil(truetype.New(tables))
}

// orNil converts a driver to the interface. The result is nil if there is an error.
func orNil[D font.Driver](d D, err error) (font.Driver, error) {
	if err != nil {
		return nil, err
	}
	return d, nil
}

// Attach reads the metrics of a Type 1 font from a second file. This file has the format AFM or PFM, and has the kerning
// of the font. Select the size again after Attach.
//
// Parameters:
//   - file: the contents of the metrics file.
func (f *Font) Attach(file []byte) error {
	if a, ok := f.driver.(font.Attacher); ok {
		return a.Attach(file)
	}
	return ErrFormat
}

// Info returns the properties of the font. Do not change them.
func (f *Font) Info() *Info { return f.driver.Info() }

// Charmap returns the active character map, or nil.
func (f *Font) Charmap() *Charmap { return f.charmap }

// SetCharmap selects a character map from the list in Info.
func (f *Font) SetCharmap(m *Charmap) { f.charmap = m }

// SelectEncoding selects the best character map with an encoding. If the font has no such map, the active map does not
// change. At the start, the Unicode map is active.
func (f *Font) SelectEncoding(e Encoding) error {
	maps := f.driver.Info().Charmaps
	if e == EncodingUnicode {
		if m := font.UnicodeCharmap(maps); m != nil {
			f.charmap = m
			return nil
		}
		return ErrCharmap
	}
	for _, m := range maps {
		if m.Encoding == e {
			f.charmap = m
			return nil
		}
	}
	return ErrCharmap
}

// GlyphIndex returns the glyph for a character of the active character map. The result is 0 if there is no glyph.
func (f *Font) GlyphIndex(code uint32) int {
	if f.charmap == nil {
		return 0
	}
	if g := f.charmap.Index(code); g < f.driver.Info().Glyphs {
		return g
	}
	return 0
}

// FirstChar returns the first character of the active character map and its glyph. The glyph is 0 if the map is empty.
func (f *Font) FirstChar() (code uint32, glyph int) {
	if g := f.GlyphIndex(0); g != 0 {
		return 0, g
	}
	return f.NextChar(0)
}

// NextChar returns the first character after code and its glyph. The glyph is 0 if there are no more characters.
func (f *Font) NextChar(code uint32) (next uint32, glyph int) {
	if f.charmap == nil {
		return 0, 0
	}
	for {
		code, glyph = f.charmap.Next(code)
		if glyph == 0 {
			return 0, 0
		}
		if glyph < f.driver.Info().Glyphs {
			return code, glyph
		}
	}
}

// GlyphName returns the PostScript name of a glyph, or an empty string.
func (f *Font) GlyphName(glyph int) string {
	if !f.driver.Info().HasNames {
		return ""
	}
	return f.driver.GlyphName(glyph)
}

// SetSize selects the size of the em square.
//
// Parameters:
//   - width, height: the size in 1/64 point. If one of them is 0, both are equal.
//   - xResolution, yResolution: the resolution in dots per inch. If one of them is 0, both are equal. If both are 0,
//     one point is one pixel.
func (f *Font) SetSize(width, height int64, xResolution, yResolution int) (SizeMetrics, error) {
	width, height = sameIfZero(width, height)
	xResolution, yResolution = sameIfZero(xResolution, yResolution)
	if xResolution == 0 {
		xResolution, yResolution = 72, 72
	}
	pixels := func(size int64, resolution int) int64 { return (max(size, 64)*int64(resolution) + 36) / 72 }
	return f.setSize(font.SizeRequest{Width: pixels(width, xResolution), Height: pixels(height, yResolution),
		XResolution: xResolution, YResolution: yResolution})
}

// SetLineSize selects the size at which the distance from the descender to the ascender has a value.
//
// Parameters:
//   - height: the distance in 1/64 pixel.
func (f *Font) SetLineSize(height int64) (SizeMetrics, error) {
	return f.setSize(font.SizeRequest{Height: height, XResolution: 72, YResolution: 72, Line: true})
}

// setSize selects a size.
func (f *Font) setSize(r font.SizeRequest) (SizeMetrics, error) {
	size, err := f.driver.SetSize(r)
	if err != nil {
		return SizeMetrics{}, err
	}
	f.size = size
	return size, nil
}

// sameIfZero replaces a number that is 0 with the other number.
func sameIfZero[T int | int64](a, b T) (T, T) {
	if a == 0 {
		a = b
	}
	if b == 0 {
		b = a
	}
	return a, b
}

// SetTransform sets a transformation for all glyphs that Load gives.
//
// Parameters:
//   - m: the matrix.
//   - delta: the distance after the matrix.
func (f *Font) SetTransform(m Matrix, delta Vector) { f.matrix, f.delta = m, delta }

// SetLineMetrics replaces the ascender, the descender and the height of a line in Info. Select the size again after it.
//
// Parameters:
//   - ascender, descender, height: the distances in font units. They have 16 bits.
func (f *Font) SetLineMetrics(ascender, descender, height int64) {
	i := f.driver.Info()
	i.Ascender, i.Descender, i.Height = int64(int16(ascender)), int64(int16(descender)), int64(int16(height))
}

// Table returns a table of a TrueType or OpenType font, or nil if the font does not have it. Do not change its contents.
//
// Parameters:
//   - tag: the name of the table, which has 4 letters.
func (f *Font) Table(tag string) []byte {
	if t, ok := f.driver.(font.Tables); ok && len(tag) == 4 {
		return t.Table(tag)
	}
	return nil
}

// VariantIndex returns the glyph for a character that a variation selector follows. The result is 0 if there is no such
// glyph. It is necessary that a Unicode character map is active.
func (f *Font) VariantIndex(code, selector uint32) int {
	s, ok := f.driver.(font.Selectors)
	if !ok || f.charmap == nil || f.charmap.Encoding != EncodingUnicode {
		return 0
	}
	glyph, usual := s.Variant(code, selector)
	if usual {
		return f.GlyphIndex(code)
	}
	return glyph
}

// Advance returns the horizontal advance of a glyph without hints, at the current size. The format is 16.16, and the unit
// is the pixel. The function is much faster than Load.
func (f *Font) Advance(glyph int) (int64, error) {
	if glyph < 0 || glyph >= f.driver.Info().Glyphs {
		return 0, ErrGlyph
	}
	const precision = 1024 // from 1/64 pixel to 1/65536 pixel
	if a, ok := f.driver.(font.LinearAdvancer); ok {
		if advance, known := a.LinearAdvance(glyph); known {
			return fixed.Mul(precision*advance, f.size.XScale), nil
		}
	}
	g, err := f.Load(glyph, LoadOptions{NoHinting: true})
	if err != nil {
		return 0, err
	}
	return g.Advance.X * precision, nil
}

// Kerning returns the correction of the distance between two glyphs at the current size, in full pixels.
func (f *Font) Kerning(left, right int) Vector {
	fit := func(distance, scale int64, ppem int) int64 {
		distance = fixed.Mul(distance, scale)
		if ppem < 25 {
			distance = fixed.MulDiv(distance, int64(ppem), 25)
		}
		return fixed.PixRound(distance)
	}
	k := f.driver.Kerning(left, right)
	return Vector{X: fit(k.X, f.size.XScale, f.size.XPPEM), Y: fit(k.Y, f.size.YScale, f.size.YPPEM)}
}

// autoHints tells if the automatic hinter loads the glyphs.
func (f *Font) autoHints(o LoadOptions) bool {
	info := f.driver.Info()
	m := f.matrix
	rightAngle := m.YX == 0 && m.XX != 0 || m.XX == 0 && m.YX != 0
	return !o.Unscaled && !o.NoHinting && !o.NoAutoHint && info.Scalable && !info.Tricky && rightAngle &&
		(o.ForceAutoHint || f.driver.AutoHint(o.Target == TargetLight))
}

// Load loads a glyph.
//
// Parameters:
//   - glyph: the index of the glyph.
//   - o: the options.
func (f *Font) Load(glyph int, o LoadOptions) (*Glyph, error) {
	if f.size.XPPEM == 0 || f.size.YPPEM == 0 {
		o.Unscaled = true
	}
	if o.Unscaled {
		o.NoHinting, o.NoBitmap = true, true
	}
	mode := font.Mode{Unscaled: o.Unscaled, NoHinting: o.NoHinting, NoBitmap: o.NoBitmap, Monochrome: o.Target == TargetMono}
	g := &Glyph{ppem: [2]int64{int64(f.size.XPPEM), int64(f.size.YPPEM)}}
	if err := f.load(glyph, o, mode, &g.Glyph); err != nil {
		return nil, err
	}
	m := &g.Metrics
	g.Advance.X = m.Advance
	if f.driver.Info().Scalable {
		m.LinearAdvance = fixed.MulDiv(m.LinearAdvance, f.size.XScale, 64)
		m.LinearVertAdvance = fixed.MulDiv(m.LinearVertAdvance, f.size.YScale, 64)
	}
	if f.matrix != fixed.Identity {
		g.Outline.Transform(&f.matrix)
		g.Advance = g.Advance.Transform(&f.matrix)
	}
	g.Outline.Translate(f.delta)
	return g, nil
}

// load loads a glyph without the transformation.
//
// Parameters:
//   - glyph: the index of the glyph.
//   - o: the options.
//   - mode: the options for the driver.
//   - g: receives the glyph.
func (f *Font) load(glyph int, o LoadOptions, mode font.Mode, g *font.Glyph) error {
	if f.autoHints(o) {
		if mode.OnlyBitmap = true; !mode.NoBitmap && f.driver.Load(glyph, mode, g) == nil {
			return nil
		}
		if f.hinter == nil {
			f.hinter = autofit.New(f.driver)
		}
		g.Reset()
		return f.hinter.Load(glyph, hinterTarget[o.Target], &f.size, g)
	}
	if err := f.driver.Load(glyph, mode, g); err != nil || g.Bitmap != nil {
		return err
	}
	if err := g.Outline.Check(); err != nil {
		return err
	}
	if !mode.NoHinting {
		fitMetrics(&g.Metrics)
	}
	return nil
}

// fitMetrics rounds the metrics of a glyph to full pixels.
func fitMetrics(m *font.Metrics) {
	box := outline.Box{XMin: fixed.PixFloor(m.BearingX), YMin: fixed.PixFloor(m.BearingY - m.Height),
		XMax: fixed.PixCeil(m.BearingX + m.Width), YMax: fixed.PixCeil(m.BearingY)}
	m.SetBox(box)
	m.VertBearingX, m.VertBearingY = fixed.PixFloor(m.VertBearingX), fixed.PixFloor(m.VertBearingY)
	m.Advance, m.VertAdvance = fixed.PixRound(m.Advance), fixed.PixRound(m.VertAdvance)
}
