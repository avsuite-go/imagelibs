// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/type1/t1parse.c and src/type1/t1load.c of FreeType 2.14.3.

package type1

import (
	"bytes"
	"math"

	"github.com/avsuite-go/imagelibs/freetype/internal/data"
	"github.com/avsuite-go/imagelibs/freetype/internal/fixed"
	"github.com/avsuite-go/imagelibs/freetype/internal/font"
	"github.com/avsuite-go/imagelibs/freetype/internal/outline"
	"github.com/avsuite-go/imagelibs/freetype/internal/postscript"
)

// These are the tags of the segments in a PFB file.
const (
	textSegment   = 0x8001
	binarySegment = 0x8002
)

// segment reads the header of a segment in a PFB file.
//
// The results are the tag, the contents, and the data after the segment. The tag is 0 if there is no complete segment.
func segment(b data.Bytes) (tag int, contents, rest data.Bytes) {
	if tag = b.U16(0); tag != textSegment && tag != binarySegment {
		return tag, nil, nil
	}
	size := b.U8(2) | b.U8(3)<<8 | b.U8(4)<<16 | b.U8(5)<<24
	if !b.Has(6, size) {
		return 0, nil, nil
	}
	return tag, b[6 : 6+size], b[6+size:]
}

// open finds the two parts of a font file.
//
// The results are the clear part and the encrypted part, after decryption.
func open(file data.Bytes) (public, private []byte, err error) {
	start, rest := file, data.Bytes(nil)
	inSegments := file.U16(0) == textSegment
	if inSegments {
		start = file.From(6)
	}
	if !bytes.HasPrefix(start, []byte("%!PS-AdobeFont")) && !bytes.HasPrefix(start, []byte("%!FontType")) {
		return nil, nil, font.ErrFormat
	}
	if inSegments {
		if _, start, rest = segment(file); start == nil {
			return nil, nil, font.ErrFont
		}
		private = binarySegments(rest)
	} else {
		private = encrypted(start)
	}
	private = decrypt(private, fileKey)
	if len(private) < 4 {
		return nil, nil, font.ErrFont
	}
	// The first bytes are random.
	copy(private, "    ")
	return start, private, nil
}

// binarySegments returns the contents of all binary segments at the start of a part of a PFB file. The result is nil if
// a segment is not complete.
func binarySegments(b data.Bytes) []byte {
	var all []byte
	for {
		tag, contents, rest := segment(b)
		if tag != binarySegment {
			if tag == 0 {
				return nil
			}
			return all
		}
		all = append(all, contents...)
		b = rest
	}
}

// encrypted finds the encrypted part of a font without segments. The result is nil if there is no such part.
func encrypted(file []byte) []byte {
	p := &parser{b: file}
	for !p.has("eexec") || p.pos+9 >= len(file) {
		if p.skipToken(); p.err != nil {
			return nil
		}
		if p.skipSpaces(); p.end() {
			return nil
		}
	}
	p.skipToken()
	rest := file[p.pos:]
	// A carriage return can be the first byte of the data, if the lines of the file end with a line feed.
	lf, cr := bytes.IndexByte(rest, '\n'), bytes.IndexByte(rest, '\r')
	space := " \t\n"
	if lf < 0 || cr >= 0 && lf > cr {
		space += "\r"
	}
	rest = bytes.TrimLeft(rest, space)
	isHex := len(rest) > 3
	for _, c := range rest[:min(4, len(rest))] {
		isHex = isHex && digit(c) < 16
	}
	if isHex {
		return decodeHex(rest)
	}
	return rest
}

// These are the limits for fonts with more than one design.
const (
	maxDesigns   = 16
	maxAxes      = 4
	maxMapPoints = 20
)

// designs has the properties of a font with more than one design.
type designs struct {
	count, axes  int
	weights      []int32
	hasPositions bool
	mapPoints    [maxAxes]int // the number of points in the map of each axis
}

