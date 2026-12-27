// Copyright (C) 2003-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/autofit/aflatin.c of FreeType 2.14.3.

package autofit

import (
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/avsuite-go/imagelibs/freetype/internal/fixed"
	"github.com/avsuite-go/imagelibs/freetype/internal/outline"
)

// These flags describe a zone.
const (
	blueTop = 1 << iota
	blueSubTop
	blueNeutral
	blueXHeight // the zone changes the vertical scale
	blueBottom
	blueSmallBottom
)

// These are the properties of a set of characters in blueSets.
const (
	setTop           = 0x01
	setSubTop        = 0x02
	setNeutral       = 0x04
	setXHeight       = 0x08
	setLong          = 0x10
	setCapitalBottom = 0x20
	setSmallBottom   = 0x40
	setHorizontal    = 0x02 // only for Chinese, Japanese and Korean characters
)

// latinFlags has the flag of a zone for each property.
var latinFlags = [...]struct{ property, flag uint8 }{
	{setTop, blueTop}, {setSubTop, blueSubTop}, {setNeutral, blueNeutral}, {setXHeight, blueXHeight},
	{setCapitalBottom, blueBottom}, {setSmallBottom, blueSmallBottom},
}

// latin is the writing system for alphabets with horizontal zones, such as Latin, Greek and Cyrillic.
type latin struct{}

func (latin) initialize(f *Hinter, m *styleMetrics) bool {
	if f.charmap == nil {
		return true
	}
	f.findWidths(m)
	if !f.findZones(m) {
		return false
	}
	f.checkDigits(m)
	m.adjustments = map[int]uint32{}
	for _, c := range slices.Sorted(maps.Keys(adjustments)) {
		if g := f.charmap.Index(c); g != 0 {
			m.adjustments[g] = adjustments[c]
		}
	}
	return true
}

// findZones measures the heights where the glyphs start and end. The result is false if there are no zones.
func (f *Hinter) findZones(m *styleMetrics) bool {
	a := &m.axis[vertical]
	for _, set := range blueSets[styles[m.style].blues:] {
		if set.characters == "" {
			break
		}
		var flats, rounds []int64
		zone := blueZone{}
		for _, word := range strings.Fields(set.characters) {
			g := f.word(word)
			if g == 0 {
				continue
			}
			glyph := f.unscaled(g)
			if glyph == nil || len(glyph.Outline.Points) <= 2 {
				continue
			}
			y, round, ok := zone.measure(&glyph.Outline, set.properties, m.unitsPerEM)
			switch {
			case !ok:
			case round:
				rounds = append(rounds, y)
			default:
				flats = append(flats, y)
			}
		}
		if zone.set(flats, rounds, set.properties&(setTop|setSubTop) != 0) {
			for _, p := range latinFlags {
				if set.properties&p.property != 0 {
					zone.flags |= p.flag
				}
			}
			a.blues = append(a.blues, zone)
		}
	}
	if len(a.blues) == 0 {
		return false
	}
	separateZones(a.blues)
	return true
}

// set sets the position of a zone from the median of its samples. The result is false if there are no samples.
//
// Parameters:
//   - refs: the positions of the shapes that end at the zone.
//   - shoots: the positions of the shapes that go a small distance through the zone.
//   - above: the shapes go up through the zone.
func (b *blueZone) set(refs, shoots []int64, above bool) bool {
	if len(refs) == 0 && len(shoots) == 0 {
		return false
	}
	if len(refs) == 0 {
		refs = shoots
	} else if len(shoots) == 0 {
		shoots = refs
	}
	sortPositions(refs)
	sortPositions(shoots)
	ref, shoot := refs[len(refs)/2], shoots[len(shoots)/2]
	if ref != shoot && above != (shoot > ref) {
		ref = (ref + shoot) / 2
		shoot = ref
	}
	b.ref.org, b.shoot.org = ref, shoot
	return true
}

// sortPositions sorts numbers.
func sortPositions(p []int64) { slices.Sort(p) }

