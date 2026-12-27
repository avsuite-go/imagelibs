// Copyright (C) 2006-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/autofit/afcjk.c and src/autofit/afindic.c of FreeType 2.14.3.

package autofit

import (
	"strings"

	"github.com/avsuite-go/imagelibs/freetype/internal/fixed"
	"github.com/avsuite-go/imagelibs/freetype/internal/outline"
)

// cjk is the writing system for Chinese, Japanese and Korean.
type cjk struct{}

// indic is the writing system for the scripts of India. It uses the methods of cjk without zones.
type indic struct{ cjk }

func (indic) initialize(f *Hinter, m *styleMetrics) bool {
	if f.charmap != nil {
		f.findWidths(m)
		f.checkDigits(m)
	}
	return true
}

func (cjk) initialize(f *Hinter, m *styleMetrics) bool {
	if f.charmap != nil {
		f.findWidths(m)
		f.findBoxes(m)
		f.checkDigits(m)
	}
	return true
}

// findBoxes measures the positions where the characters start and end.
func (f *Hinter) findBoxes(m *styleMetrics) {
	for _, set := range blueSets[styles[m.style].blues:] {
		if set.characters == "" {
			break
		}
		above, d := set.properties&setTop != 0, vertical
		if set.properties&setHorizontal != 0 {
			d = horizontal
		}
		// The characters before the separator fill their square. The other characters are flat.
		filled, flat, _ := strings.Cut(set.characters, "|")
		zone := blueZone{}
		if zone.set(f.extremes(filled, d, above), f.extremes(flat, d, above), !above) {
			if above {
				zone.flags = blueTop
			}
			m.axis[d].blues = append(m.axis[d].blues, zone)
		}
	}
}

// extremes returns the extreme positions of characters.
//
// Parameters:
//   - characters: the characters.
//   - d: the dimension.
//   - largest: return the largest positions. If not, return the smallest.
func (f *Hinter) extremes(characters string, d dimension, largest bool) []int64 {
	var positions []int64
	for _, word := range strings.Fields(characters) {
		g := f.word(word)
		if g == 0 {
			continue
		}
		glyph := f.unscaled(g)
		if glyph == nil || len(glyph.Outline.Points) <= 2 {
			continue
		}
		o := &glyph.Outline
		best, found, first := int64(0), false, 0
		for _, last := range o.Contours {
			if last > first {
				for _, p := range o.Points[first : last+1] {
					position := p.X
					if d == vertical {
						position = p.Y
					}
					if !found || largest && position > best || !largest && position < best {
						best, found = position, true
					}
				}
			}
			first = last + 1
		}
		positions = append(positions, best)
	}
	return positions
}

func (cjk) setSize(m *styleMetrics, scale [dimensions]int64) {
	m.scale = scale
	for d := range m.axis {
		a := &m.axis[d]
		if a.orgScale == scale[d] {
			continue
		}
		a.orgScale, a.scale = scale[d], scale[d]
		a.scaleZones(func(b *blueZone, _ int64) int64 {
			delta := fixed.Div(b.ref.fit, a.scale) - b.shoot.org
			size := fixed.PixRound(fixed.Mul(fixed.Abs(delta), a.scale))
			if delta < 0 {
				return -size
			}
			return size
		})
	}
}

func (cjk) prepare(h *hints, target Target, _ bool) {
	h.scale = [dimensions]int64{h.metrics.axis[horizontal].scale, h.metrics.axis[vertical].scale}
	h.adjustStems, h.mono, h.noAdvance = target != Light, target == Mono, true
}

func (cjk) apply(h *hints, _ int, o *outline.Outline) {
	h.load(o, h.metrics.unitsPerEM)
	for d := range dimensions {
		h.findSegments(d)
		h.linkStrokes(d)
		h.findStrokeEdges(d)
		h.findBoxEdges(d)
	}
	for d := range dimensions {
		h.hintStrokes(d)
		h.alignStrokePoints(d)
		h.alignStrongPoints(d)
		h.alignWeakPoints(d)
	}
	h.save(o)
}

// offer links a segment to a different segment if the link is better than the link before.
//
// Parameters:
//   - other: the other segment.
//   - dist: the distance.
//   - length: the length of the overlap.
func (s *segment) offer(other *segment, dist, length int64) {
	if dist*8 < s.score*9 && (dist*8 < s.score*7 || s.length < length) {
		s.score, s.length, s.link = dist, length, other
	}
}

