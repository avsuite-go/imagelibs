// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/type1/t1objs.c, src/type1/t1gload.c and src/psaux/t1cmap.c of FreeType 2.14.3.

// Package type1 loads the glyphs of PostScript Type 1 fonts and the metrics files that belong to them.
package type1

import (
	"github.com/avsuite-go/imagelibs/freetype/internal/fixed"
	"github.com/avsuite-go/imagelibs/freetype/internal/font"
	"github.com/avsuite-go/imagelibs/freetype/internal/outline"
	"github.com/avsuite-go/imagelibs/freetype/internal/postscript"
	"github.com/avsuite-go/imagelibs/freetype/internal/psnames"
)

// Font is a Type 1 font.
type Font struct {
	*contents
	info    font.Info
	size    font.SizeMetrics
	glyphs  map[string]int // the first glyph with a name
	data    postscript.Program
	engine  postscript.Engine
	kerning []kernPair
}

// Open reads a Type 1 font.
//
// Parameters:
//   - file: the contents of a PFB file or a PFA file.
//   - index: the number of the font in the file, which must be 0.
func Open(file []byte, index int) (*Font, error) {
	c, err := load(file)
	if err != nil {
		return nil, err
	}
	if index&0xFFFF != 0 {
		return nil, font.ErrFont
	}
	f := &Font{contents: c, glyphs: make(map[string]int, len(c.names))}
	for g, name := range c.names {
		if _, ok := f.glyphs[name]; !ok {
			f.glyphs[name] = g
		}
	}
	f.data = postscript.Program{Kind: postscript.Type1, Private: c.private, Locals: c.subrs, LocalIndex: c.subrIndex,
		Component: f.component}
	if d := c.designs; d != nil {
		f.data.Blend = &postscript.Blend{Weights: d.weights, BuildChar: make([]int32, c.buildChar)}
	}
	f.setInfo()
	return f, f.addCharmaps()
}

// component returns the program of the glyph for a character in the standard encoding of Adobe.
func (f *Font) component(code int) ([]byte, bool) {
	if code < 0 || code > 255 {
		return nil, false
	}
	g, ok := f.glyphs[psnames.Strings[psnames.StandardEncoding[code]]]
	return f.programs[g], ok
}

// setInfo sets the properties of the font.
func (f *Font) setInfo() {
	i := &f.info
	*i = font.Info{Format: "Type 1", Family: f.family, Faces: 1, Glyphs: len(f.names), Scalable: true, HasNames: true,
		Bold: f.weight == "Bold" || f.weight == "Black", Italic: f.italicAngle != 0, FixedWidth: f.fixedPitch,
		UnitsPerEM: f.unitsPerEM, UnderlinePosition: int64(f.underlinePosition), UnderlineThickness: int64(f.underlineThickness),
		PostScriptName: f.name, PostScript: true}
	if i.UnitsPerEM == 0 {
		i.UnitsPerEM = 1000
	}
	regular := false
	if i.Family == "" {
		i.Family = f.name
	} else if f.full != "" {
		i.Style, regular = font.StyleName(f.family, f.full)
	}
	if i.Style == "" && !regular {
		i.Style = f.weight
	}
	if i.Style == "" {
		i.Style = "Regular"
	}
	f.setBox(f.box)
	i.Ascender, i.Descender = int64(int16(i.Box.YMax)), int64(int16(i.Box.YMin))
	i.Height = max(int64(int16(i.UnitsPerEM*12/10)), int64(int16(i.Ascender-i.Descender)))
	i.MaxAdvance = int64(int16(f.maxAdvance()))
}

// setBox sets the box of all glyphs.
//
// Parameters:
//   - b: the box in font units, in the format 16.16.
func (f *Font) setBox(b outline.Box) {
	f.info.Box = outline.Box{XMin: b.XMin >> 16, YMin: b.YMin >> 16, XMax: (b.XMax + 0xFFFF) >> 16, YMax: (b.YMax + 0xFFFF) >> 16}
}

