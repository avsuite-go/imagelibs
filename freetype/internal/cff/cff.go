// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/cff/cffobjs.c, src/cff/cffgload.c and src/cff/cffdrivr.c of FreeType 2.14.3.

// Package cff loads the glyphs of fonts with the Compact Font Format. Such a font is a table of an OpenType font, or an
// independent file.
package cff

import (
	"strings"

	"github.com/avsuite-go/imagelibs/freetype/internal/fixed"
	"github.com/avsuite-go/imagelibs/freetype/internal/font"
	"github.com/avsuite-go/imagelibs/freetype/internal/outline"
	"github.com/avsuite-go/imagelibs/freetype/internal/postscript"
	"github.com/avsuite-go/imagelibs/freetype/internal/psnames"
	"github.com/avsuite-go/imagelibs/freetype/internal/sfnt"
)

// Font is a font with the Compact Font Format.
type Font struct {
	*table
	info   *font.Info
	tables *sfnt.Font // is nil for a font that is not in an OpenType font
	size   font.SizeMetrics
	strike int
	engine postscript.Engine
}

// New makes a Font from the tables of an OpenType font.
func New(tables *sfnt.Font) (*Font, error) {
	tag := "CFF2"
	b := tables.Rest(tag)
	if b == nil {
		tag = "CFF "
		b = tables.Rest(tag)
	}
	if b == nil {
		return nil, font.ErrFormat
	}
	t, err := readTable(b, 0, tag == "CFF2", false)
	if err != nil {
		return nil, err
	}
	f := &Font{table: t, info: &tables.Info, tables: tables, strike: -1}
	f.setMatrices(f.info.UnitsPerEM)
	f.info.Format = "CFF"
	f.info.Glyphs = t.glyphs.count
	f.info.HasNames = f.info.HasNames || !t.top.isCID && !t.isCFF2
	f.addCharmaps()
	return f, nil
}

// Open reads a font that is not in an OpenType font.
//
// Parameters:
//   - file: the contents of the file.
//   - index: the number of the font in the file.
func Open(file []byte, index int) (*Font, error) {
	t, err := readTable(file, index, false, true)
	if err != nil {
		return nil, err
	}
	f := &Font{table: t, info: &font.Info{Format: "CFF"}, strike: -1}
	f.setMatrices(1000)
	f.setInfo(index)
	if !t.top.isCID {
		f.addCharmaps()
	}
	return f, nil
}

// setMatrices calculates the matrix and the em square of each part of the font.
//
// Parameters:
//   - unitsPerEM: the em square for a font without a matrix.
func (f *Font) setMatrices(unitsPerEM int64) {
	top := &f.top.fontDict
	if !top.hasMatrix {
		top.unitsPerEM = unitsPerEM
	}
	top.normalize()
	f.setBiases(&f.top)
	for _, p := range f.parts {
		if p.hasMatrix {
			if top.hasMatrix {
				scaling := int64(1)
				if top.unitsPerEM > 1 && p.unitsPerEM > 1 {
					scaling = min(top.unitsPerEM, p.unitsPerEM)
				}
				p.matrix = top.matrix.MulScaled(p.matrix, scaling)
				p.offset = p.offset.TransformScaled(&top.matrix, scaling)
				p.unitsPerEM = fixed.MulDiv(p.unitsPerEM, top.unitsPerEM, scaling)
			}
		} else {
			p.matrix, p.offset, p.unitsPerEM = top.matrix, top.offset, top.unitsPerEM
		}
		p.normalize()
		f.setBiases(p)
	}
}

// normalize changes the matrix such that the vertical scale is 1. The em square changes too.
func (d *fontDict) normalize() {
	m, o := &d.matrix, &d.offset
	scale := fixed.Abs(m.YY)
	if m.YY == 0 {
		scale = fixed.Abs(m.YX)
	}
	if scale != fixed.One {
		d.unitsPerEM = fixed.Div(d.unitsPerEM, scale)
		for _, v := range []*int64{&m.XX, &m.YX, &m.XY, &m.YY, &o.X, &o.Y} {
			*v = fixed.Div(*v, scale)
		}
	}
	o.X >>= 16
	o.Y >>= 16
}

