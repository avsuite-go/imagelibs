// Copyright (C) 2003-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/autofit/afglobal.c, src/autofit/afloader.c and src/autofit/afdummy.c of FreeType 2.14.3.

// Package autofit has the automatic hinter. It moves the points of an outline so that the stems of the glyph fit to
// the pixels. It does not use the hints in the font.
package autofit

import (
	"strings"

	"github.com/avsuite-go/imagelibs/freetype/internal/fixed"
	"github.com/avsuite-go/imagelibs/freetype/internal/font"
	"github.com/avsuite-go/imagelibs/freetype/internal/outline"
)

// Target is the purpose of the hints.
type Target int

const (
	Normal Target = iota // pictures with gray levels and full hints
	Light                // pictures with gray levels and only vertical hints
	Mono                 // pictures without gray levels
)

// unirange is a range of characters.
type unirange struct{ first, last uint32 }

// script has the properties of a writing script.
type script struct {
	ranges      []unirange
	nonBase     []unirange // the characters that are only accents
	topToBottom bool       // the glyphs hang from their top line
	standard    string     // the characters that show the typical width of the stems
}

// style is a combination of a script and its zones.
type style struct {
	system    int
	script    int
	blues     int  // the first set of characters in blueSets
	isDefault bool // the style does not need a feature of the font
}

// blueString has characters with the same height, and the properties of this height.
type blueString struct {
	characters string
	properties uint8
}

// styleHani is the index of the style for glyphs that have no other style.
const styleHani = 86

// writingSystem has the methods to find the hints for a group of scripts.
type writingSystem interface {
	// initialize measures the font. The result is false if the style is not usable.
	initialize(f *Hinter, m *styleMetrics) bool
	// setSize scales the measurements.
	setSize(m *styleMetrics, scale [dimensions]int64)
	// prepare selects the methods for a target.
	prepare(h *hints, target Target, italic bool)
	// apply finds the hints for an outline and moves its points.
	apply(h *hints, g int, o *outline.Outline)
}

// systems has the writing systems in the order of the field system.
var systems = [...]writingSystem{dummy{}, latin{}, cjk{}, indic{}}

// width is a distance in font units, its scaled value and its value with hints.
type width struct{ org, cur, fit int64 }

// blueZone is a height where many glyphs of a script start or end.
type blueZone struct {
	ref, shoot          width // the position of flat shapes and of round shapes
	ascender, descender int64
	flags               uint8
	active              bool
}

// has tells if the zone has all flags.
func (b *blueZone) has(flags uint8) bool { return b.flags&flags == flags }

// top tells if the zone is at the top of a shape.
func (b *blueZone) top() bool { return b.flags&(blueTop|blueSubTop) != 0 }

// axisMetrics has the measurements for one dimension.
type axisMetrics struct {
	orgScale, scale int64
	widths          []width // the typical widths of the stems
	edgeDistance    int64   // segments with a smaller distance are on the same edge
	standardWidth   int64
	extraLight      bool
	blues           []blueZone
}

// styleMetrics has the measurements for one style.
type styleMetrics struct {
	system      writingSystem
	style       int
	unitsPerEM  int64
	ppem        int
	scale       [dimensions]int64
	axis        [dimensions]axisMetrics
	digits      bool           // all digits have the same advance
	adjustments map[int]uint32 // how to move the accents of the glyphs
	nonBase     []bool
}

// script returns the script of the style.
func (m *styleMetrics) script() *script { return &scripts[styles[m.style].script] }

// constant returns a distance for an em square with 2048 units, scaled to the em square of the font.
func (m *styleMetrics) constant(c int64) int64 { return c * m.unitsPerEM / 2048 }

// Hinter finds hints for the glyphs of a font.
type Hinter struct {
	driver  font.Driver
	charmap *font.Charmap
	styles  []int
	digits  []bool
	nonBase []bool
	metrics map[int]*styleMetrics
	hints   hints
	glyph   font.Glyph
}

// New makes a Hinter for a font.
func New(driver font.Driver) *Hinter {
	n := driver.Info().Glyphs
	f := &Hinter{driver: driver, charmap: font.UnicodeCharmap(driver.Info().Charmaps), metrics: map[int]*styleMetrics{},
		styles: make([]int, n), digits: make([]bool, n), nonBase: make([]bool, n)}
	const unassigned = -1
	for g := range f.styles {
		f.styles[g] = unassigned
	}
	if f.charmap != nil {
		for i, s := range styles {
			if !s.isDefault {
				continue
			}
			f.forGlyphs(scripts[s.script].ranges, func(g int) {
				if f.styles[g] == unassigned {
					f.styles[g] = i
				}
			})
			f.forGlyphs(scripts[s.script].nonBase, func(g int) {
				if f.styles[g] == i {
					f.nonBase[g] = true
				}
			})
		}
		for c := uint32('0'); c <= '9'; c++ {
			if g := f.charmap.Index(c); g != 0 {
				f.digits[g] = true
			}
		}
	}
	for g := range f.styles {
		if f.styles[g] == unassigned {
			f.styles[g] = styleHani
		}
	}
	return f
}