// maxAdvance returns the largest advance of all glyphs in font units.
func (f *Font) maxAdvance() int64 {
	largest := int32(0)
	for g, program := range f.programs {
		// The C library uses the advance of the previous glyph if a program is wrong. This does not change the maximum.
		if advance, ok := f.data.Advance(program); ok && (g == 0 || advance > largest) {
			largest = advance
		}
	}
	return (int64(largest) + 0x8000) >> 16
}

// Advance returns the advance of a glyph in font units. The result is 0 if the program of the glyph starts with an unusual
// operator.
func (f *Font) Advance(g int) int64 {
	if g < 0 || g >= len(f.programs) {
		return 0
	}
	advance, _ := f.data.Advance(f.programs[g])
	return (int64(advance) + 0x8000) >> 16
}

// LinearAdvance returns the advance of a glyph in font units.
func (f *Font) LinearAdvance(g int) (int64, bool) { return f.Advance(g), true }

// addCharmaps adds the character maps for the names of the glyphs and for the encoding of the font.
func (f *Font) addCharmaps() error {
	add := func(m font.Mapping, platform, id int, e font.Encoding) {
		f.info.Charmaps = append(f.info.Charmaps, &font.Charmap{Mapping: m, Platform: platform, ID: id, Encoding: e})
	}
	unicode := psnames.NewCharmap(len(f.names), func(g int) string { return f.names[g] })
	if unicode != nil {
		add(unicode, 3, 1, font.EncodingUnicode)
	}
	const adobe = 7
	switch f.encoding {
	case standardEncoding:
		add(f.byteMap(func(c int) string { return psnames.Strings[psnames.StandardEncoding[c]] }), adobe, 0, font.EncodingAdobeStandard)
	case expertEncoding:
		add(f.byteMap(func(c int) string { return psnames.Strings[psnames.ExpertEncoding[c]] }), adobe, 1, font.EncodingAdobeExpert)
	case ownEncoding:
		add(f.byteMap(func(c int) string {
			if c < len(f.characters) {
				return f.characters[c]
			}
			return ""
		}), adobe, 2, font.EncodingAdobeCustom)
	case latin1Encoding:
		if unicode == nil {
			return font.ErrFont
		}
		add(unicode, adobe, 3, font.EncodingLatin1)
	}
	return nil
}

// byteMap makes a character map.
//
// Parameters:
//   - name: returns the name of the glyph for a character.
func (f *Font) byteMap(name func(code int) string) *font.ByteMap {
	m := &font.ByteMap{}
	for code := range m {
		m[code] = f.glyphs[name(code)]
	}
	return m
}

// Info returns the properties of the font.
func (f *Font) Info() *font.Info { return &f.info }

// AutoHint tells that the hints in the font are better than the automatic hinter.
func (f *Font) AutoHint(bool) bool { return false }

// GlyphName returns the PostScript name of a glyph, or an empty string.
func (f *Font) GlyphName(g int) string {
	if g < 0 || g >= len(f.names) {
		return ""
	}
	return f.names[g]
}

// SetSize selects a size.
func (f *Font) SetSize(r font.SizeRequest) (font.SizeMetrics, error) {
	size, err := font.NewSize(&f.info, r)
	if err == nil {
		f.size = size
	}
	return size, err
}

// Load loads a glyph.
func (f *Font) Load(g int, mode font.Mode, glyph *font.Glyph) error {
	glyph.Reset()
	if g < 0 || g >= len(f.programs) || mode.OnlyBitmap {
		return font.ErrGlyph
	}
	size := postscript.NewSize(&f.size, f.info.UnitsPerEM, mode)
	out, m := &glyph.Outline, &glyph.Metrics
	result, err := f.engine.Load(&f.data, f.programs[g], size, out)
	if err != nil {
		glyph.Reset()
		return err
	}
	out.Flags = outline.FlagReverseFill
	m.Advance, m.VertAdvance = fixed.Round(result.Advance.X)>>16, fixed.Round(result.Advance.Y)>>16
	result.Place(out, m, &f.matrix, f.offset, size, size.Scaled || size.Hinted && !result.Hinted)
	return nil
}