// usable tells if the font has all data for its designs.
func (d *designs) usable() bool {
	if d == nil || d.axes == 0 || d.count != 1<<d.axes || d.weights == nil || !d.hasPositions {
		return false
	}
	for _, n := range d.mapPoints[:d.axes] {
		if n == 0 {
			return false
		}
	}
	return true
}

// encodingKind is the type of the encoding of a font.
type encodingKind int

const (
	noEncoding encodingKind = iota
	ownEncoding
	standardEncoding
	expertEncoding
	latin1Encoding
)

// contents has the data of a font file.
type contents struct {
	name, family, full, weight string

	italicAngle                           int64
	fixedPitch                            bool
	underlinePosition, underlineThickness int16

	box        outline.Box // the format is 16.16
	matrix     fixed.Matrix
	offset     fixed.Vector
	unitsPerEM int64

	private     postscript.Private
	randomBytes int // the number of random bytes at the start of each program. It is negative if there is no encryption.

	encoding   encodingKind
	characters []string // the name of the glyph for each character
	subrs      [][]byte
	subrIndex  map[int]int // the index in subrs, or nil if the numbers are equal to the indexes
	names      []string    // the name of each glyph
	programs   [][]byte    // the program of each glyph
	designs    *designs
	buildChar  int // the number of elements in the storage for programs
}

// loader reads the dictionaries of a font.
type loader struct {
	contents
	parser
	inPrivate  bool // the parser is after the word "Private"
	secondCopy bool // the parser is in a second copy of the font, which only synthetic fonts have
	hasSubrs   bool
}

// load reads a font file.
func load(file []byte) (*contents, error) {
	public, private, err := open(file)
	if err != nil {
		return nil, err
	}
	l := &loader{contents: contents{randomBytes: 4, unitsPerEM: 1000}}
	l.private.BlueShift, l.private.BlueFuzz, l.private.BlueScale = 7, 1, 0.039625*fixed.One*1000
	for _, part := range [][]byte{public, private} {
		l.parser = parser{b: part}
		if err := l.dictionary(); err != nil {
			return nil, err
		}
	}
	if l.programs == nil {
		return nil, font.ErrFont
	}
	l.private.BlueValues.Count &^= 1
	l.private.BlueShift, l.private.BlueFuzz = smallOr(l.private.BlueShift, 7), smallOr(l.private.BlueFuzz, 1)
	if !l.designs.usable() {
		l.designs = nil
	}
	return &l.contents, nil
}

// smallOr returns a number, or a different one if the number is not from 0 to 1000.
func smallOr(v, other int32) int32 {
	if v < 0 || v > 1000 {
		return other
	}
	return v
}

// field reads the value of one key.
type field struct {
	public, private bool // the dictionaries that can have the key
	read            func(l *loader)
}

// text makes a field for a string or a name.
//
// Parameters:
//   - target: returns the destination.
func text(target func(c *contents) *string) field {
	return field{public: true, read: func(l *loader) {
		switch t := l.token(); t.kind {
		case keyToken:
			*target(&l.contents) = string(t.text[1:])
		case stringToken:
			*target(&l.contents) = string(t.text[1 : len(t.text)-1])
		default:
			l.err = font.ErrFont
		}
	}}
}

// value makes a field with one value. Fonts with more than one design can have an array with one value for each design.
// These values are not necessary, because the weights of the designs do not change.
//
// Parameters:
//   - private: the key is in the private dictionary.
//   - set: reads the value from the parser p.
func value(private bool, set func(c *contents, p *parser)) field {
	return field{public: !private, private: private, read: func(l *loader) { l.value(l.token(), set) }}
}

// value sets the value from a token. Refer to the function value.
func (l *loader) value(t token, set func(c *contents, p *parser)) {
	switch {
	case t.kind == noToken, t.kind == arrayToken && (l.designs == nil || l.designs.count == 0):
		l.err = font.ErrFont
	case t.kind != arrayToken:
		set(&l.contents, t.parser())
	}
}