// separateZones changes the zones so that they do not overlap.
func separateZones(zones []blueZone) {
	sorted := make([]*blueZone, len(zones))
	for i := range zones {
		sorted[i] = &zones[i]
	}
	// sides returns the inner and the outer position of a zone.
	sides := func(b *blueZone) (inner, outer *int64) {
		if b.top() {
			return &b.ref.org, &b.shoot.org
		}
		return &b.shoot.org, &b.ref.org
	}
	slices.SortStableFunc(sorted, func(a, b *blueZone) int {
		x, _ := sides(a)
		y, _ := sides(b)
		return int(*x - *y)
	})
	for i := range len(sorted) - 1 {
		_, a := sides(sorted[i])
		_, b := sides(sorted[i+1])
		*a = min(*a, *b)
	}
}

// contourWalk goes through the points of one contour.
type contourWalk struct {
	o           *outline.Outline
	first, last int
}

// next returns the index of the point after i.
func (c *contourWalk) next(i int) int {
	if i < c.last {
		return i + 1
	}
	return c.first
}

// prev returns the index of the point before i.
func (c *contourWalk) prev(i int) int {
	if i > c.first {
		return i - 1
	}
	return c.last
}

// onCurve tells if a point is on the curve.
func (c *contourWalk) onCurve(i int) bool { return c.o.Tags[i]&outline.TagMask == outline.TagOn }

// level tells if two points have almost the same height.
func (c *contourWalk) level(i int, x, y int64) bool {
	dist := fixed.Abs(c.o.Points[i].Y - y)
	return dist <= 5 || fixed.Abs(c.o.Points[i].X-x) > 20*dist
}

// flatRun is a part of a contour that is almost horizontal.
type flatRun struct {
	first, last     int
	onFirst, onLast int // the first point and the last point on the curve, or -1
}

// newFlatRun returns a run with one point.
func (c *contourWalk) newFlatRun(i int) flatRun {
	if c.onCurve(i) {
		return flatRun{i, i, i, i}
	}
	return flatRun{i, i, -1, -1}
}

// measure finds the highest or the lowest point of a glyph.
//
// Parameters:
//   - o: the outline.
//   - properties: the properties of the set of characters.
//   - unitsPerEM: the size of the em square.
//
// The results are the position, and if the shape is round there. The last result is false if the glyph is not usable.
func (b *blueZone) measure(o *outline.Outline, properties uint8, unitsPerEM int64) (y int64, round, ok bool) {
	sign := int64(-1)
	if properties&(setTop|setSubTop) != 0 {
		sign = 1
	}
	best := -1
	walk := contourWalk{o: o}
	first := 0
	for _, last := range o.Contours {
		if last > first {
			start := best
			for i := first; i <= last; i++ {
				p := o.Points[i].Y
				better := best < 0 || sign*p > sign*y
				if better {
					best, y = i, p
				}
				if better == (sign > 0) {
					b.ascender = max(b.ascender, p)
				} else {
					b.descender = min(b.descender, p)
				}
			}
			if best != start {
				walk.first, walk.last = first, last
			}
		}
		first = last + 1
	}
	if best < 0 {
		return 0, false, true
	}

	run := walk.flatAround(best)
	if properties&setLong != 0 {
		var usable bool
		if run, y, usable = walk.longRun(best, run, unitsPerEM); !usable {
			return 0, false, false
		}
	}
	points := o.Points
	if run.onFirst < 0 || run.onLast < 0 || fixed.Abs(points[run.onLast].X-points[run.onFirst].X) <= unitsPerEM/14 {
		round = !walk.onCurve(run.first) || !walk.onCurve(run.last)
	}
	return y, round, !round || properties&setNeutral == 0
}

// flatAround returns the points around a point that have almost the same height.
func (c *contourWalk) flatAround(best int) flatRun {
	run := c.newFlatRun(best)
	at := c.o.Points[best]
	for i := best; ; {
		if i = c.prev(i); !c.level(i, at.X, at.Y) {
			break
		}
		run.first = i
		if c.onCurve(i) {
			run.onFirst = i
			if run.onLast < 0 {
				run.onLast = i
			}
		}
		if i == best {
			break
		}
	}
	for i := best; ; {
		if i = c.next(i); !c.level(i, at.X, at.Y) {
			break
		}
		run.last = i
		if c.onCurve(i) {
			run.onLast = i
			if run.onFirst < 0 {
				run.onFirst = i
			}
		}
		if i == best {
			break
		}
	}
	return run
}