// setInfo sets the properties of a font that is not in an OpenType font.
//
// Parameters:
//   - index: the number of the font.
func (f *Font) setInfo(index int) {
	d, i := &f.top.fontDict, f.info
	i.Faces, i.Glyphs, i.Scalable = f.names.count, f.glyphs.count, true
	if d.isCID {
		i.Glyphs = 1
		for cid := range f.cids {
			i.Glyphs = max(i.Glyphs, cid+1)
		}
	}
	i.HasNames = !d.isCID
	i.Box = outline.Box{XMin: d.box.XMin >> 16, YMin: d.box.YMin >> 16,
		XMax: (d.box.XMax + 0xFFFF) >> 16, YMax: (d.box.YMax + 0xFFFF) >> 16}
	i.UnitsPerEM = int64(uint16(d.unitsPerEM))
	i.Ascender, i.Descender = int64(int16(i.Box.YMax)), int64(int16(i.Box.YMin))
	i.Height = max(int64(int16(i.UnitsPerEM*12/10)), i.Ascender-i.Descender)
	i.UnderlinePosition, i.UnderlineThickness = int64(int16(d.underlinePosition)), int64(int16(d.underlineThickness))

	if i.Family = f.text(d.familyName); i.Family == "" && index < f.names.count {
		i.Family = withoutSubset(string(f.names.item(index)))
	}
	if i.Family != "" {
		i.Family, i.Style = splitStyle(i.Family, f.text(d.fullName))
	} else {
		i.Family = f.text(d.cidName)
	}
	if i.Style == "" {
		i.Style = "Regular"
	}
	i.FixedWidth, i.Italic = d.fixedPitch != 0, d.italicAngle != 0
	weight := f.text(d.weight)
	i.Bold = weight == "Bold" || weight == "Black" || strings.HasPrefix(i.Style, "Bold") || strings.HasPrefix(i.Style, "Black")
}

// withoutSubset removes prefixes such as "ABCDEF+" from a name. They tell that the font has only some glyphs.
func withoutSubset(name string) string {
	const length = 6
	for len(name) > length && name[length] == '+' && strings.Trim(name[:length], "ABCDEFGHIJKLMNOPQRSTUVWXYZ") == "" {
		name = name[length+1:]
	}
	return name
}

// splitStyle finds the style in the full name of a font, and removes it from the name of the family.
//
// Parameters:
//   - family: the name of the family.
//   - full: the full name, which starts with the family.
func splitStyle(family, full string) (newFamily, style string) {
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
			style = full[i:]
			if name, ok := strings.CutSuffix(family, style); ok {
				family = strings.TrimRight(name, "- _+")
			}
			return family, style
		default:
			return family, ""
		}
	}
	return family, ""
}

// addCharmaps adds the character maps that use the names of the glyphs and the encoding of the font.
func (f *Font) addCharmaps() {
	i := f.info
	hasUnicode := false
	for _, m := range i.Charmaps {
		hasUnicode = hasUnicode || m.Platform == 0 || m.Platform == 3 && m.ID == 1
	}
	if !hasUnicode && f.charset != nil {
		name := func(g int) string { return f.text(int64(f.charset[g])) }
		if m := psnames.NewCharmap(len(f.charset), name); m != nil {
			i.Charmaps = append(i.Charmaps, &font.Charmap{Mapping: m, Platform: 3, ID: 1, Encoding: font.EncodingUnicode})
		}
	}
	if e := f.encoding; e != nil {
		i.Charmaps = append(i.Charmaps, &font.Charmap{Mapping: e, Platform: 7, ID: e.number, Encoding: e.id})
	}
}

// Info returns the properties of the font.
func (f *Font) Info() *font.Info { return f.info }

// AutoHint tells that the hints in the font are better than the automatic hinter.
func (f *Font) AutoHint(bool) bool { return false }

// GlyphName returns the PostScript name of a glyph, or an empty string.
func (f *Font) GlyphName(g int) string {
	switch {
	case f.isCFF2:
		return f.tables.GlyphName(g)
	case g < 0 || g >= len(f.charset):
		return ""
	}
	return f.text(int64(f.charset[g]))
}

// Kerning returns the correction of the distance between two glyphs in font units.
func (f *Font) Kerning(left, right int) fixed.Vector {
	if f.tables == nil {
		return fixed.Vector{}
	}
	return f.tables.Kerning(left, right)
}

// SetSize selects the size of the em square in 1/64 pixel.
func (f *Font) SetSize(width, height int64, _, _ int) (size font.SizeMetrics, err error) {
	strike := -1
	if f.tables != nil {
		size, strike, err = f.tables.SelectSize(width, height)
	} else {
		size, err = font.NewSize(f.info, width, height)
	}
	if err == nil {
		f.size, f.strike = size, strike
	}
	return size, err
}