// forGlyphs calls visit for the glyphs of all characters in the ranges.
func (f *Hinter) forGlyphs(ranges []unirange, visit func(g int)) {
	for _, r := range ranges {
		if g := f.charmap.Index(r.first); g != 0 {
			visit(g)
		}
		for c, g := f.charmap.Next(r.first); g != 0 && c <= r.last; c, g = f.charmap.Next(c) {
			visit(g)
		}
	}
}

// styleOf returns the measurements for the style of a glyph.
func (f *Hinter) styleOf(g int) *styleMetrics {
	for {
		s := f.styles[g]
		if m := f.metrics[s]; m != nil {
			return m
		}
		m := &styleMetrics{system: systems[styles[s].system], style: s, unitsPerEM: f.driver.Info().UnitsPerEM, nonBase: f.nonBase}
		if m.system.initialize(f, m) {
			f.metrics[s] = m
			return m
		}
		// The font has no zones for this script. Do not change the glyphs.
		for i := range f.styles {
			if f.styles[i] == s {
				f.styles[i] = styleNone
			}
		}
	}
}

// word returns the glyph for a string that has only one character. Otherwise it returns 0.
func (f *Hinter) word(s string) int {
	glyph := 0
	for i, c := range s {
		if i > 0 {
			return 0
		}
		glyph = f.charmap.Index(uint32(c))
	}
	return glyph
}

// unscaled loads a glyph in font units. The result is nil if this is not possible.
func (f *Hinter) unscaled(g int) *font.Glyph {
	if f.driver.Load(g, font.Mode{Unscaled: true}, &f.glyph) != nil {
		return nil
	}
	return &f.glyph
}

// findWidths measures the typical widths of the stems.
func (f *Hinter) findWidths(m *styleMetrics) {
	glyph := 0
	for _, s := range strings.Fields(m.script().standard) {
		if glyph = f.word(s); glyph != 0 {
			break
		}
	}
	if glyph != 0 {
		if g := f.unscaled(glyph); g != nil && len(g.Outline.Points) > 0 {
			h := &hints{metrics: &styleMetrics{unitsPerEM: m.unitsPerEM}, scale: [dimensions]int64{fixed.One, fixed.One}}
			h.load(&g.Outline, m.unitsPerEM)
			for d := range dimensions {
				h.findSegments(d)
				h.linkSegments(d, 0)
				m.axis[d].widths = h.stemWidths(d)
			}
		}
	}
	for d := range m.axis {
		a := &m.axis[d]
		a.standardWidth = m.constant(50)
		if len(a.widths) > 0 {
			a.standardWidth = a.widths[0].org
		}
		a.edgeDistance = a.standardWidth / 5
	}
}

// stemWidths returns the widths of the stems of a glyph. Similar widths become one width.
func (h *hints) stemWidths(d dimension) []width {
	const maxWidths = 16
	var widths []int64
	segments := h.axis[d].segments
	for i := range segments {
		s := &segments[i]
		if s.link != nil && s.link.link == s && s.link.index > i && len(widths) < maxWidths {
			widths = append(widths, s.distance(s.link))
		}
	}
	return joinWidths(widths, h.metrics.unitsPerEM/100)
}

// joinWidths sorts widths and replaces similar widths with their average.
//
// Parameters:
//   - table: the widths.
//   - threshold: the largest difference of similar widths.
func joinWidths(table []int64, threshold int64) []width {
	if len(table) == 0 {
		return []width{{}} // the C library does the same
	}
	sortPositions(table)
	if n := len(table); n > 1 {
		start := 0
		value := table[0]
		for i := 1; i < n; i++ {
			similar := table[i]-value <= threshold
			if similar && i != n-1 {
				continue
			}
			end := i
			if similar {
				end++
			}
			sum := int64(0)
			for j := start; j < end; j++ {
				sum += table[j]
				table[j] = 0
			}
			table[start] = sum / int64(end)
			i = end
			if i < n-1 {
				start = i + 1
				value = table[start]
			}
		}
	}
	widths := []width{{org: table[0]}}
	for _, w := range table[1:] {
		if w != 0 {
			widths = append(widths, width{org: w})
		}
	}
	return widths
}

