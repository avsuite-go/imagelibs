// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/sfnt/ttcmap.c of FreeType 2.14.3.

package sfnt

import (
	"sort"

	"github.com/avsuite-go/imagelibs/freetype/internal/data"
)

// These are the sizes of the records in a character map with the format 14.
const (
	selectorSize = 11
	rangeSize    = 4
	mappingSize  = 5
)

// selectors is the character map with the format 14. It has the glyphs for characters with a variation selector.
type selectors struct{ b data.Bytes }

// readSelectors finds the character map with the format 14 in the table "cmap". The result is nil if there is no such map
// or if the map is damaged.
func readSelectors(b data.Bytes) *selectors {
	const variants = 5
	for i := range b.U16(2) {
		e := 4 + 8*i
		if offset := int(b.U32(e + 4)); offset != 0 && b.U16(e) == platformUnicode && b.U16(e+2) == variants && b.U16(offset) == 14 {
			if s := (&selectors{b.From(offset)}); s.valid() {
				return s
			}
		}
	}
	return nil
}

// valid tells if the map is correct.
func (s *selectors) valid() bool {
	length, count := int(s.b.U32(2)), int(s.b.U32(6))
	if length > len(s.b) || length < 10 || (length-10)/selectorSize < count {
		return false
	}
	for i := range count {
		e := 10 + selectorSize*i
		usual, own := int(s.b.U32(e+3)), int(s.b.U32(e+7))
		if usual >= length || own >= length || s.b.U24(e) == 0 || i > 0 && s.b.U24(e) <= s.b.U24(e-selectorSize) ||
			usual != 0 && !s.sorted(usual, rangeSize) || own != 0 && !s.sorted(own, mappingSize) {
			return false
		}
	}
	return true
}

// last returns the last character of a record.
//
// Parameters:
//   - e: the position of the record.
//   - size: the size of the record. It gives the type of the record.
func (s *selectors) last(e, size int) int {
	if size == rangeSize {
		return s.b.U24(e) + s.b.U8(e+3)
	}
	return s.b.U24(e)
}

// sorted tells if a list of records is complete and in the correct sequence.
//
// Parameters:
//   - start: the position of the list.
//   - size: the size of a record.
func (s *selectors) sorted(start, size int) bool {
	if !s.b.Has(start, 4) || int(s.b.U32(start)) > (len(s.b)-start-4)/size {
		return false
	}
	previous := -1
	for i := range int(s.b.U32(start)) {
		e := start + 4 + size*i
		last := s.last(e, size)
		if s.b.U24(e) <= previous || last >= 0x110000 {
			return false
		}
		previous = last
	}
	return true
}

// find returns the position of the record for a character, or -1.
//
// Parameters:
//   - start: the position of the list, or 0 if there is no list.
//   - size: the size of a record.
//   - code: the character.
func (s *selectors) find(start, size int, code uint32) int {
	if start == 0 {
		return -1
	}
	count := int(s.b.U32(start))
	i := sort.Search(count, func(i int) bool { return s.last(start+4+size*i, size) >= int(code) })
	if e := start + 4 + size*i; i < count && s.b.U24(e) <= int(code) {
		return e
	}
	return -1
}

// Variant implements the interface font.Selectors.
func (f *Font) Variant(code, selector uint32) (glyph int, usual bool) {
	s := f.selectors
	if s == nil {
		return 0, false
	}
	count := int(s.b.U32(6))
	i := sort.Search(count, func(i int) bool { return s.b.U24(10+selectorSize*i) >= int(selector) })
	e := 10 + selectorSize*i
	if i == count || s.b.U24(e) != int(selector) {
		return 0, false
	}
	if s.find(int(s.b.U32(e+3)), rangeSize, code) >= 0 {
		return 0, true
	}
	if e = s.find(int(s.b.U32(e+7)), mappingSize, code); e >= 0 {
		return s.b.U16(e + 3), false
	}
	return 0, false
}
