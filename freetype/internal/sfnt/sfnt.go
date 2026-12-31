// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/sfnt/sfobjs.c, src/sfnt/ttload.c and src/sfnt/ttmtx.c of FreeType 2.14.3.

// Package sfnt reads the tables that TrueType and OpenType fonts share.
package sfnt

import (
	"github.com/avsuite-go/imagelibs/freetype/internal/data"
	"github.com/avsuite-go/imagelibs/freetype/internal/fixed"
	"github.com/avsuite-go/imagelibs/freetype/internal/font"
	"github.com/avsuite-go/imagelibs/freetype/internal/outline"
	"github.com/avsuite-go/imagelibs/freetype/internal/psnames"
)

// These tags are at the start of a font file.
const (
	TagTrueType1 = 0x00010000
	TagTrueType2 = 0x00020000
	TagOTTO      = 'O'<<24 | 'T'<<16 | 'T'<<8 | 'O'
	TagTrue      = 't'<<24 | 'r'<<16 | 'u'<<8 | 'e'
	tagTyp1      = 't'<<24 | 'y'<<16 | 'p'<<8 | '1'
	tagTTCF      = 't'<<24 | 't'<<16 | 'c'<<8 | 'f'
	tagWOFF      = 'w'<<24 | 'O'<<16 | 'F'<<8 | 'F'
	TagKbd       = 0xA5<<24 | 'k'<<16 | 'b'<<8 | 'd'
	TagLst       = 0xA5<<24 | 'l'<<16 | 's'<<8 | 't'
)

// table is an entry of the table directory.
type table struct {
	tag            uint32
	offset, length int
}

// metricsHeader has the necessary fields of the tables "hhea" and "vhea".
type metricsHeader struct {
	ascender, descender, lineGap int64
	advanceMax                   int64
	count                        int // the number of glyphs with their own advance
	table                        data.Bytes
}

// readMetricsHeader reads the table "hhea" or "vhea".
//
// Parameters:
//   - b: the table.
//   - metrics: the table "hmtx" or "vmtx".
func readMetricsHeader(b, metrics data.Bytes) *metricsHeader {
	return &metricsHeader{
		ascender: int64(b.I16(4)), descender: int64(b.I16(6)), lineGap: int64(b.I16(8)),
		advanceMax: int64(b.U16(10)), count: b.U16(34), table: metrics,
	}
}

// glyph returns the bearing and the advance of a glyph.
func (h *metricsHeader) glyph(g int) (bearing, advance int64) {
	if h.count == 0 {
		return 0, 0
	}
	if g < h.count {
		if !h.table.Has(4*g, 4) {
			return 0, 0
		}
		return int64(h.table.I16(4*g + 2)), int64(h.table.U16(4 * g))
	}
	last := 4 * (h.count - 1)
	return int64(h.table.I16(last + 4 + 2*(g-h.count))), int64(h.table.U16(last))
}

// Font has the tables of a TrueType or OpenType font.
type Font struct {
	font.Info
	FormatTag uint32
	HeadFlags int  // the flags of the table "head"
	LongLoca  bool // the table "loca" has numbers with 32 bits

	file        data.Bytes
	tables      []table
	hhea, vhea  *metricsHeader
	selectors   *selectors
	postFormat  uint32
	names       []string
	namesLoaded bool
	kern        []kernTable
	strikes     []strike
}

// Table returns a table, or nil if the font does not have it.
//
// Parameters:
//   - tag: the name, which has 4 letters.
func (f *Font) Table(tag string) data.Bytes {
	t := f.find(tag)
	if t == nil {
		return nil
	}
	return f.file.Slice(t.offset, t.length)
}

// find returns the directory entry of a table that is not empty, or nil.
func (f *Font) find(tag string) *table {
	want := uint32(font.MakeEncoding(tag))
	for i := range f.tables {
		if f.tables[i].tag == want && f.tables[i].length != 0 {
			return &f.tables[i]
		}
	}
	return nil
}

// Gap returns the data from the start of a table to the start of the next table or the end of the file. Some fonts give
// a length that is too small.
func (f *Font) Gap(tag string) data.Bytes {
	t := f.find(tag)
	if t == nil {
		return nil
	}
	end := len(f.file)
	for _, other := range f.tables {
		if other.offset > t.offset {
			end = min(end, other.offset)
		}
	}
	return f.file[t.offset:end]
}

// Checksum returns the sum of all numbers in a table.
func Checksum(b data.Bytes) uint32 {
	sum := uint32(0)
	for ; len(b) > 3; b = b[4:] {
		sum += b.U32(0)
	}
	for i, c := range b {
		sum += uint32(c) << (24 - 8*i)
	}
	return sum
}