// longRun replaces a short run with a long run that is near.
//
// Parameters:
//   - best: the extreme point.
//   - run: the run at the extreme point.
//   - unitsPerEM: the size of the em square.
//
// The results are the run and its height. The last result is false if the glyph is not usable.
func (c *contourWalk) longRun(best int, run flatRun, unitsPerEM int64) (flatRun, int64, bool) {
	points := c.o.Points
	bestX, bestY := points[best].X, points[best].Y
	minLength, maxHeight := unitsPerEM/25, unitsPerEM/4
	if fixed.Abs(points[run.last].X-points[run.first].X) >= minLength || run.last-run.first+2 > c.last-c.first {
		return run, bestY, true
	}
	// Find the direction of the contour at the extreme point.
	prev := c.prev(best)
	for prev != best && points[prev].X == bestX {
		prev = c.prev(prev)
	}
	if prev == best {
		return run, bestY, false
	}
	toRight := points[prev].X < bestX

	// This is the first point after the run at the extreme point. The original code uses it in a comparison below.
	after := best
	for {
		if after = c.next(after); !c.level(after, bestX, bestY) || after == best {
			break
		}
	}
	last := run.last
	r := flatRun{}
	started := false
	for {
		if !started {
			r = c.newFlatRun(last)
			started = true
		}
		last = c.next(last)
		from := points[r.first]
		dist := fixed.Abs(points[last].Y - from.Y)
		switch {
		case fixed.Abs(bestY-from.Y) > maxHeight || !c.level(last, from.X, from.Y):
			started = false
		default:
			r.extend(c, last)
			length := points[last].X - from.X
			if (length > 0) != toRight || fixed.Abs(length) < minLength {
				break
			}
			for {
				last = c.next(last)
				if fixed.Abs(points[last].Y-from.Y) > 5 && fixed.Abs(points[after].X-from.X) <= 20*dist {
					last = c.prev(last)
					break
				}
				r.onLast = last
				r.extend(c, last)
				if last == run.first {
					break
				}
			}
			r.last = last
			return r, from.Y, true
		}
		if last == run.first {
			return run, bestY, true
		}
	}
}

// extend adds a point to the end of a run.
func (r *flatRun) extend(c *contourWalk, i int) {
	if c.onCurve(i) {
		r.onLast = i
		if r.onFirst < 0 {
			r.onFirst = i
		}
	}
}

// scaleWidths scales the typical widths of the stems.
func (a *axisMetrics) scaleWidths() {
	for i := range a.widths {
		w := &a.widths[i]
		w.cur = fixed.Mul(w.org, a.scale)
		w.fit = w.cur
	}
	a.extraLight = fixed.Mul(a.standardWidth, a.scale) < 32+8
}

// scaleZones scales the zones and activates the small zones.
//
// Parameters:
//   - fit: returns the distance between the two positions of a zone after rounding.
func (a *axisMetrics) scaleZones(fit func(b *blueZone, dist int64) int64) {
	for i := range a.blues {
		b := &a.blues[i]
		b.ref.cur, b.shoot.cur = fixed.Mul(b.ref.org, a.scale), fixed.Mul(b.shoot.org, a.scale)
		b.ref.fit, b.shoot.fit = b.ref.cur, b.shoot.cur
		dist := fixed.Mul(b.ref.org-b.shoot.org, a.scale)
		if b.active = fixed.Abs(dist) <= 48; b.active {
			b.ref.fit = fixed.PixRound(b.ref.cur)
			b.shoot.fit = b.ref.fit - fit(b, dist)
		}
	}
}

