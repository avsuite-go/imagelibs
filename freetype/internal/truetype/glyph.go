// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/truetype/ttgload.c of FreeType 2.14.3.

package truetype

import (
	"errors"
	"slices"

	"github.com/avsuite-go/imagelibs/freetype/internal/data"
	"github.com/avsuite-go/imagelibs/freetype/internal/fixed"
	"github.com/avsuite-go/imagelibs/freetype/internal/font"
	"github.com/avsuite-go/imagelibs/freetype/internal/outline"
)

// These bits describe a point of a simple glyph.
const (
	pointOn      = 0x01
	pointXShort  = 0x02
	pointYShort  = 0x04
	pointRepeat  = 0x08
	pointXSame   = 0x10 // the same x coordinate, or a positive short distance
	pointYSame   = 0x20
	pointOverlap = 0x40
)

// These bits describe a part of a composite glyph.
const (
	partWords        = 0x0001
	partOffsets      = 0x0002 // the arguments are a distance, not points
	partRound        = 0x0004
	partScale        = 0x0008
	partMore         = 0x0020
	partXYScale      = 0x0040
	partMatrix       = 0x0080
	partInstructions = 0x0100
	partMyMetrics    = 0x0200
	partOverlap      = 0x0400
	partScaledOffset = 0x0800
)

const (
	maxDepth = 100 // the maximum depth of composite glyphs
	phantoms = 4   // the number of additional points that hold the metrics
)

// errNotReady tells that the font program did not run yet.
var errNotReady = errors.New("not ready")

// part is one glyph of a composite glyph.
type part struct {
	flags, glyph int
	arg1, arg2   int64
	matrix       fixed.Matrix
}

// scaled tells if the matrix of the part is not the identity.
func (p *part) scaled() bool { return p.flags&(partScale|partXYScale|partMatrix) != 0 }

// loader loads one glyph and its parts.
type loader struct {
	*Font
	mode     font.Mode
	out      *outline.Outline
	size     font.SizeMetrics
	hinted   bool
	overlap  bool // the first part has the flag for contours with an overlap
	parents  []int
	org      []fixed.Vector // the points for the interpreter
	orus     []fixed.Vector
	contours int
	box      outline.Box // the box from the header of the glyph

	advance, topBearing, vertAdvance int64
	linear                           int64 // the advance of the glyph that has all parts
	corners                          [phantoms]fixed.Vector
}

// Load loads a glyph.
func (f *Font) Load(g int, mode font.Mode, glyph *font.Glyph) error {
	if g < 0 || g >= f.Glyphs {
		return font.ErrGlyph
	}
	glyph.Reset()
	mode.NoHinting = mode.NoHinting && !f.Tricky
	if mode.Unscaled {
		mode.NoBitmap = true
		mode.NoHinting = !f.Tricky
	}
	if f.strike >= 0 && !(mode.NoBitmap && f.Scalable) {
		if f.loadPicture(g, mode, glyph) {
			return nil
		}
		if !f.Scalable {
			return f.loadEmpty(g, glyph)
		}
	}
	if mode.OnlyBitmap {
		return font.ErrGlyph
	}
	if !mode.Unscaled && f.interp.ppem == 0 {
		return font.ErrSize
	}

	l := &f.loader
	*l = loader{Font: f, mode: mode, out: &glyph.Outline, parents: l.parents[:0], org: l.org, orus: l.orus}
	l.size = f.size
	var widths data.Bytes
	if !mode.NoHinting {
		l.size = f.hinted
		if err := f.prepareInterp(!mode.Monochrome); err != nil {
			return err
		}
		l.hinted = f.interp.saved.control&controlNoHints == 0
		if f.interp.saved.control&controlDefaults != 0 {
			f.interp.saved = defaultState
		}
		f.interp.keep = 0
		if !mode.Monochrome && !f.Tricky && f.interp.saved.control&keepX == 0 {
			f.interp.keep = keepX
		}
		if l.hinted && f.interp.keep == 0 && !f.FixedWidth {
			widths = f.widths[f.hinted.XPPEM]
		}
	}
	if err := l.load(g, 0); err != nil {
		glyph.Reset()
		return err
	}
	if l.overlap {
		l.out.Flags |= outline.FlagOverlap
	}
	for i := range l.out.Tags {
		l.out.Tags[i] &= outline.TagMask
	}
	l.out.Translate(fixed.Vector{X: -l.corners[0].X})
	l.setMetrics(g, widths, &glyph.Metrics)
	return nil
}