// Load loads a glyph.
func (f *Font) Load(g int, mode font.Mode, glyph *font.Glyph) error {
	glyph.Reset()
	if f.cids != nil {
		index := f.cids[g]
		if index == 0 && g != 0 {
			return font.ErrGlyph
		}
		g = index
	}
	if g < 0 || g >= f.glyphs.count {
		return font.ErrGlyph
	}
	if f.strike >= 0 && !mode.NoBitmap && !mode.Unscaled && f.loadPicture(g, mode, glyph) {
		return nil
	}

	size := postscript.Size{XScale: fixed.One, YScale: fixed.One, UnitsPerEM: f.info.UnitsPerEM,
		Scaled: !mode.Unscaled, Hinted: !mode.NoHinting && !mode.Unscaled}
	if size.Scaled {
		size.XScale, size.YScale = f.size.XScale, f.size.YScale
	}
	p := &f.top
	forceScale := false
	if len(f.parts) > 0 {
		p = f.parts[min(f.partSelect(g), len(f.parts)-1)]
		if top, sub := f.top.unitsPerEM, p.unitsPerEM; top != sub {
			size.XScale, size.YScale = fixed.MulDiv(size.XScale, top, sub), fixed.MulDiv(size.YScale, top, sub)
			forceScale = true
		}
	}
	result, err := f.engine.Load(&p.program, f.glyphs.item(g), size, &glyph.Outline)
	if err != nil {
		glyph.Reset()
		return err
	}
	forceScale = forceScale || size.Hinted && !result.Hinted
	f.finish(g, p, size, result, size.Scaled || forceScale, glyph)
	return nil
}

// finish applies the matrix of the font to a glyph, and sets the metrics.
//
// Parameters:
//   - g: the index of the glyph.
//   - p: the part of the font that has the glyph.
//   - size: the scales.
//   - result: the results of the program.
//   - scaled: apply the scales.
//   - glyph: the glyph.
func (f *Font) finish(g int, p *part, size postscript.Size, result postscript.Glyph, scaled bool, glyph *font.Glyph) {
	out, m := &glyph.Outline, &glyph.Metrics
	out.Flags = outline.FlagReverseFill
	m.Advance = int64(result.Width)
	vertical := false
	if t := f.tables; t != nil {
		if t.HorizontalAdvances() {
			_, m.Advance = t.HorizontalMetrics(g)
		}
		if vertical = t.VerticalAdvances(); vertical {
			m.VertBearingY, m.VertAdvance = t.VerticalMetrics(g, 0)
		} else {
			ascender, descender := t.VerticalExtent()
			m.VertAdvance = ascender - descender
		}
	}
	m.LinearAdvance, m.LinearVertAdvance = m.Advance, m.VertAdvance

	if p.matrix != fixed.Identity {
		out.Transform(&p.matrix)
		m.Advance, m.VertAdvance = fixed.Mul(m.Advance, p.matrix.XX), fixed.Mul(m.VertAdvance, p.matrix.YY)
	}
	out.Translate(p.offset)
	m.Advance += p.offset.X
	m.VertAdvance += p.offset.Y
	if scaled {
		if !result.Hinted {
			out.Scale(size.XScale, size.YScale)
		}
		m.Advance, m.VertAdvance = fixed.Mul(m.Advance, size.XScale), fixed.Mul(m.VertAdvance, size.YScale)
	}
	m.SetBox(out.ControlBox())
	if vertical {
		m.VertBearingX = m.BearingX - m.Advance/2
		m.VertBearingY = fixed.Mul(m.VertBearingY, size.YScale)
	}
}

// loadPicture loads the picture of a glyph for the current size. The result is false if the font has no such picture.
func (f *Font) loadPicture(g int, mode font.Mode, glyph *font.Glyph) bool {
	if !f.tables.LoadBitmap(f.strike, g, mode.Vertical, glyph) {
		return false
	}
	m := &glyph.Metrics
	_, m.LinearAdvance = f.tables.HorizontalMetrics(g)
	if f.tables.VerticalAdvances() {
		_, m.LinearVertAdvance = f.tables.VerticalMetrics(g, 0)
	} else {
		ascender, descender := f.tables.VerticalExtent()
		m.LinearVertAdvance = ascender - descender
	}
	return true
}