func (latin) setSize(m *styleMetrics, scale [dimensions]int64) {
	for d := range dimensions {
		a := &m.axis[d]
		if a.orgScale == scale[d] {
			continue
		}
		a.orgScale, a.scale = scale[d], scale[d]
		if d == vertical {
			a.scale = m.fitXHeight(scale[d])
		}
		m.scale[d] = a.scale
		a.scaleWidths()
		if d == horizontal {
			continue
		}
		a.scaleZones(func(_ *blueZone, dist int64) int64 {
			size := fixed.Abs(dist)
			switch {
			case size < 32:
				return 0
			case size < 48:
				size = 32
			default:
				size = 64
			}
			if dist < 0 {
				return -size
			}
			return size
		})
		a.dropCoveredZones()
	}
}

// fitXHeight returns a scale that puts the top of the small letters on a pixel boundary.
func (m *styleMetrics) fitXHeight(scale int64) int64 {
	blues := m.axis[vertical].blues
	i := slices.IndexFunc(blues, func(b blueZone) bool { return b.has(blueXHeight) })
	if i < 0 {
		return scale
	}
	const threshold = 40
	scaled := fixed.Mul(blues[i].shoot.org, scale)
	fitted := fixed.PixFloor(scaled + threshold)
	if scaled == fitted {
		return scale
	}
	newScale := fixed.MulDiv(scale, fitted, scaled)
	height := m.unitsPerEM
	for i := range blues {
		height = max(height, blues[i].ascender, -blues[i].descender)
	}
	// The scale must not change the height of the glyphs by two pixels or more.
	if fixed.Abs(fixed.Mul(height, newScale-scale)) >= 128 {
		return scale
	}
	return newScale
}

// dropCoveredZones disables the zones below the top that are at the same position as a different zone.
func (a *axisMetrics) dropCoveredZones() {
	for i := range a.blues {
		b := &a.blues[i]
		if !b.has(blueSubTop) || !b.active {
			continue
		}
		for j := range a.blues {
			c := &a.blues[j]
			if !c.has(blueSubTop) && c.active && c.ref.fit <= b.shoot.fit && c.shoot.fit >= b.ref.fit {
				b.active = false
				break
			}
		}
	}
}

func (latin) prepare(h *hints, target Target, italic bool) {
	h.scale = [dimensions]int64{h.metrics.axis[horizontal].scale, h.metrics.axis[vertical].scale}
	h.adjustStems, h.mono = target != Light, target == Mono
	h.noHorizontal = target == Light || italic
}

func (l latin) apply(h *hints, g int, o *outline.Outline) {
	m := h.metrics
	h.load(o, m.unitsPerEM)
	if !h.noHorizontal {
		l.detect(h, horizontal)
	}
	accents := accentFlags(m.adjustments[g])
	h.prepareTildes(accents)
	l.detect(h, vertical)
	limit := h.accentLimit(accents)
	if !m.nonBase[g] {
		h.findBlueEdges()
	}
	for d := range dimensions {
		if d == horizontal && h.noHorizontal {
			continue
		}
		h.hintEdges(d)
		h.alignEdgePoints(d)
		h.alignStrongPoints(d)
		h.alignWeakPoints(d)
	}
	h.separateAccents(accents, limit)
	h.save(o)
}

// detect finds the segments and the edges for a dimension.
func (latin) detect(h *hints, d dimension) {
	h.findSegments(d)
	maxWidth := int64(0)
	if w := h.metrics.axis[d].widths; len(w) > 0 {
		maxWidth = w[len(w)-1].org
	}
	h.linkSegments(d, maxWidth)
	h.findEdges(d)
}

// maxBlueDistance returns the largest distance between an edge and its zone.
func (m *styleMetrics) maxBlueDistance(scale int64) int64 {
	return min(fixed.Mul(m.unitsPerEM/40, scale), 64/2)
}