// prepareInterp runs the programs of the font that are necessary before the program of a glyph.
//
// Parameters:
//   - gray: the glyph becomes a picture with gray levels.
func (f *Font) prepareInterp(gray bool) error {
	m := f.interp
	if m.gray != gray {
		m.gray, f.ready = gray, false
	}
	if f.fontErr == errNotReady {
		f.fontErr = m.runFontProgram()
	}
	if f.fontErr != nil {
		return f.fontErr
	}
	if !f.ready {
		f.ready = true
		m.keep = 0
		f.sizeErr = m.runSizeProgram()
	}
	m.load()
	return f.sizeErr
}

// loadPicture loads the picture of a glyph for the current size. The result is false if the font has no such picture.
func (f *Font) loadPicture(g int, mode font.Mode, glyph *font.Glyph) bool {
	if !f.LoadBitmap(f.strike, g, mode.Vertical, glyph) {
		return false
	}
	if !f.Scalable {
		return true
	}
	m := &glyph.Metrics
	yMax := int64(0)
	if start, size := f.location(g); size >= 10 {
		if header := f.glyf.Slice(start, size); header.I16(0) != 0 {
			yMax = int64(header.I16(8))
		}
	}
	_, m.LinearAdvance = f.HorizontalMetrics(g)
	_, m.LinearVertAdvance = f.VerticalMetrics(g, yMax)
	if m.Advance == 0 {
		m.Advance = fixed.Mul(m.LinearAdvance, f.size.XScale)
	}
	if m.VertAdvance == 0 {
		m.VertAdvance = fixed.Mul(m.LinearVertAdvance, f.size.YScale)
	}
	return true
}

// loadEmpty makes an empty glyph with the metrics of the font. A font without outlines uses it for missing pictures.
func (f *Font) loadEmpty(g int, glyph *font.Glyph) error {
	if f.Table("hmtx") == nil {
		return font.ErrGlyph
	}
	glyph.Reset()
	glyph.Bitmap = &font.Bitmap{Levels: 2}
	left, advance := f.HorizontalMetrics(g)
	top, vertAdvance := f.VerticalMetrics(g, 0)
	glyph.Metrics = font.Metrics{
		BearingX: fixed.Mul(left, f.size.XScale), Advance: fixed.Mul(advance, f.size.XScale),
		VertBearingY: fixed.Mul(top, f.size.YScale), VertAdvance: fixed.Mul(vertAdvance, f.size.YScale),
	}
	return nil
}

// load adds a glyph to the outline.
//
// Parameters:
//   - g: the glyph.
//   - depth: the number of composite glyphs that contain the glyph.
func (l *loader) load(g, depth int) error {
	if depth > maxDepth {
		return font.ErrFont
	}
	if g >= l.Glyphs {
		return font.ErrGlyph
	}
	start, size := l.location(g)
	b := l.glyf.Slice(start, size)
	l.contours, l.box = 0, outline.Box{}
	if size > 0 {
		if size < 10 {
			return font.ErrFont
		}
		l.contours = b.I16(0)
	}
	if l.contours != 0 {
		l.box = outline.Box{XMin: int64(b.I16(2)), YMin: int64(b.I16(4)), XMax: int64(b.I16(6)), YMax: int64(b.I16(8))}
	}
	var left int64
	left, l.advance = l.HorizontalMetrics(g)
	l.topBearing, l.vertAdvance = l.VerticalMetrics(g, l.box.YMax)
	if depth == 0 {
		l.linear = l.advance
	}
	l.setCorners(left)
	switch {
	case l.contours > 0:
		return l.loadSimple(b[10:])
	case l.contours < 0:
		return l.loadComposite(b[10:], g, depth)
	}
	l.scale(l.corners[:])
	return nil
}

