// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/cff/cffload.c of FreeType 2.14.3.

package cff

import (
	"bytes"

	"github.com/avsuite-go/imagelibs/freetype/internal/data"
	"github.com/avsuite-go/imagelibs/freetype/internal/fixed"
	"github.com/avsuite-go/imagelibs/freetype/internal/font"
	"github.com/avsuite-go/imagelibs/freetype/internal/postscript"
	"github.com/avsuite-go/imagelibs/freetype/internal/psnames"
)

// maxParts is the maximum number of parts of a CID font.
const maxParts = 256

// index is a list of items with different lengths.
type index struct {
	count   int
	offSize int
	offsets data.Bytes
	items   data.Bytes // the contents, and the data after them
	size    int        // the length of the contents
	end     int        // the position after the index
}

// readIndex reads the index at the start position. The second version of the format has a longer counter.
func (t *table) readIndex(start int) (index, error) {
	b, header := t.file, 2
	x := index{count: b.U16(start)}
	if t.isCFF2 {
		header, x.count = 4, int(b.U32(start))
	}
	if !b.Has(start, header) {
		return x, font.ErrFont
	}
	x.end = start + header
	if x.count == 0 {
		return x, nil
	}
	x.offSize = b.U8(x.end)
	if x.offSize < 1 || x.offSize > 4 || x.count > len(b) {
		return x, font.ErrFont
	}
	list := x.end + 1
	first := list + (x.count+1)*x.offSize
	x.offsets = b.Slice(list, first-list)
	if x.offsets == nil {
		return x, font.ErrFont
	}
	x.size = x.offset(x.count) - 1
	if x.size < 0 || !b.Has(first, x.size) {
		return x, font.ErrFont
	}
	x.items, x.end = b[first:], first+x.size
	return x, nil
}

// offset returns the start of the item i. The first item starts at 1.
func (x *index) offset(i int) int {
	v := 0
	for _, c := range x.offsets[i*x.offSize:][:x.offSize] {
		v = v<<8 | int(c)
	}
	return v
}

// item returns the item i. An item with a wrong position is empty.
func (x *index) item(i int) data.Bytes {
	start, end := x.offset(i), 0
	for start != 0 && end == 0 && i < x.count {
		i++
		end = x.offset(i)
	}
	end = min(end, len(x.items)+1)
	if start == 0 || end <= start {
		return nil
	}
	return x.items[start-1 : end-1]
}

// list returns all items. The items do not overlap.
func (x *index) list() [][]byte {
	items := make([][]byte, x.count)
	start := 0
	for i := range items {
		end := min(max(x.offset(i+1)-1, start), x.size)
		items[i] = x.items[start:end]
		start = end
	}
	return items
}

// part is a font, or one part of a CID font.
type part struct {
	fontDict
	program postscript.Program
}

// table has the contents of a CFF font.
type table struct {
	file       data.Bytes // the data from the start of the font
	isCFF2     bool
	names      index
	strings    [][]byte
	globals    [][]byte
	glyphs     index
	top        part
	parts      []*part
	partSelect func(glyph int) int
	regions    []int
	charset    []uint16    // the string or the CID of each glyph
	cids       map[int]int // the glyph for each CID. It is nil if the glyphs have the numbers of the TrueType tables.
	encoding   *encoding
}