// findBlueEdges finds the zones for the horizontal edges.
func (h *hints) findBlueEdges() {
	a, m := &h.axis[vertical], &h.metrics.axis[vertical]
	limit := h.metrics.maxBlueDistance(m.scale)
	for i := range a.edges {
		e := &a.edges[i]
		if e.has(edgeNoBlue) {
			continue
		}
		best := limit
		neutral := false
		for j := range m.blues {
			b := &m.blues[j]
			isNeutral := b.has(blueNeutral)
			if !b.active || b.top() == (e.dir == a.major) && !isNeutral {
				continue
			}
			dist := fixed.Mul(fixed.Abs(e.fpos-b.ref.org), m.scale)
			if dist < best {
				best, e.blue, neutral = dist, &b.ref, isNeutral
			}
			// A round shape can go through the zone.
			if e.has(edgeRound) && dist != 0 && !isNeutral && b.top() != (e.fpos < b.ref.org) {
				if dist = fixed.Mul(fixed.Abs(e.fpos-b.shoot.org), m.scale); dist < best {
					best, e.blue, neutral = dist, &b.shoot, isNeutral
				}
			}
		}
		if neutral {
			e.flags |= edgeNeutral
		}
	}
}

// snapWidth returns the typical width that is near to a width.
func (a *axisMetrics) snapWidth(w int64) int64 {
	best, reference := int64(64+32+2), w
	for i := range a.widths {
		if dist := fixed.Abs(w - a.widths[i].cur); dist < best {
			best, reference = dist, a.widths[i].cur
		}
	}
	scaled := fixed.PixRound(reference)
	if w >= reference && w < scaled+48 || w < reference && w > scaled-48 {
		return reference
	}
	return w
}

// monoWidth returns the width of a stem for pictures without gray levels.
func (a *axisMetrics) monoWidth(d dimension, w int64) int64 {
	w = a.snapWidth(w)
	if w < 64 {
		return 64
	}
	if d == vertical {
		return fixed.PixFloor(w + 16)
	}
	return fixed.PixRound(w)
}

// stemWidth returns the width of a stem after rounding.
//
// Parameters:
//   - d: the dimension.
//   - w: the distance from the first edge to the second edge. It can be negative.
//   - baseDelta: the movement of the first edge.
//   - baseFlags, stemFlags: the flags of the two edges.
func (h *hints) stemWidth(d dimension, w, baseDelta int64, baseFlags, stemFlags uint8) int64 {
	a := &h.metrics.axis[d]
	if !h.adjustStems || a.extraLight {
		return w
	}
	dist := fixed.Abs(w)
	if h.mono {
		dist = a.monoWidth(d, dist)
	} else {
		dist = h.smoothWidth(d, dist, (w > 0) == (baseDelta > 0), baseDelta, baseFlags, stemFlags)
	}
	if w < 0 {
		return -dist
	}
	return dist
}

// smoothWidth returns the width of a stem for pictures with gray levels.
//
// Parameters:
//   - d: the dimension.
//   - dist: the width.
//   - outward: the movement of the first edge has the direction of the second edge.
//   - baseDelta: the movement of the first edge.
//   - baseFlags, stemFlags: the flags of the two edges.
func (h *hints) smoothWidth(d dimension, dist int64, outward bool, baseDelta int64, baseFlags, stemFlags uint8) int64 {
	switch {
	case stemFlags&edgeSerif != 0 && d == vertical && dist < 3*64:
		return dist
	case baseFlags&edgeRound != 0:
		if dist < 80 {
			dist = 64
		}
	case dist < 56:
		dist = 56
	}
	widths := h.metrics.axis[d].widths
	if len(widths) == 0 {
		return dist
	}
	if w := widths[0].cur; fixed.Abs(dist-w) < 40 {
		return max(w, 48)
	}
	if dist < 3*64 {
		delta := dist & 63
		switch {
		case delta < 10:
		case delta < 32:
			delta = 10
		case delta < 54:
			delta = 54
		}
		return fixed.PixFloor(dist) + delta
	}
	// Small glyphs keep more of their size.
	correction := int64(0)
	if outward && baseDelta != 0 {
		if ppem := int64(h.metrics.ppem); ppem < 10 {
			correction = baseDelta
		} else if ppem < 30 {
			correction = baseDelta * (30 - ppem) / 20
		}
	}
	return fixed.PixRound(dist - fixed.Abs(correction))
}

// alignLinkedEdge moves the second edge of a stem relative to the first edge.
func (h *hints) alignLinkedEdge(d dimension, base, stem *edge) {
	stem.pos = base.pos + h.stemWidth(d, stem.opos-base.opos, base.pos-base.opos, base.flags, stem.flags)
}