// setCorners calculates the additional points from the metrics.
//
// Parameters:
//   - left: the left bearing.
func (l *loader) setCorners(left int64) {
	x := l.box.XMin - left
	y := l.box.YMax + l.topBearing
	l.corners = [phantoms]fixed.Vector{{X: x}, {X: x + l.advance}, {Y: y}, {Y: y - l.vertAdvance}}
	if !l.mode.NoHinting && !l.mode.Monochrome {
		l.corners[2].X, l.corners[3].X = l.advance/2, l.advance/2
	}
}

// scale changes points from font units to 1/64 pixel.
func (l *loader) scale(points []fixed.Vector) {
	if l.mode.Unscaled {
		return
	}
	for i := range points {
		p := &points[i]
		p.X, p.Y = fixed.Mul(p.X, l.size.XScale), fixed.Mul(p.Y, l.size.YScale)
	}
}

// loadSimple adds a glyph that has contours.
func (l *loader) loadSimple(b data.Bytes) error {
	o := l.out
	base, firstContour := len(o.Points), len(o.Contours)
	if l.contours >= 0xFFF || !b.Has(0, 2*l.contours+2) {
		return font.ErrFont
	}
	last := -1
	for i := range l.contours {
		end := b.U16(2 * i)
		if end <= last {
			return font.ErrFont
		}
		last = end
		o.Contours = append(o.Contours, base+end)
	}
	count := last + 1
	p := 2 * l.contours
	size := b.U16(p)
	code := b.Slice(p+2, size)
	if code == nil {
		return font.ErrFont
	}
	if err := l.readPoints(b[p+2+size:], count); err != nil {
		return err
	}

	o.Points = append(o.Points, l.corners[:]...)
	o.Tags = append(o.Tags, make([]byte, phantoms)...)
	points := o.Points[base:]
	if l.hinted {
		l.orus = append(l.orus[:0], points...)
	}
	l.scale(points)
	copy(l.corners[:], points[count:])
	if l.hinted {
		l.hint(code, base, firstContour, false)
	}
	o.Points, o.Tags = o.Points[:base+count], o.Tags[:base+count]
	return nil
}

// readPoints reads the flags and the coordinates of points.
//
// Parameters:
//   - b: the data.
//   - count: the number of points.
func (l *loader) readPoints(b data.Bytes, count int) error {
	o := l.out
	base := len(o.Tags)
	o.Tags = slices.Grow(o.Tags, count+phantoms)[:base+count]
	o.Points = slices.Grow(o.Points, count+phantoms)[:base+count]
	tags, points := o.Tags[base:], o.Points[base:]
	p := 0
	for i := 0; i < count; {
		if p >= len(b) {
			return font.ErrFont
		}
		flags := b[p]
		p++
		tags[i] = flags
		i++
		if flags&pointRepeat == 0 {
			continue
		}
		if p >= len(b) || i+int(b[p]) > count {
			return font.ErrFont
		}
		for range b[p] {
			tags[i] = flags
			i++
		}
		p++
	}
	if tags[0]&pointOverlap != 0 {
		l.overlap = true
	}
	b, ok := readCoordinates(b[p:], tags, points, pointXShort, pointXSame, true)
	if !ok {
		return font.ErrFont
	}
	if _, ok = readCoordinates(b, tags, points, pointYShort, pointYSame, false); !ok {
		return font.ErrFont
	}
	for i := range tags {
		tags[i] &= pointOn
	}
	return nil
}

// readCoordinates reads one coordinate of points.
//
// Parameters:
//   - b: the data.
//   - tags: the flags of the points.
//   - points: receives the coordinates.
//   - short, same: the bits for this coordinate.
//   - horizontal: read the x coordinate.
//
// The result is the data after the coordinates, and false if the data is not complete.
func readCoordinates(b data.Bytes, tags []byte, points []fixed.Vector, short, same byte, horizontal bool) (data.Bytes, bool) {
	value, p := int64(0), 0
	for i, flags := range tags {
		switch {
		case flags&short != 0:
			if p+1 > len(b) {
				return nil, false
			}
			d := int64(b[p])
			if flags&same == 0 {
				d = -d
			}
			value += d
			p++
		case flags&same == 0:
			if p+2 > len(b) {
				return nil, false
			}
			value += int64(b.I16(p))
			p += 2
		}
		*axis(&points[i], horizontal) = value
	}
	return b[p:], true
}