// Open reads the tables of a font.
//
// Parameters:
//   - file: the contents of the file.
//   - index: the number of the font in a collection. It is 0 for other files.
func Open(file []byte, index int) (*Font, error) {
	b := data.Bytes(file)
	if b.U32(0) == tagWOFF {
		var err error
		if b, err = unpackWOFF(b); err != nil {
			return nil, err
		}
	}
	start, faces := 0, 1
	switch b.U32(0) {
	case TagTrueType1, TagTrueType2, TagOTTO, TagTrue, tagTyp1, TagKbd, TagLst:
		if index != 0 {
			return nil, font.ErrFormat
		}
	case tagTTCF:
		faces = b.I32(8)
		if faces <= 0 || faces > len(b)/(28+4) {
			return nil, font.ErrFont
		}
		if index < 0 || index >= faces {
			return nil, font.ErrFormat
		}
		start = int(b.U32(12 + 4*index))
	default:
		return nil, font.ErrFormat
	}
	f := &Font{file: b}
	f.Faces = faces
	if err := f.readDirectory(start); err != nil {
		return nil, err
	}
	if err := f.readTables(); err != nil {
		return nil, err
	}
	return f, nil
}

// readDirectory reads the list of the tables at the position start.
func (f *Font) readDirectory(start int) error {
	b := f.file
	f.FormatTag = b.U32(start)
	count := b.U16(start + 4)
	seen := map[uint32]bool{}
	for i := range count {
		entry := start + 12 + 16*i
		if !b.Has(entry, 16) {
			break
		}
		t := table{tag: b.U32(entry), offset: int(b.U32(entry + 8)), length: int(b.U32(entry + 12))}
		if t.offset > len(b) {
			continue
		}
		if rest := len(b) - t.offset; t.length > rest {
			if t.tag != uint32(font.MakeEncoding("hmtx")) && t.tag != uint32(font.MakeEncoding("vmtx")) {
				continue
			}
			// The metrics of the first glyphs are usable.
			t.length = rest &^ 3
		}
		if !seen[t.tag] {
			seen[t.tag] = true
			f.tables = append(f.tables, t)
		}
	}
	if len(f.tables) == 0 {
		return font.ErrFormat
	}
	return nil
}

// readTables reads the tables with the general properties of the font.
func (f *Font) readTables() error {
	hasOutline := f.find("glyf") != nil || f.find("CFF ") != nil || f.find("CFF2") != nil
	head := f.Table("head")
	if head == nil && !hasOutline {
		head = f.Table("bhed")
	}
	if len(head) < 54 {
		return font.ErrFont
	}
	if f.find("CBLC") != nil || f.find("CBDT") != nil {
		hasOutline = false
	}
	f.HeadFlags = head.U16(16)
	f.UnitsPerEM = int64(head.U16(18))
	if f.UnitsPerEM < 16 || f.UnitsPerEM > 16384 {
		return font.ErrFont
	}
	f.Box = outline.Box{XMin: int64(head.I16(36)), YMin: int64(head.I16(38)),
		XMax: int64(head.I16(40)), YMax: int64(head.I16(42))}
	macStyle := head.U16(44)
	f.LongLoca = head.I16(50) != 0

	maxp := f.Table("maxp")
	if len(maxp) < 6 {
		return font.ErrFont
	}
	f.Glyphs = maxp.U16(4)

	post := f.Table("post")
	if len(post) >= 32 {
		f.postFormat = post.U32(0)
		f.HasNames = f.postFormat != 0x30000
		f.UnderlineThickness = int64(post.I16(10))
		f.UnderlinePosition = int64(post.I16(8)) - f.UnderlineThickness/2
		f.FixedWidth = post.U32(12) != 0
	}

	if err := f.readMetrics(&hasOutline); err != nil {
		return err
	}
	f.readOS2()
	f.kern = readKerning(f.Table("kern"))
	f.HasKerning = len(f.kern) > 0
	f.readNames()
	f.readStrikes()

	f.SFNT, f.Scalable = true, hasOutline || len(f.strikes) == 0
	f.Vertical = f.vhea != nil
	if hasOutline && f.OS2 != nil {
		f.Italic = f.OS2.Selection&(1<<9|1) != 0
		f.Bold = f.OS2.Selection&(1<<5) != 0
	} else {
		f.Bold, f.Italic = macStyle&1 != 0, macStyle&2 != 0
	}
	f.setLineMetrics()
	f.Charmaps = readCharmaps(f.Table("cmap"), &f.Info)
	f.selectors = readSelectors(f.Table("cmap"))
	f.addNameCharmap()
	return nil
}