// linkStrokes finds the two sides of each stroke.
func (h *hints) linkStrokes(d dimension) {
	a := &h.axis[d]
	minLength := h.metrics.constant(8)
	maxDistance := fixed.Div(64*3, h.scale[d])
	for i := range a.segments {
		s1 := &a.segments[i]
		if s1.dir != a.major {
			continue
		}
		for j := range a.segments {
			s2 := &a.segments[j]
			dist := s2.pos - s1.pos
			if i == j || !s1.dir.opposite(s2.dir) || dist < 0 {
				continue
			}
			if length := min(s1.maxCoord, s2.maxCoord) - max(s1.minCoord, s2.minCoord); length >= minLength {
				s1.offer(s2, dist, length)
				s2.offer(s1, dist, length)
			}
		}
	}
	for i := range a.segments {
		s := &a.segments[i]
		if s.link != nil && s.link.link == s && s.link.pos > s.pos && s.score < maxDistance {
			a.removeOuterStroke(s)
		}
	}
	for i := range a.segments {
		s := &a.segments[i]
		link := s.link
		if link == nil || link.link == s {
			continue
		}
		s.link = nil
		if link.score < maxDistance || s.score < link.score*4 {
			s.serif = link.link
		}
	}
}

// removeOuterStroke compares a stroke with the strokes that contain it, and keeps only the important stroke.
func (a *axisHints) removeOuterStroke(s1 *segment) {
	link1 := s1.link
	for i := range a.segments {
		s2 := &a.segments[i]
		link2 := s2.link
		if s2.pos > s1.pos || s1 == s2 || link2 == nil || link2.link != s2 || link2.pos < link1.pos ||
			s1.pos == s2.pos && link1.pos == link2.pos || s2.score <= s1.score || s1.score*4 <= s2.score {
			continue
		}
		if s1.length < s2.length*3 {
			s1.link, link1.link = nil, nil
			return
		}
		for j := range a.segments {
			switch s := &a.segments[j]; s.link {
			case nil:
			case s2:
				s.link, s.serif = nil, link1
			case link2:
				s.link, s.serif = nil, s1
			}
		}
	}
}

// findStrokeEdges groups the segments with almost the same position.
func (h *hints) findStrokeEdges(d dimension) {
	a := &h.axis[d]
	a.edges = a.edges[:0]
	scale := h.scale[d]
	threshold := h.metrics.axis[d].edgeDistance
	if fixed.Mul(threshold, scale) > 64/4 {
		threshold = fixed.Div(64/4, scale)
	}
	for i := range a.segments {
		s := &a.segments[i]
		var found *edge
		best := int64(0xFFFF)
		for j := range a.edges {
			e := &a.edges[j]
			dist := fixed.Abs(s.pos - e.fpos)
			if e.dir == s.dir && dist < threshold && dist < best && e.accepts(s, threshold) {
				best, found = dist, e
			}
		}
		if found != nil {
			found.addSegment(s)
		} else {
			a.insertEdge(newEdge(s, scale), false)
		}
	}
	a.linkEdges()
}

// accepts tells if the other sides of the strokes of an edge are near to the other side of a segment.
func (e *edge) accepts(s *segment, threshold int64) bool {
	if s.link == nil {
		return true
	}
	near := true
	e.eachSegment(func(t *segment) {
		if t.link != nil && s.link.distance(t.link) >= threshold {
			near = false
		}
	})
	return near
}

// findBoxEdges finds the zones for the edges.
func (h *hints) findBoxEdges(d dimension) {
	a, m := &h.axis[d], &h.metrics.axis[d]
	limit := h.metrics.maxBlueDistance(m.scale)
	for i := range a.edges {
		e := &a.edges[i]
		best := limit
		for j := range m.blues {
			b := &m.blues[j]
			if !b.active || b.top() == (e.dir == a.major) {
				continue
			}
			w := &b.ref
			if fixed.Abs(e.fpos-b.ref.org) > fixed.Abs(e.fpos-b.shoot.org) {
				w = &b.shoot
			}
			if dist := fixed.Mul(fixed.Abs(e.fpos-w.org), m.scale); dist < best {
				best, e.blue = dist, w
			}
		}
	}
}

// strokeWidth returns the width of a stroke after rounding.
//
// Parameters:
//   - d: the dimension.
//   - w: the distance from the first edge to the second edge. It can be negative.
func (h *hints) strokeWidth(d dimension, w int64) int64 {
	if !h.adjustStems {
		return w
	}
	a := &h.metrics.axis[d]
	dist := fixed.Abs(w)
	switch {
	case h.mono:
		dist = a.monoWidth(d, dist)
	case len(a.widths) > 0 && fixed.Abs(dist-a.widths[0].cur) < 40:
		dist = max(a.widths[0].cur, 48)
	case dist < 54:
		dist += (54 - dist) / 2
	case dist < 3*64:
		delta := dist & 63
		switch {
		case delta >= 10 && delta < 22:
			delta = 10
		case delta >= 42 && delta < 54:
			delta = 54
		}
		dist = fixed.PixFloor(dist) + delta
	}
	if w < 0 {
		return -dist
	}
	return dist
}

// alignLinkedStroke moves the second edge of a stroke relative to the first edge.
func (h *hints) alignLinkedStroke(d dimension, base, stem *edge) {
	stem.pos = base.pos + h.strokeWidth(d, stem.opos-base.opos)
}