// hint runs the program of a glyph.
//
// Parameters:
//   - code: the program.
//   - point, contour: the first point and the first contour of the glyph.
//   - composite: the glyph consists of other glyphs.
func (l *loader) hint(code data.Bytes, point, contour int, composite bool) {
	o, m := l.out, l.interp
	cur := o.Points[point:]
	n := len(cur)
	if len(code) > 0 {
		l.org = append(l.org[:0], cur...)
	}
	m.xScale, m.yScale = l.size.XScale, l.size.YScale
	if composite {
		m.xScale, m.yScale = fixed.One, fixed.One
		l.orus = append(l.orus[:0], cur...)
	}
	cur[n-4].X, cur[n-3].X = fixed.PixRound(cur[n-4].X), fixed.PixRound(cur[n-3].X)
	cur[n-2].Y, cur[n-1].Y = fixed.PixRound(cur[n-2].Y), fixed.PixRound(cur[n-1].Y)
	if len(code) > 0 {
		z := zone{org: l.org, cur: cur, orus: l.orus, tags: o.Tags[point:], contours: o.Contours[contour:], first: point}
		m.runGlyphProgram(code, z, composite)
	}
	if m.keep == 0 {
		copy(l.corners[:], cur[n-phantoms:])
	}
}

// readParts reads the list of the parts of a composite glyph.
//
// The result includes the data after the list.
func (l *loader) readParts(b data.Bytes) ([]part, data.Bytes, error) {
	var parts []part
	for more := true; more; {
		q := part{flags: b.U16(0), glyph: b.U16(2), matrix: fixed.Identity}
		if !b.Has(0, 4) || q.glyph >= l.Glyphs {
			return nil, nil, font.ErrFont
		}
		more = q.flags&partMore != 0
		b = b[4:]
		size := 2
		words, offsets := q.flags&partWords != 0, q.flags&partOffsets != 0
		switch {
		case words && offsets:
			q.arg1, q.arg2, size = int64(b.I16(0)), int64(b.I16(2)), 4
		case words:
			q.arg1, q.arg2, size = int64(b.U16(0)), int64(b.U16(2)), 4
		case offsets:
			q.arg1, q.arg2 = int64(b.I8(0)), int64(b.I8(1))
		default:
			q.arg1, q.arg2 = int64(b.U8(0)), int64(b.U8(1))
		}
		coefficient := func() int64 {
			size += 2
			return int64(b.I16(size-2)) * 4
		}
		m := &q.matrix
		switch {
		case q.flags&partScale != 0:
			m.XX = coefficient()
			m.YY = m.XX
		case q.flags&partXYScale != 0:
			m.XX, m.YY = coefficient(), coefficient()
		case q.flags&partMatrix != 0:
			m.XX, m.YX, m.XY, m.YY = coefficient(), coefficient(), coefficient(), coefficient()
		}
		if !b.Has(0, size) {
			return nil, nil, font.ErrFont
		}
		b = b[size:]
		parts = append(parts, q)
	}
	return parts, b, nil
}

