// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/sfnt/sfobjs.c, src/sfnt/ttload.c and src/sfnt/ttpost.c of FreeType 2.14.3.

package sfnt

import (
	"iter"
	"strings"

	"github.com/avsuite-go/imagelibs/freetype/internal/data"
	"github.com/avsuite-go/imagelibs/freetype/internal/font"
	"github.com/avsuite-go/imagelibs/freetype/internal/psnames"
)

// These numbers identify the names in the table "name".
const (
	nameFamily              = 1
	nameSubfamily           = 2
	nameTypographicFamily   = 16
	nameTypographicSubfamly = 17
	nameWWSFamily           = 21
	nameWWSSubfamily        = 22
)

// The numbers of the platforms in the tables "name" and "cmap".
const (
	platformUnicode   = 0
	platformMacintosh = 1
	platformISO       = 2
	platformMicrosoft = 3
)

// ascii changes a name to ASCII. Other characters become question marks.
//
// Parameters:
//   - r: the name.
//   - size: the number of bytes in a character, 1 or 2.
func ascii(r *font.Name, size int) string {
	var result []byte
	for c := range characters(r.Text, size) {
		if c == 0 {
			break
		}
		if c < 32 || c > 127 {
			c = '?'
		}
		result = append(result, byte(c))
	}
	return string(result)
}

// characters returns the characters of a text.
//
// Parameters:
//   - text: the text.
//   - size: the number of bytes in a character, 1 or 2.
func characters(text data.Bytes, size int) iter.Seq[int] {
	read := text.U8
	if size == 2 {
		read = text.U16
	}
	return func(yield func(int) bool) {
		for off := 0; off+size <= len(text) && yield(read(off)); off += size {
		}
	}
}

// postScriptName returns the PostScript name of the font, or an empty string. The name does not have the characters that
// PostScript does not permit.
func postScriptName(records []font.Name) string {
	const id, english, windowsEnglish = 6, 0, 0x409
	var windows, apple *font.Name
	for i := range records {
		r := &records[i]
		switch {
		case r.ID != id:
		case r.Platform == platformMicrosoft && r.Encoding <= 1 && (windows == nil || r.Language == windowsEnglish):
			windows = r
		case r.Platform == platformMacintosh && r.Encoding == 0 && (apple == nil || r.Language == english):
			apple = r
		}
	}
	clean := func(r *font.Name, size int) string {
		if r == nil {
			return ""
		}
		var name []byte
		for c := range characters(r.Text, size) {
			if c > 32 && c < 127 && !strings.ContainsRune("[](){}<>/%", rune(c)) {
				name = append(name, byte(c))
			}
		}
		return string(name)
	}
	if name := clean(windows, 2); name != "" {
		return name
	}
	return clean(apple, 1)
}

// readNameRecords reads all names of the table "name".
func readNameRecords(b data.Bytes) []font.Name {
	if len(b) < 6 {
		return nil
	}
	count, storage := b.U16(2), b.U16(4)
	start := 6 + 12*count
	if start > len(b) {
		return nil
	}
	tags, tagCount := start+2, 0
	if b.U16(0) == 1 {
		tagCount = b.U16(start)
		start = tags + 4*tagCount
	}
	// hasTag tells if the font has a text for a language number of its own.
	hasTag := func(language int) bool {
		tag := tags + 4*(language-0x8000)
		offset := storage + b.U16(tag+2)
		return language-0x8000 < tagCount && b.U16(tag) != 0 && offset >= start && b.Has(offset, b.U16(tag))
	}
	var records []font.Name
	for i := range count {
		e := 6 + 12*i
		length, offset := b.U16(e+8), storage+b.U16(e+10)
		if length == 0 || offset < start || !b.Has(offset, length) ||
			b.U16(0) == 1 && b.U16(e+4) >= 0x8000 && !hasTag(b.U16(e+4)) {
			continue
		}
		records = append(records, font.Name{Platform: b.U16(e), Encoding: b.U16(e + 2), Language: b.U16(e + 4),
			ID: b.U16(e + 6), Text: b[offset : offset+length]})
	}
	return records
}

// findName returns the best name with an identifier, or an empty string. English names have priority.
func findName(records []font.Name, id int) string {
	var apple, appleRoman, windows, unicode *font.Name
	english := false
	for i := range records {
		r := &records[i]
		if r.ID != id {
			continue
		}
		switch r.Platform {
		case platformUnicode, platformISO:
			unicode = r
		case platformMacintosh:
			if r.Language == 0 {
				apple = r
			} else if r.Encoding == 0 {
				appleRoman = r
			}
		case platformMicrosoft:
			isEnglish := r.Language&0x3FF == 9
			if (windows == nil || isEnglish) && (r.Encoding == 0 || r.Encoding == 1 || r.Encoding == 10) {
				windows, english = r, isEnglish
			}
		}
	}
	if apple == nil {
		apple = appleRoman
	}
	switch {
	case windows != nil && (apple == nil || english):
		return ascii(windows, 2)
	case apple != nil:
		return ascii(apple, 1)
	case unicode != nil:
		return ascii(unicode, 2)
	}
	return ""
}

// readNames finds the family and the style of the font.
func (f *Font) readNames() {
	records := readNameRecords(f.Table("name"))
	f.Names, f.PostScriptName = records, postScriptName(records)
	first := func(ids ...int) string {
		for _, id := range ids {
			if name := findName(records, id); name != "" {
				return name
			}
		}
		return ""
	}
	if f.OS2 != nil && f.OS2.Selection&(1<<8) != 0 {
		f.Family = first(nameTypographicFamily, nameFamily)
		f.Style = first(nameTypographicSubfamly, nameSubfamily)
		return
	}
	f.Family = first(nameWWSFamily, nameTypographicFamily, nameFamily)
	f.Style = first(nameWWSSubfamily, nameTypographicSubfamly, nameSubfamily)
}

// GlyphName returns the PostScript name of a glyph from the table "post", or an empty string.
func (f *Font) GlyphName(g int) string {
	if g < 0 || g >= f.Glyphs {
		return ""
	}
	if !f.namesLoaded {
		f.namesLoaded = true
		f.names = f.readGlyphNames()
	}
	if g < len(f.names) {
		return f.names[g]
	}
	return psnames.MacNames[0]
}

// readGlyphNames reads the names of all glyphs.
func (f *Font) readGlyphNames() []string {
	if f.postFormat == 0x10000 && f.Glyphs == len(psnames.MacNames) {
		return psnames.MacNames[:]
	}
	b := f.Table("post")
	count := b.U16(32)
	if len(b) < 34 || count > f.Glyphs {
		return nil
	}
	b = b[34:]
	names := make([]string, 0, count)
	switch f.postFormat {
	case 0x20000:
		if 2*count > len(b) {
			return nil
		}
		// The names that are not in the standard list follow the indexes.
		var own []string
		for p := 2 * count; p < len(b); {
			n := min(int(b[p]), len(b)-p-1)
			own = append(own, string(b[p+1:p+1+n]))
			p += 1 + n
		}
		for i := range count {
			index := b.U16(2 * i)
			switch n := index - len(psnames.MacNames); {
			case n < 0:
				names = append(names, psnames.MacNames[index])
			case n < len(own):
				names = append(names, own[n])
			default:
				names = append(names, "")
			}
		}
	case 0x25000:
		if count > len(b) || count > len(psnames.MacNames)+128 {
			return nil
		}
		for i := range count {
			index := i + b.I8(i)
			if index < 0 || index >= len(psnames.MacNames) {
				index = 0
			}
			names = append(names, psnames.MacNames[index])
		}
	}
	return names
}
