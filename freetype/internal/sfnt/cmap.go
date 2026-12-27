// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/sfnt/ttcmap.c and src/sfnt/sfobjs.c of FreeType 2.14.3.

package sfnt

import (
	"math"
	"sort"

	"github.com/avsuite-go/imagelibs/freetype/internal/data"
	"github.com/avsuite-go/imagelibs/freetype/internal/font"
)

// encodings connects the numbers in the table "cmap" with an encoding. The number -1 is for all numbers.
var encodings = []struct {
	platform, id int
	encoding     font.Encoding
}{
	{platformISO, -1, font.EncodingUnicode},
	{platformUnicode, -1, font.EncodingUnicode},
	{platformMacintosh, 0, font.EncodingAppleRoman},
	{platformMicrosoft, 0, font.EncodingSymbol},
	{platformMicrosoft, 10, font.EncodingUnicode},
	{platformMicrosoft, 1, font.EncodingUnicode},
	{platformMicrosoft, 2, font.EncodingSJIS},
	{platformMicrosoft, 3, font.EncodingPRC},
	{platformMicrosoft, 4, font.EncodingBig5},
	{platformMicrosoft, 5, font.EncodingWansung},
	{platformMicrosoft, 6, font.EncodingJohab},
}

// findEncoding returns the encoding for the numbers in the table "cmap", or 0.
func findEncoding(platform, id int) font.Encoding {
	for _, e := range encodings {
		if e.platform == platform && (e.id == id || e.id < 0) {
			return e.encoding
		}
	}
	return 0
}

// cmapReaders has the function that reads each format of a character map. The result is nil if the map is damaged.
var cmapReaders = map[int]func(b data.Bytes) font.Mapping{
	0: readFormat0, 2: readFormat2, 4: readFormat4, 6: readFormat6,
	8: readFormat8, 10: readFormat10, 12: readFormat12, 13: readFormat13,
}

// readCharmaps reads all character maps of the table "cmap".
//
// Parameters:
//   - b: the table.
//   - info: the font. It can get a different number of glyphs later.
func readCharmaps(b data.Bytes, info *font.Info) []*font.Charmap {
	var maps []*font.Charmap
	for i := range b.U16(2) {
		e := 4 + 8*i
		if !b.Has(e, 8) {
			break
		}
		platform, id, offset := b.U16(e), b.U16(e+2), int(b.U32(e+4))
		if offset == 0 || !b.Has(offset, 2) {
			continue
		}
		format := b.U16(offset)
		read := cmapReaders[format]
		if read == nil {
			continue
		}
		if m := read(b[offset:]); m != nil {
			full := platform == platformMicrosoft && id == 10 || platform == platformUnicode && id == 4 ||
				platform == platformUnicode && id == 6 && format == 13
			maps = append(maps, &font.Charmap{Mapping: checked{m, info}, Platform: platform, ID: id,
				Encoding: findEncoding(platform, id), Full: full})
		}
	}
	return maps
}

// checked hides the glyphs of a Mapping that the font does not have.
type checked struct {
	font.Mapping
	info *font.Info
}

// Index implements the interface font.Mapping.
func (c checked) Index(code uint32) int {
	if g := c.Mapping.Index(code); g < c.info.Glyphs {
		return g
	}
	return 0
}

// Next implements the interface font.Mapping.
func (c checked) Next(code uint32) (uint32, int) {
	for {
		next, g := c.Mapping.Next(code)
		if g == 0 || g < c.info.Glyphs {
			return next, g
		}
		code = next
		if m, ok := c.Mapping.(*groups); ok {
			// The other glyphs of the range have larger numbers, thus they are not in the font.
			code = m.list[m.find(code)].last
		}
	}
}

// trimmed is a list of glyphs for consecutive characters.
type trimmed struct {
	first  uint32
	count  uint32
	glyphs data.Bytes
	size   int // the number of bytes for each glyph
}

// at returns the glyph at an index of the list.
func (t *trimmed) at(i uint32) int {
	if t.size == 1 {
		return t.glyphs.U8(int(i))
	}
	return t.glyphs.U16(2 * int(i))
}

// Index implements the interface font.Mapping.
func (t *trimmed) Index(code uint32) int {
	if i := code - t.first; code >= t.first && i < t.count {
		return t.at(i)
	}
	return 0
}

// Next implements the interface font.Mapping.
func (t *trimmed) Next(code uint32) (uint32, int) {
	i := uint32(0)
	if code >= t.first {
		i = code - t.first + 1
	}
	for ; i < t.count; i++ {
		if g := t.at(i); g != 0 {
			return t.first + i, g
		}
	}
	return 0, 0
}

