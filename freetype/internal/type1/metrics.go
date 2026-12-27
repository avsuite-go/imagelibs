// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/type1/t1afm.c and src/psaux/afmparse.c of FreeType 2.14.3.

package type1

import (
	"cmp"
	"encoding/binary"
	"slices"
	"strings"

	"github.com/avsuite-go/imagelibs/freetype/internal/fixed"
	"github.com/avsuite-go/imagelibs/freetype/internal/font"
	"github.com/avsuite-go/imagelibs/freetype/internal/outline"
)

// kernPair is the correction of the distance between two glyphs.
type kernPair struct {
	key uint32 // has the left glyph in the upper 16 bits, and the right glyph in the lower 16 bits
	fixed.Vector
}

// makeKey makes the key for a kernPair.
func makeKey(left, right int) uint32 { return uint32(left)<<16 | uint32(right) }

// comparePairs compares a kernPair with a key.
func comparePairs(p kernPair, key uint32) int { return cmp.Compare(p.key, key) }

// sortPairs sorts pairs of glyphs for the search.
func sortPairs(pairs []kernPair) {
	slices.SortStableFunc(pairs, func(a, b kernPair) int { return cmp.Compare(a.key, b.key) })
}

// Kerning returns the correction of the distance between two glyphs in font units.
func (f *Font) Kerning(left, right int) fixed.Vector {
	if i, ok := slices.BinarySearchFunc(f.kerning, makeKey(left, right), comparePairs); ok {
		return f.kerning[i].Vector
	}
	return fixed.Vector{}
}

// metrics has the data of a metrics file.
type metrics struct {
	box                 outline.Box // the format of the box and the other distances is 16.16
	ascender, descender int64
	kerning             []kernPair
}

// Attach reads a file with metrics for the font. The format of the file is AFM or PFM.
func (f *Font) Attach(file []byte) error {
	f.kerning = nil
	m := &metrics{box: f.box, ascender: f.box.YMax, descender: f.box.YMin}
	a := &afm{b: file, status: endOfLine, font: f, metrics: m}
	ok, known := a.parse()
	if !known {
		if len(file) <= 6 || file[1] >= 4 || int(binary.LittleEndian.Uint32(file[2:])) != len(file) {
			return font.ErrFormat
		}
		m.kerning, ok = f.readPFM(file)
	}
	if !ok {
		return font.ErrFont
	}
	f.box = m.box
	f.setBox(m.box)
	if m.ascender > m.descender {
		f.info.Ascender, f.info.Descender = int64(int16((m.ascender+0x8000)>>16)), int64(int16((m.descender+0x8000)>>16))
	}
	if len(m.kerning) > 0 {
		f.info.HasKerning, f.kerning = true, m.kerning
	}
	return nil
}

// readPFM reads the pairs of glyphs from a file in the format "Printer Font Metrics" of Windows. The result is false if
// the file is damaged.
func (f *Font) readPFM(file []byte) ([]kernPair, bool) {
	const (
		widthTable      = 99 // the position of the size of the table with the widths
		extensionOffset = 18 // the distance from there to the extension table, if the width table is empty
		extensionSize   = 0x12
		kerningOffset   = 14 // the position in the extension table
		pairSize        = 4
	)
	u16 := func(pos int) int { return int(binary.LittleEndian.Uint16(file[pos:])) }
	if widthTable+2 > len(file) {
		return nil, false
	}
	extension := widthTable + extensionOffset + u16(widthTable)
	if extension+extensionSize > len(file) || u16(extension) < extensionSize {
		return nil, true
	}
	start := int(binary.LittleEndian.Uint32(file[extension+kerningOffset:]))
	if start == 0 {
		return nil, true
	}
	if start+2 > len(file) || start+2+pairSize*u16(start) > len(file) {
		return nil, false
	}
	// The file has characters, and not names of glyphs.
	charmap := font.UnicodeCharmap(f.info.Charmaps)
	for _, m := range f.info.Charmaps {
		if m.Platform == 7 {
			charmap = m
			break
		}
	}
	glyph := func(c byte) int {
		if charmap == nil {
			return 0
		}
		return charmap.Index(uint32(c))
	}
	pairs := make([]kernPair, u16(start))
	for i := range pairs {
		p := start + 2 + pairSize*i
		pairs[i] = kernPair{makeKey(glyph(file[p]), glyph(file[p+1])), fixed.Vector{X: int64(int16(u16(p + 2)))}}
	}
	sortPairs(pairs)
	return pairs, true
}