// readTable reads a CFF font.
//
// Parameters:
//   - b: the data from the start of the font.
//   - number: the number of the font in the data.
//   - isCFF2: use the second version of the format.
//   - pure: the font is not in an OpenType font.
func readTable(b data.Bytes, number int, isCFF2, pure bool) (*table, error) {
	t := &table{file: b, isCFF2: isCFF2}
	header := b.U8(2)
	version, smallest := 1, 4
	if isCFF2 {
		version, smallest = 2, 5
	}
	if len(b) < smallest || b.U8(0) != version || header < smallest || !isCFF2 && b.U8(3) > 4 {
		return nil, font.ErrFormat
	}
	var topDict data.Bytes
	var err error
	if isCFF2 {
		length := b.U16(3)
		if topDict = b.Slice(header, length); topDict == nil {
			return nil, font.ErrFont
		}
		err = t.readGlobals(header + length)
	} else {
		topDict, err = t.readNames(header, number, pure)
	}
	if err != nil {
		return nil, err
	}

	handlers := topHandlers
	if isCFF2 {
		handlers = topHandlers2
	}
	if err := t.readPart(&t.top, topDict, handlers); err != nil {
		return nil, err
	}
	top := &t.top.fontDict
	if top.charstrings == 0 {
		return nil, font.ErrFont
	}
	if t.glyphs, err = t.readIndex(int(top.charstrings)); err != nil {
		return nil, err
	}
	if top.isCID || isCFF2 {
		if err := t.readParts(); err != nil {
			return nil, err
		}
	}
	if isCFF2 || t.glyphs.count == 0 {
		return t, nil
	}
	if t.charset, err = t.readCharset(int(top.charset)); err != nil {
		return nil, err
	}
	if !top.isCID {
		t.encoding, err = t.readEncoding(int(top.encoding))
		return t, err
	}
	if pure {
		t.cids = firstGlyphs(t.charset)
	}
	return t, nil
}

// readNames reads the lists at the start of a CFF font, and returns the main dictionary.
//
// Parameters:
//   - start: the position.
//   - number: the number of the font.
//   - pure: the font is not in an OpenType font.
func (t *table) readNames(start, number int, pure bool) (data.Bytes, error) {
	wrong := font.ErrFont
	if pure {
		wrong = font.ErrFormat
	}
	var err error
	if t.names, err = t.readIndex(start); err != nil || t.names.count > 1 && t.names.size < t.names.count {
		return nil, wrong
	}
	dicts, err := t.readIndex(t.names.end)
	if err != nil {
		return nil, err
	}
	strings, err := t.readIndex(dicts.end)
	if err != nil {
		return nil, err
	}
	t.strings = strings.list()
	if err := t.readGlobals(strings.end); err != nil {
		return nil, err
	}
	if t.names.count > dicts.count || !pure && t.names.count > 1 || number >= dicts.count ||
		number > 0 && number >= t.names.count {
		return nil, font.ErrFont
	}
	return dicts.item(number), nil
}

// readGlobals reads the global subroutines at the start position.
func (t *table) readGlobals(start int) error {
	x, err := t.readIndex(start)
	if err == nil {
		t.globals = x.list()
	}
	return err
}

// readPart reads the dictionaries of a font or of a part of a font.
//
// Parameters:
//   - p: receives the properties.
//   - dict: the dictionary.
//   - h: the operators of the dictionary.
func (t *table) readPart(p *part, dict data.Bytes, h handlers[fontDict]) error {
	p.fontDict = newFontDict()
	limit := stackSize
	if t.isCFF2 {
		limit = stackSize2
	}
	if err := h.parse(&p.fontDict, dict, limit); err != nil {
		return err
	}
	if p.isCID {
		return nil
	}
	private := privateDict{regions: t.regions}
	private.BlueShift, private.BlueFuzz, private.BlueScale = 7, 1, 0.039625*fixed.One*1000
	if p.private != 0 && p.privateSize != 0 {
		b := t.file.Slice(int(p.private), int(p.privateSize))
		if b == nil {
			return font.ErrFont
		}
		h := privateHandlers1
		if t.isCFF2 {
			h = privateHandlers2
		}
		if err := h.parse(&private, b, limit+1); err != nil {
			return err
		}
	}
	private.BlueValues.Count &^= 1
	if private.Random = uint32(fixed.Abs(private.seed)); private.seed == 0 {
		private.Random = 987654321
	}
	p.program = postscript.Program{
		Kind: postscript.CFF, Private: private.Private, Globals: t.globals, Component: t.component,
		Regions: t.regions, Region: int(private.region), MaxStack: stackSize2,
	}
	if t.isCFF2 {
		p.program.Kind = postscript.CFF2
	}
	if private.subroutines != 0 {
		x, err := t.readIndex(int(p.private + private.subroutines))
		if err != nil {
			return err
		}
		p.program.Locals = x.list()
	}
	return nil
}