// readFormat0 reads a list of 256 glyphs.
func readFormat0(b data.Bytes) font.Mapping {
	if length := b.U16(2); length < 262 || length > len(b) {
		return nil
	}
	return &trimmed{count: 256, glyphs: b[6:], size: 1}
}

// readFormat6 reads a list of glyphs with 16-bit characters.
func readFormat6(b data.Bytes) font.Mapping {
	count := b.U16(8)
	if length := b.U16(2); length > len(b) || length < 10+2*count {
		return nil
	}
	return &trimmed{first: uint32(b.U16(6)), count: uint32(count), glyphs: b.From(10), size: 2}
}

// readFormat10 reads a list of glyphs with 32-bit characters.
func readFormat10(b data.Bytes) font.Mapping {
	length, count := int(b.U32(4)), int(b.U32(16))
	if length > len(b) || length < 20 || (length-20)/2 < count {
		return nil
	}
	return &trimmed{first: b.U32(12), count: uint32(count), glyphs: b[20:], size: 2}
}

// format2 is a map for characters with one or two bytes.
type format2 struct{ b data.Bytes }

// readFormat2 reads a map for characters with one or two bytes.
func readFormat2(b data.Bytes) font.Mapping {
	length := b.U16(2)
	if length > len(b) || length < 6+512 {
		return nil
	}
	headers := 0
	for i := range 256 {
		headers = max(headers, b.U16(6+2*i)>>3)
	}
	glyphs := 518 + (headers+1)*8
	if glyphs > len(b) {
		return nil
	}
	for i := range headers + 1 {
		p := 518 + 8*i
		count, offset := b.U16(p+2), b.U16(p+6)
		if count == 0 || offset == 0 {
			continue
		}
		if ids := p + 6 + offset; ids < glyphs || ids+2*count > length {
			return nil
		}
	}
	return format2{b}
}

// Index implements the interface font.Mapping.
func (m format2) Index(code uint32) int {
	if code >= 0x10000 {
		return 0
	}
	high, low := int(code>>8), int(code&0xFF)
	sub := 518
	if high == 0 {
		// The character must have only one byte.
		if m.b.U16(6+2*low) != 0 {
			return 0
		}
	} else if sub += m.b.U16(6+2*high) &^ 7; sub == 518 {
		return 0
	}
	first, count, delta, offset := m.b.U16(sub), m.b.U16(sub+2), m.b.I16(sub+4), m.b.U16(sub+6)
	if i := low - first; i >= 0 && i < count && offset != 0 {
		if g := m.b.U16(sub + 6 + offset + 2*i); g != 0 {
			return (g + delta) & 0xFFFF
		}
	}
	return 0
}

// Next implements the interface font.Mapping.
func (m format2) Next(code uint32) (uint32, int) {
	for code++; code < 0x10000; code++ {
		if g := m.Index(code); g != 0 {
			return code, g
		}
	}
	return 0, 0
}

// segment is a range of characters in a map with format 4.
type segment struct {
	first, last int
	delta       int
	glyphs      int // the position of the list of glyphs, or 0
}

// format4 is the usual map for characters with 16 bits.
type format4 struct {
	b        data.Bytes
	segments []segment
	unsorted bool
	overlaps bool
}

// readFormat4 reads the usual map for characters with 16 bits.
func readFormat4(b data.Bytes) font.Mapping {
	count := b.U16(6) / 2
	if len(b) < 16 || len(b) < 16+8*count {
		return nil
	}
	m := &format4{b: b, segments: make([]segment, count)}
	for i := range m.segments {
		p := 16 + 2*count + 2*i
		s := segment{first: b.U16(p), last: b.U16(14 + 2*i), delta: b.I16(p + 2*count)}
		if s.first > s.last {
			return nil
		}
		if i > 0 && s.first <= m.segments[i-1].last {
			if m.segments[i-1].first > s.first || m.segments[i-1].last > s.last {
				m.unsorted = true
			} else {
				m.overlaps = true
			}
		}
		p += 4 * count
		// Some fonts have an incorrect last segment.
		isEnd := i == count-1 && s.first == 0xFFFF && s.last == 0xFFFF
		if offset := b.U16(p); offset != 0 {
			s.glyphs = p + offset
			switch {
			case !isEnd && (offset == 0xFFFF || s.glyphs < 16+8*count || !b.Has(s.glyphs, 2*(s.last-s.first+1))):
				return nil
			case isEnd && offset == 0xFFFF:
				s.last = -1
			case isEnd && !b.Has(s.glyphs, 2):
				s.delta, s.glyphs = 1, 0
			}
		}
		m.segments[i] = s
	}
	return m
}

