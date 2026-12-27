// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Copyright 2007-2014 Adobe Systems Incorporated.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/psaux/psft.c and src/psaux/psfont.c of FreeType 2.14.3.

// Package postscript runs the programs of PostScript glyphs and applies their hints. Type 1 fonts and fonts with the
// Compact Font Format (CFF) have such programs.
package postscript

import (
	"github.com/avsuite-go/imagelibs/freetype/internal/fixed"
	"github.com/avsuite-go/imagelibs/freetype/internal/font"
	"github.com/avsuite-go/imagelibs/freetype/internal/outline"
)

// Kind is the language of the glyph programs.
type Kind int

// These are the types of fonts with PostScript outlines.
const (
	Type1 Kind = iota
	CFF
	CFF2
)

// MaxZones is the maximum number of edges in a Zones.
const MaxZones = 14

// Zones has the bottom edges and the top edges of zones, in this sequence. The unit is the font unit in 16.16 format.
type Zones struct {
	Count int
	Edges [MaxZones]int32
}

// Private has the properties of a font that the hints use.
type Private struct {
	BlueValues, OtherBlues, FamilyBlues, FamilyOtherBlues Zones

	BlueScale           int64 // 1000 times the scale where round shapes start to be higher than flat shapes. Format 16.16.
	BlueShift, BlueFuzz int32
	LanguageGroup       int
	DefaultWidth        int32 // the advance of a glyph without a width in its program
	NominalWidth        int32 // the number to add to the width in a program
	Random              uint32
}

// Blend has the data of a Type 1 font with more than one master design.
type Blend struct {
	Weights   []int32 // the weight of each design in the format 16.16
	BuildChar []int32 // the storage for the programs
}

// Program has the data that the programs of a font share.
type Program struct {
	Kind Kind
	Private
	Globals, Locals       [][]byte // the subroutines
	GlobalBias, LocalBias int      // the number to add to the index of a subroutine
	LocalIndex            map[int]int
	// Component returns the program of the glyph for a character in the standard encoding of Adobe.
	Component func(code int) (program []byte, ok bool)
	Blend     *Blend // is nil for fonts with one design
	Regions   []int  // the number of additional values for each index of a variable font
	Region    int    // the default index in Regions
	MaxStack  int    // the number of operands in a program of a CFF2 font

	zones *blues // the zones for the last scale
}

// Bias returns the number to add to the index of a subroutine in a CFF font.
//
// Parameters:
//   - count: the number of subroutines.
func Bias(count int) int {
	switch {
	case count < 1240:
		return 107
	case count < 33900:
		return 1131
	}
	return 32768
}

// Size has the size for a glyph.
type Size struct {
	XScale, YScale int64 // the 16.16 scales from font units to 1/64 pixel
	UnitsPerEM     int64
	Scaled         bool // the scales are important
	Hinted         bool // use the hints
}

// NewSize makes the size for a glyph.
//
// Parameters:
//   - m: the size of the font.
//   - unitsPerEM: the em square of the font.
//   - mode: the options.
func NewSize(m *font.SizeMetrics, unitsPerEM int64, mode font.Mode) Size {
	s := Size{XScale: fixed.One, YScale: fixed.One, UnitsPerEM: unitsPerEM, Scaled: !mode.Unscaled,
		Hinted: !mode.NoHinting && !mode.Unscaled}
	if s.Scaled {
		s.XScale, s.YScale = m.XScale, m.YScale
	}
	return s
}

// Glyph has the results of a program, except the outline.
type Glyph struct {
	Width            int32        // the advance of a CFF glyph in font units
	Hinted           bool         // the unit of the outline is 1/64 pixel. If it is false, the unit is the font unit.
	Bearing, Advance fixed.Vector // the metrics of a Type 1 glyph in font units, in the format 16.16
}

// Place applies the matrix of the font and the scales to a glyph, and sets the box in the metrics.
//
// Parameters:
//   - out: the outline.
//   - m: the metrics, with the advance in font units.
//   - matrix, offset: the transformation of the font.
//   - size: the scales.
//   - scaled: apply the scales.
func (g *Glyph) Place(out *outline.Outline, m *font.Metrics, matrix *fixed.Matrix, offset fixed.Vector, size Size, scaled bool) {
	m.LinearAdvance, m.LinearVertAdvance = m.Advance, m.VertAdvance
	if *matrix != fixed.Identity {
		out.Transform(matrix)
		m.Advance, m.VertAdvance = fixed.Mul(m.Advance, matrix.XX), fixed.Mul(m.VertAdvance, matrix.YY)
	}
	out.Translate(offset)
	m.Advance += offset.X
	m.VertAdvance += offset.Y
	if scaled {
		if !g.Hinted {
			out.Scale(size.XScale, size.YScale)
		}
		m.Advance, m.VertAdvance = fixed.Mul(m.Advance, size.XScale), fixed.Mul(m.VertAdvance, size.YScale)
	}
	m.SetBox(out.ControlBox())
}

// Engine runs programs. It keeps memory for the next glyph.
type Engine struct {
	program *Program
	out     *outline.Outline
	hinted  bool
	xScale  int32
	yScale  int32
	failed  bool

	bearing, advance point
	flex             bool // the points are for a flex, and not for contours
	flexPoints       int
	runs             [2]run // the second one is for the parts of a composite glyph
}

// maxPixels is the maximum size of a font with hints.
const maxPixels = 2000

// unhinted is the scale for font units in the outline.
const unhinted = one / 64

// Load runs the program of a glyph.
//
// Parameters:
//   - p: the data of the font.
//   - code: the program.
//   - size: the size. A font that is too large for hints gives an outline in font units.
//   - out: receives the contours.
func (e *Engine) Load(p *Program, code []byte, size Size, out *outline.Outline) (Glyph, error) {
	e.xScale, e.yScale, e.hinted = unhinted, unhinted, size.Hinted
	if e.hinted {
		e.xScale, e.yScale = int32(size.XScale+32)/64, int32(size.YScale+32)/64
	}
	if size.Scaled {
		if e.xScale <= 0 || e.yScale <= 0 {
			return Glyph{}, font.ErrSize
		}
		limit := int32(fixed.Div(maxPixels<<16, size.UnitsPerEM<<16))
		if size.UnitsPerEM > 0x7FFF || e.xScale > limit || e.yScale > limit {
			if !e.hinted {
				return Glyph{}, font.ErrSize
			}
			size.Hinted = false
			return e.Load(p, code, size, out)
		}
	}
	if p.zones == nil || p.zones.scale != e.yScale {
		p.zones = newBlues(&p.Private, e.yScale)
	}
	e.program, e.out, e.failed, e.flex, e.flexPoints = p, out, false, false, 0
	e.bearing, e.advance = point{}, point{}
	out.Reset()
	r := &e.runs[0]
	r.execute(e, code, point{}, false)
	r.builder.close()
	if e.failed {
		return Glyph{}, font.ErrFont
	}
	vector := func(p point) fixed.Vector { return fixed.Vector{X: int64(p.x), Y: int64(p.y)} }
	return Glyph{Width: int32(int16((r.width + 0x8000) >> 16)), Hinted: e.hinted,
		Bearing: vector(e.bearing), Advance: vector(e.advance)}, nil
}

// random returns a 16.16 number that is more than 0 and not more than 1.
func (p *Program) random() int32 {
	r := p.Random
	result := int32(r&0xFFFF) + 1
	r ^= r << 13
	r ^= r >> 17
	r ^= r << 5
	p.Random = r
	return result
}
