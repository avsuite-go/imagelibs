// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/truetype/ttobjs.c, src/truetype/ttpload.c and src/truetype/ttdriver.c of FreeType 2.14.3.

// Package truetype loads the glyphs of fonts with TrueType outlines and runs their hinting programs.
package truetype

import (
	"github.com/avsuite-go/imagelibs/freetype/internal/data"
	"github.com/avsuite-go/imagelibs/freetype/internal/fixed"
	"github.com/avsuite-go/imagelibs/freetype/internal/font"
	"github.com/avsuite-go/imagelibs/freetype/internal/sfnt"
)

// These bits of the field "flags" and of the value control change the size and the hints.
const (
	headIntegerScale = 8 // the scale uses a full number of pixels

	controlNoHints  = 1 // the size program switches the glyph programs off
	controlDefaults = 2 // the glyph programs start with the default values
)

// Font is a font with TrueType outlines.
type Font struct {
	*sfnt.Font
	glyf, loca data.Bytes
	locations  int // the number of entries in loca
	widths     map[int]data.Bytes

	size    font.SizeMetrics // the size without rounding
	hinted  font.SizeMetrics // the size for the hinting programs
	strike  int
	interp  *interp
	fontErr error
	sizeErr error
	ready   bool // the size program ran for the current size
	loader  loader
}

// New makes a Font from the tables of a font.
func New(f *sfnt.Font) (*Font, error) {
	t := &Font{Font: f, strike: -1}
	f.Format = "TrueType"
	f.Tricky = isTricky(f)
	t.widths = readWidths(f.Table("hdmx"), f.Glyphs)
	if f.Scalable {
		if err := t.readLocations(); err != nil {
			return nil, err
		}
		if f.HasStrikes() && t.onlyMissingGlyph() {
			f.Scalable = false
		}
	}
	t.interp = newInterp(readLimits(f.Table("maxp")), f.Glyphs, f.Table("cvt "), f.Table("fpgm"), f.Table("prep"))
	t.fontErr = errNotReady
	return t, nil
}

// readLimits reads the limits for the interpreter from the table "maxp".
func readLimits(b data.Bytes) limits {
	if b.U32(0) < 0x10000 {
		return limits{}
	}
	return limits{
		twilight: min(b.U16(16), 0xFFFF-4), storage: b.U16(18), functions: max(b.U16(20), 64),
		instructions: b.U16(22), stack: b.U16(24),
	}
}

// readWidths reads the table "hdmx". It has the advances of the glyphs in pixels for some sizes.
//
// Parameters:
//   - b: the table.
//   - glyphs: the number of glyphs.
func readWidths(b data.Bytes, glyphs int) map[int]data.Bytes {
	count, size := b.U16(2), b.U32(4)
	// The high bytes of the size are wrong in some fonts.
	if size >= 0xFFFF0000 {
		size &= 0xFFFF
	}
	if count == 0 || count > 255 || int(size) != (glyphs+2+3)&^3 {
		return nil
	}
	widths := map[int]data.Bytes{}
	for i := range count {
		record := b.Slice(8+i*int(size), int(size))
		if record == nil {
			break
		}
		if ppem := int(record[0]); widths[ppem] == nil {
			widths[ppem] = record[2:]
		}
	}
	return widths
}

// readLocations finds the table with the positions of the glyphs.
func (f *Font) readLocations() error {
	f.glyf = f.Table("glyf")
	loca := f.Table("loca")
	if loca == nil {
		if f.glyf == nil {
			return font.ErrFormat
		}
		return font.ErrFont
	}
	entry := 2
	if f.LongLoca {
		entry = 4
	}
	f.locations = min(len(loca)/entry, 0x10000)
	if want := f.Glyphs + 1; f.locations < want {
		// The length of the table is too small in some fonts, but all entries are available.
		if gap := f.Gap("loca"); want*entry <= len(gap) {
			loca, f.locations = gap, want
		} else {
			f.Glyphs = max(f.locations-1, 0)
		}
	}
	f.loca = loca
	return nil
}

// location returns the position and the length of a glyph in the table "glyf".
func (f *Font) location(g int) (start, size int) {
	if g >= f.locations {
		return 0, 0
	}
	at := func(i int) int {
		if f.LongLoca {
			return int(f.loca.U32(4 * i))
		}
		return 2 * f.loca.U16(2*i)
	}
	start = at(g)
	end := start
	if g+1 < f.locations {
		end = at(g + 1)
	}
	if end > len(f.glyf) && g == f.locations-2 {
		end = len(f.glyf)
	}
	if start > len(f.glyf) || end > len(f.glyf) {
		return 0, 0
	}
	if end < start {
		end = len(f.glyf)
	}
	return start, end - start
}

// onlyMissingGlyph tells if the glyph for missing characters is the only outline of the font.
func (f *Font) onlyMissingGlyph() bool {
	found := -1
	for g := range f.locations {
		if _, size := f.location(g); size > 0 {
			if found >= 0 {
				return false
			}
			found = g
		}
	}
	return found == 0 || found > 0 && f.GlyphName(found) == ".notdef"
}

// LinearAdvance returns the advance of a glyph in font units.
func (f *Font) LinearAdvance(g int) (int64, bool) {
	_, advance := f.HorizontalMetrics(g)
	return advance, true
}

// Info returns the properties of the font.
func (f *Font) Info() *font.Info { return &f.Font.Info }

// AutoHint tells if the automatic hinter is better than the hinting programs of the font.
func (f *Font) AutoHint(light bool) bool {
	return light || f.locations > 0 && len(f.interp.code[fontProgram]) == 0 && len(f.interp.code[sizeProgram]) <= 7
}

// SetSize selects a size.
func (f *Font) SetSize(r font.SizeRequest) (font.SizeMetrics, error) {
	size, strike, err := f.SelectSize(r)
	if err != nil {
		return size, err
	}
	f.size, f.strike, f.ready = size, strike, false
	if !f.Scalable {
		return size, nil
	}
	h := size
	if f.HeadFlags&headIntegerScale != 0 {
		h.Ascender = fixed.PixRound(fixed.Mul(f.Ascender, h.YScale))
		h.Descender = fixed.PixRound(fixed.Mul(f.Descender, h.YScale))
		h.Height = fixed.PixRound(fixed.Mul(f.Height, h.YScale))
		h.XScale = fixed.Div(int64(h.XPPEM)<<6, f.UnitsPerEM)
		h.YScale = fixed.Div(int64(h.YPPEM)<<6, f.UnitsPerEM)
		h.MaxAdvance = fixed.PixRound(fixed.Mul(f.MaxAdvance, h.XScale))
	}
	f.hinted = h
	resolution := r.YResolution
	if h.XPPEM > h.YPPEM {
		resolution = r.XResolution
	}
	f.interp.setSize(h, resolution)
	return size, nil
}

// setSize sets the values that depend on the size.
//
// Parameters:
//   - size: the size.
//   - resolution: the resolution in dots per inch.
func (m *interp) setSize(size font.SizeMetrics, resolution int) {
	x, y := int64(size.XPPEM), int64(size.YPPEM)
	m.metrics = size
	m.xRatio, m.yRatio = fixed.One, fixed.One
	if x >= y {
		m.scale, m.ppem = size.XScale, x
		if x > 0 {
			m.yRatio = fixed.Div(y, x)
		}
	} else {
		m.scale, m.ppem = size.YScale, y
		m.xRatio = fixed.Div(x, y)
	}
	m.pointSize = fixed.MulDiv(m.ppem, 64*72, int64(resolution))
}