// status tells where the reader of an AFM file is.
type status int

const (
	inValue     status = iota
	endOfColumn        // after a semicolon
	endOfLine
	endOfFile
)

// afm reads a file in the format "Adobe Font Metrics".
type afm struct {
	b       []byte
	pos     int
	status  status
	font    *Font
	metrics *metrics
}

// next returns the next byte, and sets the status if the byte ends a value. At the end of the file, the position does
// not change.
func (a *afm) next() (c byte, isEnd bool) {
	if a.pos >= len(a.b) {
		a.status = endOfFile
		return 0, true
	}
	c = a.b[a.pos]
	a.pos++
	switch c {
	case '\r', '\n':
		a.status = endOfLine
	case ';':
		a.status = endOfColumn
	case '\x1a':
		a.status = endOfFile
	default:
		return c, false
	}
	return c, true
}

// read reads one value. The result is false if there is no value.
//
// Parameters:
//   - last: the value ends at a byte that gives this status. The status inValue is for a value without spaces.
func (a *afm) read(last status) (string, bool) {
	if a.status >= max(last, endOfColumn) {
		return "", false
	}
	c, isEnd := a.next()
	for !isEnd && (c == ' ' || c == '\t') {
		c, isEnd = a.next()
	}
	if isEnd && a.status >= max(last, endOfColumn) {
		return "", false
	}
	start := a.pos - 1
	for {
		c, isEnd = a.next()
		if isEnd && a.status >= last || !isEnd && last == inValue && (c == ' ' || c == '\t') {
			// The C library loses the last byte of a file without a line feed at the end.
			return string(a.b[start:max(start, a.pos-1)]), true
		}
	}
}

// key reads the first word of the next line that is not empty. The result is empty at the end of the file.
func (a *afm) key() string {
	for {
		if a.status < endOfLine {
			a.read(endOfLine)
		}
		a.status = inValue
		word, ok := a.read(inValue)
		if ok {
			return word
		}
		if a.status == endOfFile {
			return ""
		}
	}
}

// number reads one number in the format 16.16. The result is false if there is no value.
func (a *afm) number() (int64, bool) {
	word, ok := a.read(inValue)
	return (&parser{b: []byte(word)}).real(0), ok
}

// integer reads one integer. The result is false if there is no value.
func (a *afm) integer() (int, bool) {
	word, ok := a.read(inValue)
	return int(int32((&parser{b: []byte(word)}).directInteger())), ok
}

// afmKeys has the keys that the C library knows, in alphabetical order. A key in a file can be shorter.
var afmKeys = strings.Fields(`Ascender AxisLabel AxisType B BlendAxisTypes BlendDesignMap BlendDesignPositions C CC CH
	CapHeight CharWidth CharacterSet Characters Descender EncodingScheme EndAxis EndCharMetrics EndComposites EndDirection
	EndFontMetrics EndKernData EndKernPairs EndTrackKern EscChar FamilyName FontBBox FontName FullName IsBaseFont IsCIDFont
	IsFixedPitch IsFixedV ItalicAngle KP KPH KPX KPY L MappingScheme MetricsSets N Notice PCC StartAxis StartCharMetrics
	StartComposites StartDirection StartFontMetrics StartKernData StartKernPairs StartKernPairs0 StartKernPairs1
	StartTrackKern StdHW StdVW TrackKern UnderlinePosition UnderlineThickness VV VVector Version W W0 W0X W0Y W1 W1X W1Y WX
	WY Weight WeightVector XHeight`)

// known returns the full key for a word in the file, or an empty string for an unknown key.
func known(word string) string {
	if word != "" {
		for _, k := range afmKeys {
			if strings.HasPrefix(k, word) {
				return k
			}
		}
	}
	return ""
}