// setBiases sets the numbers to add to the indexes of the subroutines. They depend on the main dictionary.
func (t *table) setBiases(p *part) {
	if t.top.charstringType != 1 {
		p.program.GlobalBias, p.program.LocalBias = postscript.Bias(len(t.globals)), postscript.Bias(len(p.program.Locals))
	}
}

// readParts reads the parts of a CID font or of a CFF2 font.
func (t *table) readParts() error {
	if err := t.readRegions(int(t.top.variations)); err != nil {
		return err
	}
	x, err := t.readIndex(int(t.top.fontDict.parts))
	if err != nil {
		return err
	}
	if x.count > maxParts {
		return font.ErrFont
	}
	handlers := topHandlers
	if t.isCFF2 {
		handlers = partHandlers2
	}
	t.parts = make([]*part, x.count)
	for i := range t.parts {
		t.parts[i] = &part{}
		if err := t.readPart(t.parts[i], x.item(i), handlers); err != nil {
			return err
		}
	}
	if t.isCFF2 && x.count <= 1 {
		t.partSelect = func(int) int { return 0 }
		return nil
	}
	return t.readPartSelect(int(t.top.fontDict.partSelect))
}

// readRegions reads the number of the regions for each index of a variable font.
func (t *table) readRegions(start int) error {
	if start == 0 {
		return nil
	}
	start += 2
	b := t.file
	if b.U16(start) != 1 {
		return font.ErrFont
	}
	t.regions = make([]int, b.U16(start+6))
	for i := range t.regions {
		t.regions[i] = b.U16(start + int(b.U32(start+8+4*i)) + 4)
	}
	return nil
}

// readPartSelect reads the table that connects each glyph with a part of the font.
func (t *table) readPartSelect(start int) error {
	b := t.file.From(start)
	switch b.U8(0) {
	case 0:
		list := b.Slice(1, t.glyphs.count)
		if list == nil {
			return font.ErrFont
		}
		t.partSelect = list.U8
	case 3:
		ranges := b.U16(1)
		list := b.Slice(3, 3*ranges+2)
		if list == nil || ranges == 0 {
			return font.ErrFont
		}
		t.partSelect = func(glyph int) int {
			if glyph < list.U16(0) {
				return 0
			}
			for i := range ranges {
				if glyph < list.U16(3*i+3) {
					return list.U8(3*i + 2)
				}
			}
			return 0
		}
	default:
		return font.ErrFont
	}
	return nil
}

// readCharset reads the names or the CIDs of the glyphs. The numbers from 0 to 2 are for standard lists.
func (t *table) readCharset(start int) ([]uint16, error) {
	count := t.glyphs.count
	standard := expertSubsetCharset
	switch start {
	case 0:
		standard = make([]uint16, 229)
		for i := range standard {
			standard[i] = uint16(i)
		}
	case 1:
		standard = expertCharset
	case 2:
	default:
		return t.readOwnCharset(start, count)
	}
	if count > len(standard) {
		return nil, font.ErrFont
	}
	return standard[:count], nil
}

// readOwnCharset reads a list for count glyphs from the font.
func (t *table) readOwnCharset(start, count int) ([]uint16, error) {
	b := t.file.From(start)
	format := b.U8(0)
	b = b.From(1)
	list := make([]uint16, 1, count)
	switch format {
	case 0:
		if !b.Has(0, 2*(count-1)) {
			return nil, font.ErrFont
		}
		for i := range count - 1 {
			list = append(list, uint16(b.U16(2*i)))
		}
	case 1, 2:
		size := 2 + format
		for ; len(list) < count; b = b.From(size) {
			if !b.Has(0, size) {
				return nil, font.ErrFont
			}
			first, more := b.U16(0), b.U8(2)
			if format == 2 {
				more = b.U16(2)
			}
			for v := first; v <= min(first+more, 0xFFFF) && len(list) < count; v++ {
				list = append(list, uint16(v))
			}
		}
	default:
		return nil, font.ErrFont
	}
	return list, nil
}