// readMetrics reads the tables with the advances of the glyphs.
//
// Parameters:
//   - hasOutline: set to false if the font has no metrics.
func (f *Font) readMetrics(hasOutline *bool) error {
	hhea, hmtx := f.Table("hhea"), f.Table("hmtx")
	switch {
	case hhea != nil && hmtx == nil:
		return font.ErrFont
	case hhea != nil:
		f.hhea = readMetricsHeader(hhea, hmtx)
	case f.FormatTag == TagTrue:
		*hasOutline = false
		f.hhea = &metricsHeader{}
	case f.find("bhed") == nil:
		return font.ErrFont
	default:
		f.hhea = &metricsHeader{}
	}
	if vhea, vmtx := f.Table("vhea"), f.Table("vmtx"); vhea != nil && vmtx != nil {
		f.vhea = readMetricsHeader(vhea, vmtx)
	}
	return nil
}

// readOS2 reads the table "OS/2".
func (f *Font) readOS2() {
	b := f.Table("OS/2")
	version := b.U16(0)
	need := 78
	switch {
	case version >= 5:
		need = 100
	case version >= 2:
		need = 96
	case version >= 1:
		need = 86
	}
	if len(b) < need || version == 0xFFFF {
		return
	}
	f.OS2 = &font.OS2{
		Weight: b.U16(4), Selection: b.U16(62),
		StrikeoutSize: int64(b.I16(26)), StrikeoutPosition: int64(b.I16(28)),
		Ascender: int64(b.I16(68)), Descender: int64(b.I16(70)), LineGap: int64(b.I16(72)),
		WindowsAscender: int64(b.I16(74)), WindowsDescender: int64(b.I16(76)),
	}
}

// setLineMetrics selects the ascender, the descender and the line height from the tables "OS/2" and "hhea".
func (f *Font) setLineMetrics() {
	set := func(ascender, descender, gap int64) {
		f.Ascender, f.Descender = ascender, descender
		f.Height = int64(int16(ascender - descender + gap))
	}
	o := f.OS2
	switch {
	case o != nil && o.Selection&(1<<7) != 0:
		set(o.Ascender, o.Descender, o.LineGap)
	case f.hhea.ascender != 0 || f.hhea.descender != 0 || o == nil:
		set(f.hhea.ascender, f.hhea.descender, f.hhea.lineGap)
	case o.Ascender != 0 || o.Descender != 0:
		set(o.Ascender, o.Descender, o.LineGap)
	default:
		set(o.WindowsAscender, int64(-int16(o.WindowsDescender)), 0)
	}
	if f.Height < 0 {
		f.Height = -f.Height
	}
	f.MaxAdvance = int64(int16(f.hhea.advanceMax))
}

// addNameCharmap adds a Unicode character map that uses the names of the glyphs, if the font has no such map.
func (f *Font) addNameCharmap() {
	for _, m := range f.Charmaps {
		if m.Encoding == font.EncodingUnicode || m.Encoding == font.EncodingSymbol {
			return
		}
	}
	if !f.HasNames {
		return
	}
	if m := psnames.NewCharmap(f.Glyphs, f.GlyphName); m != nil {
		f.Charmaps = append(f.Charmaps, &font.Charmap{Mapping: checked{m, &f.Info}, Platform: 3, ID: 1, Encoding: font.EncodingUnicode})
	}
}

// HorizontalMetrics returns the left bearing and the advance of a glyph.
func (f *Font) HorizontalMetrics(g int) (bearing, advance int64) { return f.hhea.glyph(g) }

// VerticalMetrics returns the top bearing and the vertical advance of a glyph.
//
// Parameters:
//   - g: the glyph.
//   - yMax: the top of the glyph. It is necessary if the font has no vertical metrics.
func (f *Font) VerticalMetrics(g int, yMax int64) (bearing, advance int64) {
	if f.vhea != nil {
		return f.vhea.glyph(g)
	}
	ascender, descender := f.VerticalExtent()
	return int64(int16(ascender - yMax)), int64(uint16(fixed.Abs(ascender - descender)))
}

// VerticalExtent returns the ascender and the descender that replace the vertical metrics.
func (f *Font) VerticalExtent() (ascender, descender int64) {
	if f.OS2 != nil {
		return f.OS2.Ascender, f.OS2.Descender
	}
	return f.hhea.ascender, f.hhea.descender
}

// VerticalAdvances tells if the font has an advance for vertical text.
func (f *Font) VerticalAdvances() bool { return f.vhea != nil && f.vhea.count > 0 }

// Rest returns the data from the start of a table to the end of the file, or nil if the font does not have the table.
func (f *Font) Rest(tag string) data.Bytes {
	if t := f.find(tag); t != nil {
		return f.file[t.offset:]
	}
	return nil
}

// HorizontalAdvances tells if the font has an advance for each glyph.
func (f *Font) HorizontalAdvances() bool { return f.hhea.count > 0 }