// zones makes a field with a list of zones.
//
// Parameters:
//   - limit: the maximum number of values.
//   - target: returns the destination.
func zones(limit int, target func(p *postscript.Private) *postscript.Zones) field {
	return field{private: true, read: func(l *loader) {
		list, ok := l.array()
		if !ok {
			return
		}
		z := target(&l.contents.private)
		z.Count = min(len(list), limit)
		for i, t := range list[:z.Count] {
			l.value(t, func(_ *contents, p *parser) { z.Edges[i] = int32(int16(p.integer())) << 16 })
			if l.err != nil {
				return
			}
		}
	}}
}

// fields has the keys that are important.
var fields map[string]field

func init() {
	fields = map[string]field{
		"FontName":           text(func(c *contents) *string { return &c.name }),
		"FamilyName":         text(func(c *contents) *string { return &c.family }),
		"FullName":           text(func(c *contents) *string { return &c.full }),
		"Weight":             text(func(c *contents) *string { return &c.weight }),
		"ItalicAngle":        value(false, func(c *contents, p *parser) { c.italicAngle = p.real(0) }),
		"isFixedPitch":       value(false, func(c *contents, p *parser) { c.fixedPitch = p.has("true") }),
		"UnderlinePosition":  value(false, func(c *contents, p *parser) { c.underlinePosition = int16(p.integer()) }),
		"UnderlineThickness": value(false, func(c *contents, p *parser) { c.underlineThickness = int16(p.integer()) }),

		"lenIV":            value(true, func(c *contents, p *parser) { c.randomBytes = int(int32(p.integer())) }),
		"LanguageGroup":    value(true, func(c *contents, p *parser) { c.private.LanguageGroup = int(p.integer()) }),
		"BlueScale":        value(true, func(c *contents, p *parser) { c.private.BlueScale = p.real(3) }),
		"BlueShift":        value(true, func(c *contents, p *parser) { c.private.BlueShift = int32(p.integer()) }),
		"BlueFuzz":         value(true, func(c *contents, p *parser) { c.private.BlueFuzz = int32(p.integer()) }),
		"BlueValues":       zones(14, func(p *postscript.Private) *postscript.Zones { return &p.BlueValues }),
		"OtherBlues":       zones(10, func(p *postscript.Private) *postscript.Zones { return &p.OtherBlues }),
		"FamilyBlues":      zones(14, func(p *postscript.Private) *postscript.Zones { return &p.FamilyBlues }),
		"FamilyOtherBlues": zones(10, func(p *postscript.Private) *postscript.Zones { return &p.FamilyOtherBlues }),

		"FontBBox":             {public: true, read: (*loader).readBox},
		"FontMatrix":           {public: true, read: (*loader).readMatrix},
		"Encoding":             {public: true, read: (*loader).readEncoding},
		"Private":              {public: true, read: func(l *loader) { l.inPrivate = true }},
		"BlendDesignPositions": {public: true, read: (*loader).readPositions},
		"BlendDesignMap":       {public: true, read: (*loader).readDesignMap},
		"BlendAxisTypes":       {public: true, read: (*loader).readAxes},
		"WeightVector":         {public: true, read: (*loader).readWeights},
		"BuildCharArray":       {private: true, read: func(l *loader) { l.buildChar = len(l.reals(math.MaxInt32, 0)) }},
		"Subrs":                {private: true, read: (*loader).readSubrs},
		"CharStrings":          {private: true, read: (*loader).readPrograms},
	}
}

// operator tells if the next token is an operator.
//
// Parameters:
//   - name: the operator.
func (p *parser) operator(name string) bool {
	end := p.pos + len(name)
	return p.has(name) && end < len(p.b) && (end+1 == len(p.b) || isDelimiter(p.b[end]))
}