// firstGlyphs returns the first glyph for each string or CID.
func firstGlyphs(charset []uint16) map[int]int {
	glyphs := make(map[int]int, len(charset))
	for g := len(charset) - 1; g >= 0; g-- {
		glyphs[int(charset[g])] = g
	}
	return glyphs
}

// encoding is a font.Mapping for characters with one byte.
type encoding struct {
	id     font.Encoding
	number int // the number of the encoding on the Adobe platform
	glyphs [256]int
}

// Index implements the interface font.Mapping.
func (e *encoding) Index(code uint32) int {
	if code < 256 {
		return e.glyphs[code]
	}
	return 0
}

// Next implements the interface font.Mapping.
func (e *encoding) Next(code uint32) (uint32, int) {
	for code < 255 {
		code++
		if g := e.glyphs[code]; g != 0 {
			return code, g
		}
	}
	return code, 0
}

// readEncoding reads the glyphs for the characters. The numbers 0 and 1 are for standard encodings. The result is nil if
// the encoding is empty.
func (t *table) readEncoding(start int) (*encoding, error) {
	if start > 1 {
		return t.readOwnEncoding(start)
	}
	e, standard := &encoding{id: font.EncodingAdobeStandard}, &psnames.StandardEncoding
	if start == 1 {
		e, standard = &encoding{id: font.EncodingAdobeExpert, number: 1}, &psnames.ExpertEncoding
	}
	glyphs := firstGlyphs(t.charset)
	found := false
	for code, name := range standard {
		if start == 1 && code == 175 {
			// The C library has the string of a different character here.
			name = 312
		}
		if name != 0 {
			e.glyphs[code] = glyphs[int(name)]
			found = found || e.glyphs[code] != 0
		}
	}
	if !found {
		return nil, nil
	}
	return e, nil
}

// readOwnEncoding reads an encoding from the font.
func (t *table) readOwnEncoding(start int) (*encoding, error) {
	b := t.file.From(start)
	format, count := b.U8(0), b.U8(1)
	b = b.From(2)
	size := 1 + format&0x7F
	if size > 2 || !b.Has(0, count*size) {
		return nil, font.ErrFont
	}
	e := &encoding{id: font.EncodingAdobeCustom, number: 2}
	glyph, longest := 1, 0
	for i := range count {
		first, more := b.U8(i*size), 0
		if size == 2 {
			more = b.U8(2*i + 1)
		}
		longest = max(longest, more+1)
		for code := first; code <= first+more; code++ {
			if glyph < len(t.charset) && code < 256 {
				e.glyphs[code] = glyph
			}
			glyph++
		}
	}
	if format&0x80 != 0 {
		// Some characters use a glyph that already has a different character.
		b = b.From(count * size)
		glyphs := firstGlyphs(t.charset)
		for i := range b.U8(0) {
			if !b.Has(1+3*i, 3) {
				return nil, font.ErrFont
			}
			if g, ok := glyphs[b.U16(2+3*i)]; ok {
				e.glyphs[b.U8(1+3*i)] = g
			}
		}
	}
	if size == 2 && longest == 0 {
		return nil, nil
	}
	return e, nil
}

// text returns a string of the font, or an empty string.
func (t *table) text(id int64) string {
	if id < 0 || id >= noString {
		return ""
	}
	if id < int64(len(psnames.Strings)) {
		return psnames.Strings[id]
	}
	i := int(id) - len(psnames.Strings)
	if i >= len(t.strings) {
		return ""
	}
	// The C library uses the next string for an empty string.
	for i < len(t.strings)-1 && len(t.strings[i]) == 0 {
		i++
	}
	name, _, _ := bytes.Cut(t.strings[i], []byte{0})
	return string(name)
}

// component returns the program of the glyph for a character in the standard encoding of Adobe.
func (t *table) component(code int) ([]byte, bool) {
	if code < 0 || code > 255 {
		return nil, false
	}
	for g, name := range t.charset {
		if name == psnames.StandardEncoding[code] {
			return t.glyphs.item(g), true
		}
	}
	return nil, false
}
