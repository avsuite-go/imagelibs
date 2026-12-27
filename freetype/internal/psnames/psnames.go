// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/psnames/psmodule.c of FreeType 2.14.3.

// Package psnames finds the characters of glyphs from their PostScript names.
package psnames

import (
	"cmp"
	_ "embed"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// variant is the bit that marks a glyph with a suffix, such as "A.small".
const variant = 1 << 31

//go:embed glyphlist.txt
var glyphList string

// adobe returns the characters of the Adobe Glyph List.
var adobe = sync.OnceValue(func() map[string]uint32 {
	list := make(map[string]uint32, 4500)
	for line := range strings.Lines(glyphList) {
		name, code, _ := strings.Cut(strings.TrimSpace(line), " ")
		value, err := strconv.ParseUint(code, 16, 32)
		if err == nil {
			list[name] = uint32(value)
		}
	}
	return list
})

// hexValue reads upper-case hexadecimal digits at the start of a string.
//
// Parameters:
//   - s: the string.
//   - limit: the maximum number of digits.
//
// The results are the value and the number of digits.
func hexValue(s string, limit int) (value uint32, count int) {
	for count < limit && count < len(s) {
		c := s[count]
		switch {
		case c >= '0' && c <= '9':
			value = value<<4 | uint32(c-'0')
		case c >= 'A' && c <= 'F':
			value = value<<4 | uint32(c-'A'+10)
		default:
			return value, count
		}
		count++
	}
	return value, count
}

// withSuffix adds the variant bit to a character if rest is a suffix. The second result is false if rest is not empty
// and not a suffix.
func withSuffix(value uint32, rest string) (uint32, bool) {
	if rest == "" {
		return value, true
	}
	return value | variant, rest[0] == '.'
}

// value returns the character for the name of a glyph, or 0.
func value(name string) uint32 {
	if hex, ok := strings.CutPrefix(name, "uni"); ok {
		if v, n := hexValue(hex, 4); n == 4 {
			if v, ok := withSuffix(v, hex[n:]); ok {
				return v
			}
		}
	}
	if hex, ok := strings.CutPrefix(name, "u"); ok {
		if v, n := hexValue(hex, 6); n >= 4 {
			if v, ok := withSuffix(v, hex[n:]); ok {
				return v
			}
		}
	}
	base, _, hasSuffix := strings.Cut(name, ".")
	if base == "" {
		return 0
	}
	v := adobe()[base]
	if hasSuffix {
		v |= variant
	}
	return v
}

// extra has the second characters of glyphs whose names have two characters in the Adobe Glyph List.
var extra = [...]struct {
	name string
	code uint32
}{
	{"Delta", 0x0394},
	{"Omega", 0x03A9},
	{"fraction", 0x2215},
	{"hyphen", 0x00AD},
	{"macron", 0x02C9},
	{"mu", 0x03BC},
	{"periodcentered", 0x2219},
	{"space", 0x00A0},
	{"Tcommaaccent", 0x021A},
	{"tcommaaccent", 0x021B},
}

// entry connects a character with a glyph.
type entry struct {
	code  uint32
	glyph int
}

// base returns the character without the variant bit.
func (e entry) base() uint32 { return e.code &^ variant }

// Charmap finds the glyph for a Unicode character with the names of the glyphs.
type Charmap struct{ entries []entry }

// NewCharmap makes a character map. The result is nil if no name belongs to a character.
//
// Parameters:
//   - count: the number of glyphs.
//   - name: returns the name of a glyph.
func NewCharmap(count int, name func(glyph int) string) *Charmap {
	var entries []entry
	var extraGlyph [len(extra)]int
	var used [len(extra)]bool
	for i := range extraGlyph {
		extraGlyph[i] = -1
	}
	for g := range count {
		s := name(g)
		if s == "" {
			continue
		}
		for i, e := range extra {
			if e.name == s && extraGlyph[i] < 0 {
				extraGlyph[i] = g
			}
		}
		code := value(s)
		if code&^variant == 0 {
			continue
		}
		for i, e := range extra {
			used[i] = used[i] || e.code == code
		}
		entries = append(entries, entry{code, g})
	}
	for i, e := range extra {
		if extraGlyph[i] >= 0 && !used[i] {
			entries = append(entries, entry{e.code, extraGlyph[i]})
		}
	}
	if len(entries) == 0 {
		return nil
	}
	slices.SortStableFunc(entries, func(a, b entry) int {
		return cmp.Or(cmp.Compare(a.base(), b.base()), cmp.Compare(a.code, b.code))
	})
	return &Charmap{entries}
}

// find returns the position of the first entry whose character is not less than code.
func (m *Charmap) find(code uint32) int {
	i, _ := slices.BinarySearchFunc(m.entries, code, func(e entry, code uint32) int {
		return cmp.Compare(e.base(), code)
	})
	return i
}

// Index returns the glyph for a character. A glyph with a suffix is used only if there is no other glyph.
func (m *Charmap) Index(code uint32) int {
	if i := m.find(code); i < len(m.entries) && m.entries[i].base() == code {
		return m.entries[i].glyph
	}
	return 0
}

// Next returns the first character after code that has a glyph, and its glyph. The glyph is 0 at the end.
func (m *Charmap) Next(code uint32) (uint32, int) {
	if i := m.find(code + 1); i < len(m.entries) {
		return m.entries[i].base(), m.entries[i].glyph
	}
	return 0, 0
}