// dictionary reads the fields of one part of the file.
func (l *loader) dictionary() error {
	number := -1 // the position of the last token, if it is a number
	for l.skipSpaces(); !l.end(); l.skipSpaces() {
		start := l.pos
		c, last := l.b[start], number
		number = -1
		switch {
		case l.operator("eexec"), l.operator("closefile"):
			return nil
		case l.operator("FontDirectory"):
			l.secondCopy = l.secondCopy || l.inPrivate
			l.pos += len("FontDirectory")
			number = last
		case last >= 0 && start+6 < len(l.b) && (l.has("RD") || l.has("-|")):
			// These operators read binary data. Skip the data, because it can contain all characters.
			l.pos = last
			if _, ok := l.binary(); !ok {
				return font.ErrFont
			}
		default:
			if c == '/' && start+2 < len(l.b) {
				l.pos++
			} else {
				c = 0
			}
			if l.skipToken(); l.err != nil {
				return l.err
			}
			if isDigit(l.b[start]) {
				number = start
			} else if c == '/' && !l.end() {
				if l.readField(string(l.b[start+1 : l.pos])); l.err != nil {
					return l.err
				}
			}
		}
	}
	return l.err
}

// readField reads the value for a key, if the key is important.
func (l *loader) readField(name string) {
	f, ok := fields[name]
	if !ok || l.inPrivate && !f.private || !l.inPrivate && !f.public || l.secondCopy && name != "CharStrings" {
		return
	}
	f.read(l)
}

// readBox reads the box of all glyphs. A font with more than one design has a box for each design. The first one is the
// box of the font.
func (l *loader) readBox() {
	t := l.token()
	if t.kind == noToken {
		l.err = font.ErrFont
		return
	}
	var v [4]int64
	inner := t.inner()
	if first := inner.token(); first.kind == arrayToken {
		if l.designs == nil || l.designs.count == 0 {
			l.err = font.ErrFont
			return
		}
		inner.pos = 0
		for i := range v {
			list := inner.reals(l.designs.count, 0)
			if len(list) < l.designs.count {
				l.err = font.ErrFont
				return
			}
			v[i] = list[0]
		}
	} else if list := t.parser().reals(len(v), 0); len(list) == len(v) {
		copy(v[:], list)
	} else {
		l.err = font.ErrFont
		return
	}
	l.box = outline.Box{XMin: fixed.Round(v[0]), YMin: fixed.Round(v[1]), XMax: fixed.Round(v[2]), YMax: fixed.Round(v[3])}
}

// readMatrix reads the matrix of the font, and calculates the em square from it.
func (l *loader) readMatrix() {
	v := l.reals(6, 3)
	if len(v) < 6 || v[3] == 0 {
		l.err = font.ErrFont
		return
	}
	if scale := fixed.Abs(v[3]); scale != fixed.One {
		l.unitsPerEM = int64(uint16(fixed.Div(1000, scale)))
		for i := range v {
			v[i] = fixed.Div(v[i], scale)
		}
	}
	l.matrix = fixed.Matrix{XX: v[0], YX: v[1], XY: v[2], YY: v[3]}
	l.offset = fixed.Vector{X: v[4] >> 16, Y: v[5] >> 16}
	if !l.matrix.Valid() {
		l.err = font.ErrFont
	}
}

// readEncoding reads the names of the glyphs for the characters.
func (l *loader) readEncoding() {
	if l.skipSpaces(); l.end() {
		l.err = font.ErrFont
		return
	}
	if c := l.b[l.pos]; isDigit(c) || c == '[' {
		l.readOwnEncoding(c == '[')
		return
	}
	for name, kind := range map[string]encodingKind{"StandardEncoding": standardEncoding,
		"ExpertEncoding": expertEncoding, "ISOLatin1Encoding": latin1Encoding} {
		if l.has(name) && l.pos+len(name)+1 < len(l.b) {
			l.encoding = kind
		}
	}
}

