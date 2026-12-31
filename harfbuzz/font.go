package harfbuzz

import (
	"github.com/avsuite-go/imagelibs/harfbuzz/internal/layout"
	"github.com/avsuite-go/imagelibs/harfbuzz/internal/tables"
)

// ported from src/hb-font.hh, src/hb-font.cc  Copyright © 2009  Red Hat, Inc., 2012  Google, Inc.  Behdad Esfahbod

// Face is the part of a font that controls the layout. It does not depend on
// the size of the text.
//
// A Face does not change after NewFace returns it. Thus, more than one Font and
// more than one goroutine can use it at the same time.
type Face struct {
	tables *layout.Tables
	upem   int32

	// Data that makes the lookups faster.
	gsubAccels, gposAccels []otLayoutLookupAccelerator
	morxAccels             [][]morxSubtableAccelerator
	kernAccels, kerxAccels []kernxSubtableAccelerator
}

// NewFace reads the layout tables of a font. It ignores a table that is not
// there or that is damaged.
//
// table gives the contents of the OpenType table with a given name, or nil.
// glyphs is the number of glyphs in the font. upem is the number of font units
// in one em. For a font that has no tables, table can be nil.
func NewFace(table func(tag string) []byte, glyphs, upem int) *Face {
	if upem <= 0 {
		upem = 1000
	}
	if table == nil {
		table = func(string) []byte { return nil }
	}
	t := layout.NewTables(table, glyphs)
	return &Face{
		tables: t,
		upem:   int32(upem),
		gsubAccels: accelerators(t.GSUB.Lookups, func(a *otLayoutLookupAccelerator, l layout.GSUBLookup) {
			a.init(lookupGSUB(l))
		}),
		gposAccels: accelerators(t.GPOS.Lookups, func(a *otLayoutLookupAccelerator, l layout.GPOSLookup) {
			a.init(lookupGPOS(l))
		}),
		morxAccels: accelerators(t.Morx, func(a *[]morxSubtableAccelerator, c layout.MorxChain) {
			*a = newMorxChainAccelerator(c)
		}),
		kernAccels: accelerators(t.Kern, kernxAccelerator),
		kerxAccels: accelerators(t.Kerx, kernxAccelerator),
	}
}

// accelerators makes one accelerator for each item of a table.
//
// items are the items of the table. set fills the accelerator of one item.
func accelerators[A, T any](items []T, set func(*A, T)) []A {
	out := make([]A, len(items))
	for i, item := range items {
		set(&out[i], item)
	}
	return out
}

// kernxAccelerator fills the accelerator of a subtable of 'kern' or 'kerx'.
//
// a is the accelerator. s is the subtable.
func kernxAccelerator(a *kernxSubtableAccelerator, s layout.KernSubtable) {
	*a = newKernxSubtableAccelerator(s)
}

// GlyphExtents is the box around the outline of a glyph. The y axis goes up, thus
// Height is usually negative.
type GlyphExtents struct {
	XBearing Position
	YBearing Position
	Width    Position
	Height   Position
}

// Metrics gives the characters and the dimensions of the glyphs of a font. All
// dimensions use the scale of the Font.
type Metrics interface {
	// NominalGlyph finds the glyph of a character. It reports false if the
	// font does not have the character.
	NominalGlyph(char rune) (GID, bool)

	// VariationGlyph finds the glyph of a character with a variation selector.
	// It reports false if the font has no special glyph for the pair.
	VariationGlyph(char, selector rune) (GID, bool)

	// HorizontalAdvance gives the distance to the next glyph in horizontal text.
	HorizontalAdvance(glyph GID) Position

	// VerticalAdvance gives the distance to the next glyph in vertical text. It
	// is usually negative.
	VerticalAdvance(glyph GID) Position

	// VerticalOrigin gives the position of the origin for vertical text,
	// relative to the origin for horizontal text.
	VerticalOrigin(glyph GID) (x, y Position)

	// Extents gives the box around a glyph. It reports false if there is no
	// such glyph.
	Extents(glyph GID) (GlyphExtents, bool)

	// ContourPoint gives the position of a point of the outline. It reports
	// false if there is no such point.
	ContourPoint(glyph GID, index uint16) (x, y Position, ok bool)

	// Kerning gives the correction of the distance between two glyphs in
	// horizontal text. The shaper uses it only if the font has no kerning in its
	// layout tables.
	Kerning(first, second GID) Position
}

// Size is the size of a font.
type Size struct {
	// XScale and YScale are the length of one em in the units of the result.
	XScale, YScale int32

	// XPPEM and YPPEM are the size of one em in pixels. The shaper uses them to
	// apply corrections for small sizes. Zero disables these corrections.
	XPPEM, YPPEM uint16

	// Points is the size of one em in points. The shaper uses it for the table
	// 'trak'. Zero means that the size is not known.
	Points float32
}

// Font is a Face at one size. It does not change after NewFont returns it.
type Font struct {
	face    *Face
	metrics Metrics
	size    Size
	x, y    axis
}

// NewFont makes a font from its parts.
//
// face has the layout tables. metrics has the glyphs. size is the size of the
// text.
func NewFont(face *Face, metrics Metrics, size Size) *Font {
	return &Font{
		face:    face,
		metrics: metrics,
		size:    size,
		x:       newAxis(size.XScale, size.XPPEM, face.upem),
		y:       newAxis(size.YScale, size.YPPEM, face.upem),
	}
}

// nominalGlyph finds the glyph of a character.
//
// r is the character. notFound is the result if the font does not have it. The
// second result reports whether the font has it.
func (f *Font) nominalGlyph(r rune, notFound GID) (GID, bool) {
	g, ok := f.metrics.NominalGlyph(r)
	if !ok {
		g = notFound
	}
	return g, ok
}

// hasGlyph reports whether the font has the character ch.
func (f *Font) hasGlyph(ch rune) bool {
	_, ok := f.metrics.NominalGlyph(ch)
	return ok
}

// axis converts font units to the scale of a font in one direction.
type axis struct {
	scale      int32   // The length of one em.
	ppem       uint16  // The size of one em in pixels.
	fixed      int64   // The length of one font unit, with 16 bits of fraction.
	multiplier float32 // The length of one font unit.
}

// newAxis makes the conversion for one direction.
//
// scale is the length of one em. ppem is the same in pixels. upem is the number
// of font units in one em.
func newAxis(scale int32, ppem uint16, upem int32) axis {
	return axis{scale, ppem, int64(scale) << 16 / int64(upem), float32(scale) / float32(upem)}
}

// scaled converts a distance and rounds it to an integer.
//
// v is the distance in font units.
func (a axis) scaled(v int16) Position { return Position((int64(v)*a.fixed + 32768) >> 16) }

// rounded converts a distance that can have a fraction and rounds it.
//
// v is the distance in font units.
func (a axis) rounded(v float32) Position { return roundf(v * a.multiplier) }

// exact converts a distance and does not round it.
//
// v is the distance in font units.
func (a axis) exact(v int16) float32 { return float32(v) * a.multiplier }

// correction gives the correction of a distance at the size of the font.
//
// device has the corrections for each size. Data for variable fonts gives zero,
// because this package always uses the default instance of a font.
func (a axis) correction(device tables.DeviceTable) Position {
	if hinting, ok := device.(tables.DeviceHinting); ok && a.ppem != 0 {
		return hinting.GetDelta(a.ppem, a.scale)
	}
	return 0
}
