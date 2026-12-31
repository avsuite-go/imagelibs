// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/base/ftobjs.c and include/freetype/freetype.h of FreeType 2.14.3.

// Package font has the types that all font formats share.
package font

import (
	"errors"

	"github.com/avsuite-go/imagelibs/freetype/internal/data"
	"github.com/avsuite-go/imagelibs/freetype/internal/fixed"
	"github.com/avsuite-go/imagelibs/freetype/internal/outline"
)

// These errors tell why a font or a glyph is not usable.
var (
	ErrFormat = errors.New("freetype: the format of the font is unknown")
	ErrFont   = errors.New("freetype: the font is damaged")
	ErrGlyph  = errors.New("freetype: the font has no such glyph")
	ErrSize   = errors.New("freetype: the size is not possible")
	ErrHints  = errors.New("freetype: the hinting program of the font is not correct")
)

// Encoding is the set of characters of a Charmap. The value is a tag with four letters.
type Encoding uint32

// MakeEncoding makes an Encoding from its tag, which has four letters.
func MakeEncoding(tag string) Encoding {
	return Encoding(tag[0])<<24 | Encoding(tag[1])<<16 | Encoding(tag[2])<<8 | Encoding(tag[3])
}

// These are the encodings of the C library.
var (
	EncodingUnicode       = MakeEncoding("unic")
	EncodingSymbol        = MakeEncoding("symb")
	EncodingAppleRoman    = MakeEncoding("armn")
	EncodingSJIS          = MakeEncoding("sjis")
	EncodingPRC           = MakeEncoding("gb  ")
	EncodingBig5          = MakeEncoding("big5")
	EncodingWansung       = MakeEncoding("wans")
	EncodingJohab         = MakeEncoding("joha")
	EncodingAdobeStandard = MakeEncoding("ADOB")
	EncodingAdobeExpert   = MakeEncoding("ADBE")
	EncodingAdobeCustom   = MakeEncoding("ADBC")
	EncodingLatin1        = MakeEncoding("lat1")
)

// Mapping finds the glyphs of characters.
type Mapping interface {
	// Index returns the glyph for a character, or 0.
	Index(code uint32) int
	// Next returns the first character after code that has a glyph, and its glyph. The glyph is 0 at the end.
	Next(code uint32) (uint32, int)
}

// ByteMap is a Mapping for characters with one byte. It has the glyph for each character.
type ByteMap [256]int

// Index implements the interface Mapping.
func (m *ByteMap) Index(code uint32) int {
	if code < 256 {
		return m[code]
	}
	return 0
}

// Next implements the interface Mapping.
func (m *ByteMap) Next(code uint32) (uint32, int) {
	for code < 255 {
		code++
		if g := m[code]; g != 0 {
			return code, g
		}
	}
	return code, 0
}

// Charmap is a table that connects characters with glyphs.
type Charmap struct {
	Mapping
	Platform, ID int // the platform and the encoding on this platform, as in TrueType fonts
	Encoding     Encoding
	Full         bool // the table can have characters after U+FFFF
}

// Info has the properties of a font that do not depend on the size. The unit of the distances is the font unit.
type Info struct {
	Format                                string
	Family, Style                         string
	Faces, Glyphs                         int
	Bold, Italic                          bool
	FixedWidth                            bool
	Scalable                              bool // the font has outlines
	SFNT                                  bool // the font has TrueType tables
	Tricky                                bool // the font has only correct shapes if its hinting program runs
	Vertical                              bool // the font has metrics for vertical text
	HasKerning                            bool
	HasNames                              bool // the glyphs have names
	UnitsPerEM                            int64
	Box                                   outline.Box
	Ascender, Descender, Height           int64
	MaxAdvance                            int64
	UnderlinePosition, UnderlineThickness int64
	Charmaps                              []*Charmap

	PostScriptName string
	PostScript     bool   // the outlines are of the PostScript type, in the format Type 1 or CFF version 1
	Names          []Name // the table "name"
	OS2            *OS2   // the table "OS/2", or nil
}

// Name is an entry of the table "name".
type Name struct {
	Platform, Encoding, Language, ID int
	Text                             []byte
}

// OS2 has fields of the table "OS/2". The unit of the distances is the font unit.
type OS2 struct {
	Weight                            int // from 1 to 1000
	Selection                         int
	StrikeoutSize, StrikeoutPosition  int64
	Ascender, Descender, LineGap      int64
	WindowsAscender, WindowsDescender int64
}

// SizeRequest is the size that a program needs.
type SizeRequest struct {
	Width, Height            int64 // the unit is 1/64 pixel. If one of them is 0, both are equal.
	XResolution, YResolution int   // the unit is dots per inch. Only hinting programs use the resolutions.
	Line                     bool  // the size is the distance from the descender to the ascender, and not the em square
}

// SizeMetrics has the properties of a font at a size. The scales have the format 16.16. The unit of the distances is
// 1/64 pixel.
type SizeMetrics struct {
	XPPEM, YPPEM                int // the size of the em square in pixels
	XScale, YScale              int64
	Ascender, Descender, Height int64
	MaxAdvance                  int64
}

// Scale fills in the distances for the scales.
func (m *SizeMetrics) Scale(info *Info) {
	m.Ascender = fixed.PixCeil(fixed.Mul(info.Ascender, m.YScale))
	m.Descender = fixed.PixFloor(fixed.Mul(info.Descender, m.YScale))
	m.Height = fixed.PixRound(fixed.Mul(info.Height, m.YScale))
	m.MaxAdvance = fixed.PixRound(fixed.Mul(info.MaxAdvance, m.XScale))
}