// parse reads the file.
//
// The value ok is false if the file is damaged. The value isAFM is false if the file has a different format.
func (a *afm) parse() (ok, isAFM bool) {
	if a.key() != "StartFontMetrics" {
		return false, false
	}
	m := a.metrics
	for word := a.key(); word != ""; word = a.key() {
		var ok bool
		switch known(word) {
		case "MetricsSets":
			var sets int
			sets, ok = a.integer()
			ok = ok && (sets == 0 || sets == 2)
		case "IsCIDFont":
			_, ok = a.read(inValue)
		case "FontBBox":
			for _, v := range []*int64{&m.box.XMin, &m.box.YMin, &m.box.XMax, &m.box.YMax} {
				if *v, ok = a.number(); !ok {
					return false, true
				}
			}
		case "Ascender":
			m.ascender, ok = a.number()
		case "Descender":
			m.descender, ok = a.number()
		case "StartCharMetrics":
			ok = a.skipGlyphs()
		case "StartKernData":
			return a.kernData(), true
		case "EndFontMetrics":
			return true, true
		default:
			ok = true
		}
		if !ok {
			return false, true
		}
	}
	return false, true
}

// skipGlyphs skips the metrics of the glyphs. The font has the same data. The result is false if the file is damaged.
func (a *afm) skipGlyphs() bool {
	count, ok := a.integer()
	if !ok {
		return false
	}
	for ; count > 0; count-- {
		if a.key() == "" {
			return false
		}
	}
	for word := a.key(); word != ""; word = a.key() {
		if k := known(word); k == "EndCharMetrics" || k == "EndFontMetrics" {
			return true
		}
	}
	return false
}

// kernData reads the section with pairs of glyphs. The result is false if the file is damaged.
func (a *afm) kernData() bool {
	hasTracks, hasPairs := false, false
	for word := a.key(); word != ""; word = a.key() {
		switch known(word) {
		case "StartTrackKern":
			if hasTracks || !a.tracks() {
				return false
			}
			hasTracks = true
		case "StartKernPairs", "StartKernPairs0":
			if hasPairs || !a.pairs() {
				return false
			}
			hasPairs = true
		case "EndKernData", "EndFontMetrics":
			return true
		case "":
		default:
			return false
		}
	}
	return false
}

// tracks skips the corrections that depend on the size of the text. The result is false if the file is damaged.
func (a *afm) tracks() bool {
	const (
		shortest = 20 // the minimum number of bytes in a line
		values   = 5
	)
	count, ok := a.integer()
	if !ok || count < 0 || (len(a.b)-a.pos)/shortest < count {
		return false
	}
	n := 0
	for word := a.key(); word != ""; word = a.key() {
		switch known(word) {
		case "TrackKern":
			if n++; n > count {
				return false
			}
			for range values {
				if _, ok := a.read(inValue); !ok {
					return false
				}
			}
		case "EndTrackKern", "EndKernData", "EndFontMetrics":
			if n == count {
				return true
			}
			count = n
		case "":
		default:
			return false
		}
	}
	return false
}

// pairs reads the pairs of glyphs. The result is false if the file is damaged.
func (a *afm) pairs() bool {
	const shortest = 10 // the minimum number of bytes in a line
	count, ok := a.integer()
	if !ok || count < 0 || (len(a.b)-a.pos)/shortest < count {
		return false
	}
	pairs := make([]kernPair, 0, count)
	for word := a.key(); word != ""; word = a.key() {
		switch k := known(word); k {
		case "KP", "KPX", "KPY":
			if len(pairs) == count {
				return false
			}
			p, ok := a.pair(k)
			if !ok {
				return false
			}
			pairs = append(pairs, p)
		case "EndKernPairs", "EndKernData", "EndFontMetrics":
			if len(pairs) == count {
				// The C library does not sort the pairs if their number is wrong.
				sortPairs(pairs)
			}
			a.metrics.kerning = pairs
			return true
		case "":
		default:
			return false
		}
	}
	return false
}

// pair reads the values of one pair of glyphs. The result is false if there are not sufficient values.
//
// Parameters:
//   - key: the first word of the line.
func (a *afm) pair(key string) (kernPair, bool) {
	left, _ := a.read(inValue)
	right, _ := a.read(inValue)
	x, ok := a.integer()
	if !ok {
		return kernPair{}, false
	}
	p := kernPair{key: makeKey(a.font.glyphs[left], a.font.glyphs[right])}
	switch key {
	case "KPX":
		p.X = int64(x)
	case "KPY":
		p.Y = int64(x)
	default:
		y, _ := a.integer()
		p.X, p.Y = int64(x), int64(y)
	}
	return p, true
}