// loadComposite adds a glyph that consists of other glyphs.
//
// Parameters:
//   - b: the data of the glyph.
//   - g: the glyph.
//   - depth: the number of composite glyphs that contain the glyph.
func (l *loader) loadComposite(b data.Bytes, g, depth int) error {
	l.parents = l.parents[:min(depth, len(l.parents))]
	if slices.Contains(l.parents, g) {
		return font.ErrFont
	}
	l.parents = append(l.parents, g)
	o := l.out
	base, firstContour := len(o.Points), len(o.Contours)
	parts, rest, err := l.readParts(b)
	if err != nil {
		return err
	}
	l.scale(l.corners[:])
	for i := range parts {
		q := &parts[i]
		corners, vertAdvance := l.corners, l.vertAdvance
		start := len(o.Points)
		if err := l.load(q.glyph, depth+1); err != nil {
			return err
		}
		if q.flags&partMyMetrics == 0 {
			l.corners, l.vertAdvance = corners, vertAdvance
		}
		if len(o.Points) == start {
			continue
		}
		if err := l.placePart(q, base, start); err != nil {
			return err
		}
	}
	if depth == 0 && parts[0].flags&partOverlap != 0 {
		l.overlap = true
	}
	if !l.hinted || parts[len(parts)-1].flags&partInstructions == 0 || len(o.Points) == base {
		return nil
	}

	size := rest.U16(0)
	if size == 0 {
		return nil
	}
	code := rest.Slice(2, size)
	if code == nil {
		return font.ErrFont
	}
	count := len(o.Points)
	o.Points = append(o.Points, l.corners[:]...)
	o.Tags = append(o.Tags, make([]byte, phantoms)...)
	for i := base; i < count; i++ {
		o.Tags[i] &^= touchX | touchY
	}
	l.hint(code, base, firstContour, true)
	o.Points, o.Tags = o.Points[:count], o.Tags[:count]
	return nil
}

// placePart transforms a part of a composite glyph and moves it to its position.
//
// Parameters:
//   - q: the part.
//   - base: the first point of the composite glyph.
//   - start: the first point of the part.
func (l *loader) placePart(q *part, base, start int) error {
	points := l.out.Points
	part := outline.Outline{Points: points[start:]}
	if q.scaled() {
		part.Transform(&q.matrix)
	}
	if q.flags&partOffsets == 0 {
		p1, p2 := base+int(q.arg1), start+int(q.arg2)
		if p1 >= start || p2 >= len(points) {
			return font.ErrFont
		}
		part.Translate(points[p1].Sub(points[p2]))
		return nil
	}
	d := fixed.Vector{X: q.arg1, Y: q.arg2}
	if d == (fixed.Vector{}) {
		return nil
	}
	if q.scaled() && q.flags&partScaledOffset != 0 {
		d.X = fixed.Mul(d.X, fixed.Vector{X: q.matrix.XX, Y: q.matrix.XY}.Length())
		d.Y = fixed.Mul(d.Y, fixed.Vector{X: q.matrix.YY, Y: q.matrix.YX}.Length())
	}
	if !l.mode.Unscaled {
		d = fixed.Vector{X: fixed.Mul(d.X, l.size.XScale), Y: fixed.Mul(d.Y, l.size.YScale)}
		if q.flags&partRound != 0 && l.hinted {
			if l.interp.keep == 0 {
				d.X = fixed.PixRound(d.X)
			}
			d.Y = fixed.PixRound(d.Y)
		}
	}
	part.Translate(d)
	return nil
}

// setMetrics calculates the metrics of the glyph.
//
// Parameters:
//   - g: the glyph.
//   - widths: the advances for the current size from the table "hdmx", or nil.
//   - m: receives the metrics.
func (l *loader) setMetrics(g int, widths data.Bytes, m *font.Metrics) {
	yScale := int64(fixed.One)
	if !l.mode.Unscaled {
		yScale = l.size.YScale
	}
	box := l.out.ControlBox()
	m.SetBox(box)
	m.LinearAdvance = l.linear
	m.Advance = l.corners[1].X - l.corners[0].X
	if widths != nil {
		m.Advance = int64(widths.U8(g)) * 64
	}
	var top, advance int64
	if l.VerticalAdvances() {
		top = int64(int16(fixed.Div(l.corners[2].Y-box.YMax, yScale)))
		if l.corners[2].Y > l.corners[3].Y {
			advance = int64(uint16(fixed.Div(l.corners[2].Y-l.corners[3].Y, yScale)))
		}
	} else {
		ascender, descender := l.VerticalExtent()
		height := int64(int16(fixed.Div(box.YMax-box.YMin, yScale)))
		advance = ascender - descender
		top = (advance - height) / 2
	}
	m.LinearVertAdvance = advance
	if !l.mode.Unscaled {
		top, advance = fixed.Mul(top, yScale), fixed.Mul(advance, yScale)
	}
	m.VertBearingX = m.BearingX - m.Advance/2
	m.VertBearingY = top
	m.VertAdvance = advance
}