// NewSize calculates the properties of a font at a size.
//
// Parameters:
//   - info: the font.
//   - r: the size.
func NewSize(info *Info, r SizeRequest) (SizeMetrics, error) {
	var m SizeMetrics
	width, height, em := r.Width, r.Height, info.UnitsPerEM
	if r.Line {
		em = fixed.Abs(info.Ascender - info.Descender)
	}
	if em == 0 {
		return m, ErrSize
	}
	if width == 0 {
		width = height
	}
	if height == 0 {
		height = width
	}
	m.XScale, m.YScale = fixed.Div(width, em), fixed.Div(height, em)
	if r.Line {
		width, height = fixed.Mul(info.UnitsPerEM, m.XScale), fixed.Mul(info.UnitsPerEM, m.YScale)
	}
	x, y := (width+32)>>6, (height+32)>>6
	if x > 0xFFFF || y > 0xFFFF {
		return m, ErrSize
	}
	m.XPPEM, m.YPPEM = int(x), int(y)
	m.Scale(info)
	return m, nil
}

// Mode tells how to load a glyph.
type Mode struct {
	Unscaled   bool // keep font units
	NoHinting  bool
	Monochrome bool // use hints for pictures without gray levels
	NoBitmap   bool // do not use a picture from the font
	OnlyBitmap bool // report an error if the font has no picture
	Vertical   bool // use the metrics for vertical text
}

// Metrics has the properties of a glyph. The unit is 1/64 pixel, or the font unit for glyphs without a scale.
type Metrics struct {
	Width, Height                    int64
	BearingX, BearingY, Advance      int64
	VertBearingX, VertBearingY       int64
	VertAdvance                      int64
	LinearAdvance, LinearVertAdvance int64 // the advance in font units
	LeftSideDelta, RightSideDelta    int64
	Undefined                        bool // the font has no shape for this glyph
}

// SetBox sets the width, the height and the bearings from the box of the outline.
func (m *Metrics) SetBox(b outline.Box) {
	m.Width, m.Height = b.XMax-b.XMin, b.YMax-b.YMin
	m.BearingX, m.BearingY = b.XMin, b.YMax
}

// Glyph is a glyph that a Driver loaded.
type Glyph struct {
	Outline outline.Outline
	Metrics Metrics
	Bitmap  *Bitmap // the picture, if the font has one for this size
}

// Reset removes the contents. It keeps the memory.
func (g *Glyph) Reset() {
	g.Outline.Reset()
	g.Metrics = Metrics{}
	g.Bitmap = nil
}

// Driver loads the glyphs of one font format.
type Driver interface {
	// Info returns the properties of the font.
	Info() *Info
	// SetSize selects a size, and returns the properties of the font at this size.
	SetSize(r SizeRequest) (SizeMetrics, error)
	// Load loads a glyph.
	Load(glyph int, mode Mode, g *Glyph) error
	// Kerning returns the correction of the distance between two glyphs in font units.
	Kerning(left, right int) fixed.Vector
	// GlyphName returns the PostScript name of a glyph, or an empty string.
	GlyphName(glyph int) string
	// AutoHint tells if the automatic hinter is better for this font than the hints in the font.
	// The value light is true for hints that change only the vertical direction.
	AutoHint(light bool) bool
}

// Attacher is a Driver that can use the metrics in a second file.
type Attacher interface {
	// Attach reads the metrics from the contents of the file.
	Attach(file []byte) error
}

// Advancer is a Driver with a separate function for the advance of glyphs. Its result can be different from the result
// of Load.
type Advancer interface {
	// Advance returns the advance of a glyph in font units, or 0 if it is not known.
	Advance(glyph int) int64
}

// LinearAdvancer is a Driver that finds the advance of a glyph without its outline.
type LinearAdvancer interface {
	// LinearAdvance returns the advance of a glyph in font units. The value known is false if only Load can find it.
	LinearAdvance(glyph int) (advance int64, known bool)
}

// Tables is a Driver with the tables of a TrueType or OpenType font.
type Tables interface {
	// Table returns a table, or nil if the font does not have it.
	Table(tag string) data.Bytes
}

// StyleName finds the style in the full name of a font.
//
// Parameters:
//   - family: the name of the family.
//   - full: the full name, which starts with the family.
//
// The value same is true if the full name has only the family.
func StyleName(family, full string) (style string, same bool) {
	separator := func(c byte) bool { return c == ' ' || c == '-' }
	i, j := 0, 0
	for i < len(full) {
		switch {
		case j < len(family) && full[i] == family[j]:
			i++
			j++
		case separator(full[i]):
			i++
		case j < len(family) && separator(family[j]):
			j++
		case j == len(family):
			return full[i:], false
		default:
			return "", false
		}
	}
	return "", true
}

// Selectors finds the glyphs of characters that a variation selector follows.
type Selectors interface {
	// Variant returns the glyph for a character with a selector, or 0. If the usual glyph is correct, the value usual is true.
	Variant(code, selector uint32) (glyph int, usual bool)
}

// UnicodeCharmap returns the best Unicode character map of a font, or nil.
func UnicodeCharmap(maps []*Charmap) *Charmap {
	var best *Charmap
	for i := len(maps) - 1; i >= 0; i-- {
		if m := maps[i]; m.Encoding == EncodingUnicode {
			if m.Full {
				return m
			}
			if best == nil {
				best = m
			}
		}
	}
	return best
}