// placeStroke finds the positions of the two edges of a stroke.
//
// Parameters:
//   - d: the dimension.
//   - e, stem: the edges.
//   - offset: the movement of the first stroke.
//
// The result is the movement of this stroke.
func (h *hints) placeStroke(d dimension, e, stem *edge, offset int64) int64 {
	const maxLightDelta = 14
	threshold := int64(64)
	if !h.adjustStems {
		gap := int64(15)
		if d == vertical {
			gap = 9
		}
		if !e.has(edgeRound) || !stem.has(edgeRound) {
			gap /= 3
		}
		threshold -= gap
	}
	width := h.strokeWidth(d, stem.opos-e.opos)
	first := (e.opos+stem.opos)/2 + offset - width/2
	delta := strokeDelta(first, width, threshold)
	if !h.adjustStems {
		delta = min(max(delta, -maxLightDelta), maxLightDelta)
	}
	first += delta
	if e.opos < stem.opos {
		e.pos, stem.pos = first, first+width
	} else {
		e.pos, stem.pos = first+width, first
	}
	return delta
}

// strokeDelta returns the smallest movement that puts one side of a stroke on a pixel boundary.
//
// Parameters:
//   - first: the position of the first side.
//   - width: the width.
//   - threshold: the part of a pixel that a stroke must fill.
func strokeDelta(first, width, threshold int64) int64 {
	second := first + width
	down1, down2 := first&63, second&63
	up1, up2 := 64-down1, 64-down2
	if down1 == 0 || down2 == 0 {
		return 0
	}
	if width <= threshold {
		switch {
		case down2 >= width:
			return 0
		case up1 <= down2:
			return up1
		}
		return -down2
	}
	if threshold < 64 && (down1 >= threshold || up1 >= threshold || down2 >= threshold || up2 >= threshold) {
		return 0
	}
	offset := width & 63
	if offset < 32 {
		if up1 <= offset || down2 <= offset {
			return 0
		}
	} else {
		offset = 64 - threshold
	}
	down1, up1 = threshold-up1, up1-offset
	up2, down2 = threshold-down2, down2-offset
	if down1 <= up1 {
		up1 = -down1
	}
	if down2 <= up2 {
		up2 = -down2
	}
	if fixed.Abs(up1) <= fixed.Abs(up2) {
		return up1
	}
	return up2
}

// hintStrokes finds the positions of all edges.
func (h *hints) hintStrokes(d dimension) {
	edges := h.axis[d].edges
	anchored := h.alignBlueEdges(d, h.alignLinkedStroke) != nil
	delta := int64(0)
	skipped := false
	hasLast, last := false, int64(0) // the position of the last stroke
	for i := range edges {
		e := &edges[i]
		if e.has(edgeDone) {
			continue
		}
		stem := e.link
		switch {
		case stem == nil || hasLast && min(e.pos, stem.pos) < last+64:
			skipped = true
			continue
		case stem.blue != nil:
			h.alignLinkedStroke(d, stem, e)
			e.flags |= edgeDone
			continue
		case stem.index < e.index:
			h.alignLinkedStroke(d, stem, e)
			e.flags |= edgeDone
			hasLast, last = true, e.pos
			continue
		case d == horizontal && !anchored:
			delta = h.placeStroke(d, e, stem, 0)
		default:
			h.placeStroke(d, e, stem, delta)
		}
		anchored = true
		e.flags |= edgeDone
		stem.flags |= edgeDone
		hasLast, last = true, stem.pos
	}
	if d == horizontal {
		fitThreeStems(edges, func(e *edge) bool { return e.link != nil && e.link.index == e.index+1 })
	}
	if skipped {
		placeSkippedEdges(edges)
	}
}

// placeSkippedEdges finds the positions of the edges that are not a part of a stroke.
func placeSkippedEdges(edges []edge) {
	for i := range edges {
		if e := &edges[i]; !e.has(edgeDone) && e.serif != nil {
			e.alignSerif(e.serif)
			e.flags |= edgeDone
		}
	}
	for i := range edges {
		e := &edges[i]
		if e.has(edgeDone) {
			continue
		}
		switch before, after := neighbors(edges, i); {
		case before == nil && after == nil:
		case before == nil:
			e.alignSerif(after)
		case after == nil:
			e.alignSerif(before)
		case after.fpos == before.fpos:
			e.pos = before.pos
		default:
			e.pos = before.pos + fixed.MulDiv(e.fpos-before.fpos, after.pos-before.pos, after.fpos-before.fpos)
		}
	}
}

// alignStrokePoints moves the points of all edges.
func (h *hints) alignStrokePoints(d dimension) {
	for i := range h.axis[d].edges {
		e := &h.axis[d].edges[i]
		move := func(p *int64) { *p += e.pos - e.opos }
		if h.mono {
			move = func(p *int64) { *p = e.pos }
		}
		e.eachSegment(func(s *segment) { h.moveSegment(d, s, move) })
	}
}