// alignSerif moves an edge by the same distance as a different edge.
func (e *edge) alignSerif(base *edge) { e.pos = base.pos + (e.opos - base.opos) }

// alignBlueEdges moves the edges at the zones. The result is the first edge that moved, or nil.
//
// Parameters:
//   - d: the dimension.
//   - align: moves the second edge of a stem.
func (h *hints) alignBlueEdges(d dimension, align func(d dimension, base, stem *edge)) *edge {
	var anchor *edge
	edges := h.axis[d].edges
	for i := range edges {
		e := &edges[i]
		if e.has(edgeDone) {
			continue
		}
		base, stem := e, e.link
		if e.blue != nil && stem != nil && stem.blue != nil {
			// Only one edge of a stem can use a neutral zone.
			if stem.has(edgeNeutral) {
				stem.blue = nil
				stem.flags &^= edgeNeutral
			} else if e.has(edgeNeutral) {
				e.blue = nil
				e.flags &^= edgeNeutral
			}
		}
		if e.blue == nil {
			if stem == nil || stem.blue == nil {
				continue
			}
			base, stem = stem, e
		}
		base.pos = base.blue.fit
		base.flags |= edgeDone
		if stem != nil && stem.blue == nil {
			align(d, base, stem)
			stem.flags |= edgeDone
		}
		if anchor == nil {
			anchor = e
		}
	}
	return anchor
}

// hintEdges finds the positions of all edges.
func (h *hints) hintEdges(d dimension) {
	edges := h.axis[d].edges
	var anchor *edge
	if d == vertical {
		anchor = h.alignBlueEdges(d, h.alignLinkedEdge)
	}
	alone := false
	for i := range edges {
		e := &edges[i]
		if e.has(edgeDone) {
			continue
		}
		stem := e.link
		switch {
		case stem == nil:
			alone = true
			continue
		case stem.blue != nil:
			h.alignLinkedEdge(d, stem, e)
			e.flags |= edgeDone
			continue
		case anchor == nil:
			anchor = e
			h.placeFirstStem(d, e, stem)
			e.flags |= edgeDone
			h.alignLinkedEdge(d, e, stem)
			continue
		}
		h.placeStem(d, anchor, e, stem)
		e.flags |= edgeDone
		stem.flags |= edgeDone
		if i > 0 && e.link != nil {
			// Keep the edges in their order.
			before := edges[i-1].pos
			wrong := e.pos < before
			if d == vertical && h.metrics.script().topToBottom {
				wrong = e.pos > before
			}
			if wrong && fixed.Abs(e.link.pos-before) > 16 {
				e.pos = before
			}
		}
	}
	if d == horizontal {
		fitThreeStems(edges, func(*edge) bool { return true })
	}
	if alone || anchor == nil {
		h.placeSingleEdges(edges, anchor)
	}
}

// centerStem returns the center for a thin stem so that the stem has one sharp side.
//
// Parameters:
//   - center: the center without hints.
//   - width: the width of the stem.
func centerStem(center, width int64) int64 {
	up, down := int64(38), int64(26)
	if width <= 64 {
		up, down = 32, 32
	}
	position := fixed.PixRound(center)
	if fixed.Abs(center-(position-up)) < fixed.Abs(center-(position+down)) {
		return position - up
	}
	return position + down
}

// placeFirstStem finds the position of the first edge if no edge has its position.
func (h *hints) placeFirstStem(d dimension, e, stem *edge) {
	length := stem.opos - e.opos
	width := h.stemWidth(d, length, 0, e.flags, stem.flags)
	if width < 96 {
		e.pos = centerStem(e.opos+length>>1, width) - width/2
	} else {
		e.pos = fixed.PixRound(e.opos)
	}
}