// readOwnEncoding reads the encoding that is in the font.
//
// Parameters:
//   - onlyNames: the encoding is an array with a name for each character. If it is false, the encoding is a program that
//     sets the names of some characters.
func (l *loader) readOwnEncoding(onlyNames bool) {
	count := 256
	if onlyNames {
		l.pos++
	} else {
		count = int(int32(l.integer()))
	}
	if l.skipSpaces(); l.end() {
		return
	}
	if count < 0 {
		l.err = font.ErrFont
		return
	}
	l.characters = make([]string, min(count, 256))
	end := l.pos
	for n := 0; !l.end(); l.skipSpaces() {
		end = l.pos
		c := l.b[end]
		if c == 'd' && end+3 < len(l.b) && l.has("def") && isDelimiter(l.b[end+3]) {
			end += 3
			break
		}
		if c == ']' {
			end++
			break
		}
		if !isDigit(c) && !onlyNames {
			if l.skipToken(); l.err != nil {
				return
			}
			continue
		}
		code := n
		if !onlyNames {
			code = int(l.integer())
			if l.skipSpaces(); l.pos == end {
				l.err = font.ErrFont
				return
			}
		}
		end = l.pos
		if end+2 < len(l.b) && l.b[end] == '/' && n < count {
			l.pos++
			if l.skipToken(); l.end() || l.err != nil {
				return
			}
			if n < len(l.characters) {
				if code < 0 || code >= len(l.characters) {
					l.err = font.ErrFont
					return
				}
				l.characters[code] = string(l.b[end+1 : l.pos])
			}
			n++
			end++
		} else if onlyNames {
			l.err = font.ErrFont
			return
		}
	}
	l.encoding = ownEncoding
	l.pos = end
}

// program decrypts the program of a glyph or a subroutine. The result is false if the program is too short.
func (l *loader) program(b []byte) ([]byte, bool) {
	if l.randomBytes < 0 {
		return b, true
	}
	if len(b) < l.randomBytes {
		return nil, false
	}
	return decrypt(b, programKey)[l.randomBytes:], true
}

// readSubrs reads the subroutines.
func (l *loader) readSubrs() {
	if l.skipSpaces(); !l.end() && l.b[l.pos] == '[' {
		// The array is empty.
		l.skipToken()
		if l.skipSpaces(); l.end() || l.b[l.pos] != ']' {
			l.err = font.ErrFont
		}
		return
	}
	count := int(int32(l.integer()))
	if count < 0 {
		l.err = font.ErrFont
		return
	}
	var index map[int]int
	if limit := (len(l.b) - l.pos) >> 3; count > limit {
		// The font has only some of the subroutines.
		count, index = limit, map[int]int{}
	}
	if l.skipToken(); l.err != nil {
		return
	}
	l.skipSpaces()
	list := make([][]byte, count)
	for n := 0; l.pos+4 < len(l.b) && l.has("dup"); n++ {
		l.skipToken()
		i := int(int32(l.integer()))
		b, ok := l.binary()
		if !ok {
			return
		}
		// The operator NP or |, or the operators "noaccess put".
		if l.skipToken(); l.err != nil {
			return
		}
		if l.skipSpaces(); l.pos+4 < len(l.b) && l.has("put") {
			l.skipToken()
			l.skipSpaces()
		}
		if index != nil {
			index[i] = n
			i = n
		}
		if l.hasSubrs {
			continue
		}
		if b, ok = l.program(b); !ok || i < 0 || i >= count {
			l.err = font.ErrFont
			return
		}
		list[i] = b
	}
	if !l.hasSubrs {
		l.subrs, l.subrIndex, l.hasSubrs = list, index, count > 0
	}
}

const (
	notDefined  = ".notdef"
	extraGlyphs = 6 // a font can have more glyphs than it tells
)

// emptyProgram is the program of a glyph without a shape. The advance is 333.
var emptyProgram = []byte{0x8B, 0xF7, 0xE1, 0x0D, 0x0E}