// checkDigits finds out if all digits have the same advance.
func (f *Hinter) checkDigits(m *styleMetrics) {
	m.digits = true
	first := int64(-1)
	for c := uint32('0'); c <= '9'; c++ {
		g := f.charmap.Index(c)
		if g == 0 {
			continue
		}
		advance := int64(0)
		if a, ok := f.driver.(font.Advancer); ok {
			advance = a.Advance(g)
		} else if glyph := f.unscaled(g); glyph != nil {
			advance = glyph.Metrics.Advance
		}
		if first < 0 {
			first = advance
		} else if advance != first {
			m.digits = false
			return
		}
	}
}

// Load loads a glyph with hints.
//
// Parameters:
//   - g: the glyph.
//   - target: the purpose of the hints.
//   - size: the size of the font.
//   - glyph: receives the glyph.
func (f *Hinter) Load(g int, target Target, size *font.SizeMetrics, glyph *font.Glyph) error {
	if g < 0 || g >= len(f.styles) {
		return font.ErrGlyph
	}
	m := f.styleOf(g)
	m.ppem = size.XPPEM
	m.system.setSize(m, [dimensions]int64{size.XScale, size.YScale})
	h := &f.hints
	h.metrics = m
	h.noHorizontal, h.noAdvance, h.adjustStems, h.mono = false, false, false, false
	m.system.prepare(h, target, f.driver.Info().Italic)
	if err := f.driver.Load(g, font.Mode{Unscaled: true}, glyph); err != nil {
		return err
	}

	// The points left and right give the advance.
	left, right := int64(0), fixed.Mul(glyph.Metrics.Advance, h.scale[horizontal])
	t := &glyph.Metrics
	if len(glyph.Outline.Points) > 0 {
		m.system.apply(h, g, &glyph.Outline)
		oldLeft, oldRight := left, right
		edges := h.axis[horizontal].edges
		if target != Light && len(edges) > 1 && !h.noAdvance {
			left, right, oldLeft, oldRight = fitAdvance(&edges[0], &edges[len(edges)-1], right)
		} else {
			left, right = fixed.PixRound(left), fixed.PixRound(right)
		}
		t.LeftSideDelta, t.RightSideDelta = left-oldLeft, right-oldRight
	}

	vertX := fixed.Mul(t.VertBearingX-t.BearingX, m.scale[horizontal])
	vertY := fixed.Mul(t.VertBearingY-t.BearingY, m.scale[vertical])
	glyph.Outline.Translate(fixed.Vector{X: -left})
	box := glyph.Outline.ControlBox()
	box = outline.Box{XMin: fixed.PixFloor(box.XMin), YMin: fixed.PixFloor(box.YMin),
		XMax: fixed.PixCeil(box.XMax), YMax: fixed.PixCeil(box.YMax)}
	t.SetBox(box)
	t.VertBearingX, t.VertBearingY = fixed.PixFloor(box.XMin+vertX), fixed.PixFloor(box.YMax+vertY)
	if target != Light && (f.driver.Info().FixedWidth || f.digits[g] && m.digits) {
		t.Advance = fixed.Mul(t.Advance, m.scale[horizontal])
		t.LeftSideDelta, t.RightSideDelta = 0, 0
	} else if t.Advance != 0 {
		t.Advance = right - left
	}
	t.Advance = fixed.PixRound(t.Advance)
	t.VertAdvance = fixed.PixRound(fixed.Mul(t.VertAdvance, m.scale[vertical]))
	return nil
}

// fitAdvance rounds the advance so that the distances to the neighbors of the glyph do not change much.
//
// Parameters:
//   - first, last: the left edge and the right edge of the glyph.
//   - advance: the scaled advance.
//
// The results are the start and the end of the glyph, with and without rounding.
func fitAdvance(first, last *edge, advance int64) (left, right, exactLeft, exactRight int64) {
	oldLeft, oldRight := first.opos, advance-last.opos
	exactLeft, exactRight = first.pos-oldLeft, last.pos+oldRight
	// Keep a minimum distance for very small bearings.
	if oldLeft < 24 {
		exactLeft -= 8
	}
	if oldRight < 24 {
		exactRight += 8
	}
	left, right = fixed.PixRound(exactLeft), fixed.PixRound(exactRight)
	if left >= first.pos && oldLeft > 0 {
		left -= 64
	}
	if right <= last.pos && oldRight > 0 {
		right += 64
	}
	return left, right, exactLeft, exactRight
}

// dummy is the writing system for glyphs without hints.
type dummy struct{}

func (dummy) initialize(*Hinter, *styleMetrics) bool { return true }

func (dummy) setSize(m *styleMetrics, scale [dimensions]int64) { m.scale = scale }

func (dummy) prepare(h *hints, _ Target, _ bool) { h.scale = h.metrics.scale }

func (dummy) apply(h *hints, _ int, o *outline.Outline) {
	h.load(o, h.metrics.unitsPerEM)
	h.save(o)
}