// placeStem finds the positions of the two edges of a stem.
//
// Parameters:
//   - d: the dimension.
//   - anchor: an edge that has its position.
//   - e, stem: the edges of the stem.
func (h *hints) placeStem(d dimension, anchor, e, stem *edge) {
	position := anchor.pos + (e.opos - anchor.opos)
	length := stem.opos - e.opos
	center := position + length>>1
	width := h.stemWidth(d, length, 0, e.flags, stem.flags)
	switch {
	case stem.has(edgeDone):
		e.pos = stem.pos - width
	case width < 96:
		c := centerStem(center, width)
		e.pos, stem.pos = c-width/2, c+width/2
	default:
		first, second := fixed.PixRound(position), fixed.PixRound(position+length)-width
		e.pos = second
		if fixed.Abs(first+width>>1-center) < fixed.Abs(second+width>>1-center) {
			e.pos = first
		}
		stem.pos = e.pos + width
	}
}

// fitThreeStems gives the three stems of a glyph such as "m" the same distance.
//
// Parameters:
//   - edges: the vertical edges.
//   - isStem: tells if an edge is the left side of a stem.
func fitThreeStems(edges []edge, isStem func(e *edge) bool) {
	n := len(edges)
	var a, b, c *edge
	switch n {
	case 6:
		a, b, c = &edges[0], &edges[2], &edges[4]
	case 12:
		a, b, c = &edges[1], &edges[5], &edges[9]
	default:
		return
	}
	if fixed.Abs((b.opos-a.opos)-(c.opos-b.opos)) >= 8 || !isStem(a) || !isStem(b) || !isStem(c) {
		return
	}
	delta := c.pos - (2*b.pos - a.pos)
	c.pos -= delta
	c.flags |= edgeDone
	if c.link != nil {
		c.link.pos -= delta
	}
	if n == 12 {
		edges[8].pos -= delta
		edges[11].pos -= delta
	}
	if c.link != nil {
		c.link.flags |= edgeDone
	}
}

// span returns the smallest and the largest coordinate of the ends of an edge.
func (h *hints) span(e *edge) (low, high int64) {
	low, high = math.MaxInt64, math.MinInt64
	for _, i := range [...]int{e.first.first, e.first.last, e.last.first, e.last.last} {
		low, high = min(low, h.points[i].v), max(high, h.points[i].v)
	}
	return low, high
}

// neighbors returns the nearest edges before and after the edge i that have their position, or nil.
func neighbors(edges []edge, i int) (before, after *edge) {
	for j := i - 1; j >= 0; j-- {
		if edges[j].has(edgeDone) {
			before = &edges[j]
			break
		}
	}
	for j := i + 1; j < len(edges); j++ {
		if edges[j].has(edgeDone) {
			after = &edges[j]
			break
		}
	}
	return before, after
}

// placeSingleEdges finds the positions of the edges that are not a part of a stem.
//
// Parameters:
//   - edges: the edges.
//   - anchor: an edge that has its position, or nil.
func (h *hints) placeSingleEdges(edges []edge, anchor *edge) {
	for i := range edges {
		e := &edges[i]
		if e.has(edgeDone) {
			continue
		}
		delta := int64(1000)
		if e.serif != nil {
			delta = fixed.Abs(e.serif.opos - e.opos)
			if delta < 64+32 && h.isBlocked(edges, e) {
				continue
			}
		}
		switch before, after := neighbors(edges, i); {
		case delta < 64+16:
			e.alignSerif(e.serif)
		case anchor == nil:
			e.pos = fixed.PixRound(e.opos)
			anchor = e
		case before == nil || after == nil:
			e.pos = anchor.pos + (e.opos-anchor.opos+16)&^31
		case after.opos == before.opos:
			e.pos = before.pos
		default:
			e.pos = before.pos + fixed.MulDiv(e.opos-before.opos, after.pos-before.pos, after.opos-before.opos)
		}
		e.flags |= edgeDone
	}
}

// isBlocked tells if there is a different edge between an edge and its serif.
func (h *hints) isBlocked(edges []edge, e *edge) bool {
	top, bottom := e.serif, e
	if e.serif.opos < e.opos {
		top, bottom = e, e.serif
	}
	low, high := h.span(top)
	low2, high2 := h.span(bottom)
	low, high = min(low, low2), max(high, high2)
	for i := bottom.index + 1; i < top.index; i++ {
		if l, r := h.span(&edges[i]); r >= low && l <= high {
			return true
		}
	}
	return false
}