// readPrograms reads the names and the programs of the glyphs.
func (l *loader) readPrograms() {
	limit := (len(l.b) - l.pos) >> 3
	count := min(int(int32(l.integer())), limit)
	if count < 0 {
		l.err = font.ErrFont
	}
	if count <= 0 || l.err != nil {
		return
	}
	var names []string
	var programs [][]byte
	missing := -1 // the index of the glyph for missing characters
	for {
		if l.skipSpaces(); l.end() {
			break
		}
		start := l.pos
		if start+3 < len(l.b) && isDelimiter(l.b[start+3]) && (l.has("def") && len(names) > 0 || l.has("end")) {
			break
		}
		if l.skipToken(); l.end() {
			l.err = font.ErrFont
		}
		if l.err != nil {
			return
		}
		if l.b[start] != '/' {
			continue
		}
		name := string(l.b[start+1 : l.pos])
		b, ok := l.binary()
		if !ok {
			return
		}
		if l.programs != nil {
			continue
		}
		if b, ok = l.program(b); !ok || l.randomBytes >= 0 && len(b) == 0 || len(names) == count+extraGlyphs {
			l.err = font.ErrFont
			return
		}
		if name == notDefined {
			missing = len(names)
		}
		names, programs = append(names, name), append(programs, b)
	}
	if len(names) == 0 || missing < 0 && len(names) == count+extraGlyphs {
		l.err = font.ErrFont
		return
	}
	// The glyph for missing characters must be the first one.
	if missing < 0 {
		missing = len(names)
		names, programs = append(names, notDefined), append(programs, emptyProgram)
	}
	if names[0] != notDefined {
		names[0], names[missing] = names[missing], names[0]
		programs[0], programs[missing] = programs[missing], programs[0]
	}
	l.names, l.programs = names, programs
}

// allocate sets the number of designs and axes. It reports an error if a number is not equal to the previous one.
//
// Parameters:
//   - count, axes: the numbers, or 0 if they are not known.
func (l *loader) allocate(count, axes int) {
	if l.designs == nil {
		l.designs = &designs{}
	}
	d := l.designs
	if count > 0 && d.count > 0 && d.count != count || axes > 0 && d.axes > 0 && d.axes != axes {
		l.err = font.ErrFont
		return
	}
	d.count, d.axes = max(d.count, count), max(d.axes, axes)
}

// list reads an array for the designs. The result is nil if there is no such array.
//
// Parameters:
//   - limit: the maximum number of elements.
func (l *loader) list(p *parser, limit int) []token {
	list, ok := p.array()
	if ok && (len(list) == 0 || len(list) > limit) {
		l.err = font.ErrFont
		return nil
	}
	return list
}

// readAxes reads the names of the design axes, and keeps only their number.
func (l *loader) readAxes() {
	if list := l.list(&l.parser, maxAxes); list != nil {
		l.allocate(0, len(list))
	}
}

// readPositions reads the positions of the designs, and keeps only their numbers.
func (l *loader) readPositions() {
	list := l.list(&l.parser, maxDesigns)
	if list == nil {
		return
	}
	axes := 0
	for i, t := range list {
		n := len(l.list(t.parser(), maxAxes))
		if i == 0 {
			axes = n
		}
		if n == 0 || n != axes {
			l.err = font.ErrFont
			return
		}
	}
	l.allocate(len(list), axes)
	l.designs.hasPositions = true
}

// readDesignMap reads the maps from design coordinates to weights, and keeps only their sizes.
func (l *loader) readDesignMap() {
	list := l.list(&l.parser, maxAxes)
	if list == nil {
		return
	}
	if l.allocate(0, len(list)); l.err != nil {
		return
	}
	for i, t := range list {
		n := len(l.list(t.parser(), maxMapPoints))
		if n == 0 || l.designs.mapPoints[i] > 0 {
			l.err = font.ErrFont
			return
		}
		l.designs.mapPoints[i] = n
	}
}

// readWeights reads the weight of each design.
func (l *loader) readWeights() {
	list := l.list(&l.parser, maxDesigns)
	if list == nil {
		return
	}
	if l.allocate(len(list), 0); l.err != nil {
		return
	}
	l.designs.weights = make([]int32, len(list))
	for i, t := range list {
		l.designs.weights[i] = int32(t.parser().real(0))
	}
}