// glyph returns the glyph for a character in a segment.
func (m *format4) glyph(s *segment, code int) int {
	if s.glyphs == 0 {
		return (code + s.delta) & 0xFFFF
	}
	if g := m.b.U16(s.glyphs + 2*(code-s.first)); g != 0 {
		return (g + s.delta) & 0xFFFF
	}
	return 0
}

// Index implements the interface font.Mapping.
func (m *format4) Index(code uint32) int {
	if code > 0xFFFF {
		return 0
	}
	c := int(code)
	i := 0
	if m.unsorted {
		for i < len(m.segments) && c > m.segments[i].last {
			i++
		}
	} else {
		lo, hi := 0, len(m.segments)
		for lo < hi {
			i = (lo + hi) / 2
			if s := &m.segments[i]; c < s.first {
				hi = i
			} else if c > s.last {
				lo = i + 1
			} else {
				break
			}
		}
		if lo >= hi {
			return 0
		}
		for m.overlaps && i > 0 && c <= m.segments[i-1].last {
			i--
		}
	}
	if i == len(m.segments) || c < m.segments[i].first {
		return 0
	}
	return m.glyph(&m.segments[i], c)
}

// Next implements the interface font.Mapping.
func (m *format4) Next(code uint32) (uint32, int) {
	if code >= 0xFFFF {
		return 0, 0
	}
	c := int(code) + 1
	for i := range m.segments {
		s := &m.segments[i]
		c = max(c, s.first)
		for ; c <= s.last; c++ {
			if g := m.glyph(s, c); g != 0 {
				return uint32(c), g
			}
		}
	}
	return 0, 0
}

// group is a range of characters with 32 bits.
type group struct{ first, last, glyph uint32 }

// groups is a sorted list of ranges.
type groups struct {
	list []group
	same bool // all characters of a range have the same glyph
}

// readGroups reads a list of ranges.
//
// Parameters:
//   - b: the list.
//   - count: the number of ranges.
//   - same: all characters of a range have the same glyph.
func readGroups(b data.Bytes, count uint32, same bool) font.Mapping {
	if uint64(count)*12 > uint64(len(b)) {
		return nil
	}
	m := &groups{make([]group, count), same}
	for i := range m.list {
		g := group{b.U32(12 * i), b.U32(12*i + 4), b.U32(12*i + 8)}
		if g.first > g.last || i > 0 && g.first <= m.list[i-1].last {
			return nil
		}
		m.list[i] = g
	}
	return m
}

// readFormat8 reads a map with characters of 16 and 32 bits.
func readFormat8(b data.Bytes) font.Mapping {
	if length := b.U32(4); length < 8208 || uint64(length) > uint64(len(b)) {
		return nil
	}
	return readGroups(b[8208:], b.U32(8204), false)
}

// readFormat12 reads the usual map for characters with 32 bits.
func readFormat12(b data.Bytes) font.Mapping { return readLongMap(b, false) }

// readFormat13 reads a map whose ranges have the same glyph for all characters.
func readFormat13(b data.Bytes) font.Mapping { return readLongMap(b, true) }

// readLongMap reads a map with the format 12 or 13.
//
// Parameters:
//   - b: the map.
//   - same: all characters of a range have the same glyph.
func readLongMap(b data.Bytes, same bool) font.Mapping {
	length, count := b.U32(4), b.U32(12)
	if length < 16 || uint64(length) > uint64(len(b)) || (length-16)/12 < count {
		return nil
	}
	return readGroups(b[16:], count, same)
}

// find returns the index of the first range that ends at or after a character.
func (m *groups) find(code uint32) int {
	return sort.Search(len(m.list), func(i int) bool { return m.list[i].last >= code })
}

// glyph returns the glyph of a character in a range.
func (m *groups) glyph(g *group, code uint32) int {
	if m.same {
		return int(g.glyph)
	}
	if v := uint64(g.glyph) + uint64(code-g.first); v <= math.MaxUint32 {
		return int(v)
	}
	return 0
}

// Index implements the interface font.Mapping.
func (m *groups) Index(code uint32) int {
	if i := m.find(code); i < len(m.list) && code >= m.list[i].first {
		return m.glyph(&m.list[i], code)
	}
	return 0
}

// Next implements the interface font.Mapping.
func (m *groups) Next(code uint32) (uint32, int) {
	if code == math.MaxUint32 {
		return 0, 0
	}
	code++
	for i := m.find(code); i < len(m.list); i++ {
		g := &m.list[i]
		code = max(code, g.first)
		glyph := m.glyph(g, code)
		if glyph == 0 && !m.same && code < g.last {
			// Only the first glyph of a range can be 0.
			code++
			glyph = m.glyph(g, code)
		}
		if glyph != 0 {
			return code, glyph
		}
	}
	return 0, 0
}
