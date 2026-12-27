// Copyright (C) 2003-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/autofit/aflatin.c of FreeType 2.14.3.

package autofit

import "github.com/avsuite-go/imagelibs/freetype/internal/fixed"

// noScore is the score of a segment without a link.
const noScore = 32000

// extent has the extreme coordinates of the points of a segment. The position is the coordinate across the line, and
// the coord is the coordinate along the line.
type extent struct {
	minPos, maxPos     int64
	minCoord, maxCoord int64
	minFlags, maxFlags uint8 // the flags of the points at the ends
	minOn, maxOn       int64 // the coordinates of the points that are on the curve
}

// newExtent returns an extent without points.
func newExtent() extent {
	const limit = 32000
	return extent{limit, -limit, limit, -limit, 0, 0, limit, -limit}
}

// add makes the extent larger so that it contains a point.
func (e *extent) add(p *point) {
	e.minPos, e.maxPos = min(e.minPos, p.u), max(e.maxPos, p.u)
	if p.v < e.minCoord {
		e.minCoord, e.minFlags = p.v, p.flags
	}
	if p.v > e.maxCoord {
		e.maxCoord, e.maxFlags = p.v, p.flags
	}
	if p.flags&pointControl == 0 {
		e.minOn, e.maxOn = min(e.minOn, p.v), max(e.maxOn, p.v)
	}
}

// addPositions makes the extent larger so that it contains the positions of the other extent.
func (e *extent) addPositions(o *extent) {
	e.minPos, e.maxPos = min(e.minPos, o.minPos), max(e.maxPos, o.maxPos)
}

// join makes the extent larger so that it contains the other extent.
func (e *extent) join(o *extent) {
	e.addPositions(o)
	if o.minCoord < e.minCoord {
		e.minCoord, e.minFlags = o.minCoord, o.minFlags
	}
	if o.maxCoord > e.maxCoord {
		e.maxCoord, e.maxFlags = o.maxCoord, o.maxFlags
	}
	e.minOn, e.maxOn = min(e.minOn, o.minOn), max(e.maxOn, o.maxOn)
}

// setPosition sets the last point and the position of a segment.
func (s *segment) setPosition(last int, e *extent) {
	s.last = last
	s.pos = int64(int16((e.minPos + e.maxPos) >> 1))
	s.delta = int64(int16((e.maxPos - e.minPos) >> 1))
}

// set sets all measurements of a segment.
//
// Parameters:
//   - last: the last point.
//   - e: the extent of the points.
//   - flat: the minimum length of a flat shape.
func (s *segment) set(last int, e *extent, flat int64) {
	s.setPosition(last, e)
	s.round = (e.minFlags|e.maxFlags)&pointControl != 0 && e.maxOn-e.minOn < flat
	s.minCoord, s.maxCoord = int64(int16(e.minCoord)), int64(int16(e.maxCoord))
	s.height = int64(int16(s.maxCoord - s.minCoord))
}

// findSegments finds the lines that are parallel to an axis.
func (h *hints) findSegments(d dimension) {
	a := &h.axis[d]
	a.segments = a.segments[:0]
	for i := range h.points {
		p := &h.points[i]
		if d == horizontal {
			p.u, p.v = p.fx, p.fy
		} else {
			p.u, p.v = p.fy, p.fx
		}
	}
	for _, first := range h.contours {
		if !h.findContourSegments(a, first) {
			a.segments = a.segments[:0]
			break
		}
	}
	for i := range a.segments {
		h.adjustHeight(&a.segments[i])
		a.segments[i].index = i
	}
}

// findContourSegments finds the segments of a contour. The result is false if the outline has too many segments.
//
// Parameters:
//   - a: receives the segments.
//   - i: the first point of the contour.
func (h *hints) findContourSegments(a *axisHints, i int) bool {
	const maxSegments = 1000
	major := a.major.axis()
	flat := h.metrics.unitsPerEM / 14
	pts := h.points
	if pts[i].flags&pointIgnore == 0 && pts[pts[i].prev].out.axis() == major && pts[i].out.axis() == major {
		// The contour starts inside a segment. Go to the start of the segment.
		first := i
		for {
			i = pts[i].prev
			if pts[i].out.axis() != major {
				i = pts[i].next
				break
			}
			if i == first {
				break
			}
		}
	}

	last := i
	current, previous := newExtent(), newExtent()
	hasPrevious, onEdge, passed := false, false, false
	dir := major
	for ; ; i = pts[i].next {
		p := &pts[i]
		if onEdge {
			current.add(p)
			if p.flags&pointIgnore != 0 || p.out != dir || i == last {
				n := len(a.segments)
				s := &a.segments[n-1]
				if p.flags&pointIgnore != 0 || !hasPrevious || s.first != a.segments[n-2].last {
					s.set(i, &current, flat)
					hasPrevious, previous = true, current
				} else {
					// The segment starts at the end of the segment before. Keep only one of them.
					prev := &a.segments[n-2]
					switch {
					case pts[prev.last].in == p.in:
						current.join(&previous)
						prev.set(i, &current, flat)
					case fixed.Abs(previous.maxCoord-previous.minCoord) > fixed.Abs(current.maxCoord-current.minCoord):
						previous.addPositions(&current)
						prev.setPosition(i, &previous)
					default:
						current.addPositions(&previous)
						s.set(i, &current, flat)
						*prev = *s
						previous = current
					}
					a.segments = a.segments[:n-1]
				}
				onEdge = false
			}
		}
		if i == last {
			if passed {
				return true
			}
			passed = true
		}
		single := i == p.prev
		if p.flags&pointIgnore != 0 || onEdge || p.out.axis() != major && !single {
			continue
		}
		if len(a.segments) > maxSegments {
			return false
		}
		dir = p.out
		s := segment{dir: dir, first: i, last: i, score: noScore}
		current = newExtent()
		current.add(p)
		// The flags are correct also for a point that is outside the limits of the extent.
		current.minPos, current.maxPos, current.minCoord, current.maxCoord = p.u, p.u, p.v, p.v
		current.minFlags, current.maxFlags = p.flags, p.flags
		if p.flags&pointControl == 0 {
			current.minOn, current.maxOn = p.v, p.v
		}
		if single {
			s.pos, s.round = int64(int16(p.u)), p.flags&pointControl != 0
			s.minCoord, s.maxCoord = int64(int16(p.v)), int64(int16(p.v))
		}
		onEdge = !single
		a.segments = append(a.segments, s)
	}
}

// adjustHeight makes a segment longer if its neighbors continue in the same direction.
func (h *hints) adjustHeight(s *segment) {
	first, last := &h.points[s.first], &h.points[s.last]
	before, after := h.points[first.prev].v, h.points[last.next].v
	sign := int64(1)
	if first.v >= last.v {
		sign = -1
	}
	for _, d := range [...]int64{sign * (first.v - before), sign * (after - last.v)} {
		if d > 0 {
			s.height = int64(int16(s.height + d>>1))
		}
	}
}

// linkSegments finds the two sides of each stem.
//
// Parameters:
//   - d: the dimension.
//   - maxWidth: the largest typical width, or 0.
func (h *hints) linkSegments(d dimension, maxWidth int64) {
	const distanceScore = 3000
	a := &h.axis[d]
	minLength := max(h.metrics.constant(8), 1)
	lengthScore := h.metrics.constant(6000)
	for i := range a.segments {
		s1 := &a.segments[i]
		if s1.dir != a.major {
			continue
		}
		for j := range a.segments {
			s2 := &a.segments[j]
			if !s1.dir.opposite(s2.dir) || s2.pos <= s1.pos {
				continue
			}
			length := min(s1.maxCoord, s2.maxCoord) - max(s1.minCoord, s2.minCoord)
			if length < minLength {
				continue
			}
			demerit := s2.pos - s1.pos
			if maxWidth != 0 {
				// Distances above the largest width are less probable.
				switch delta := demerit<<10/maxWidth - 1<<10; {
				case delta > 10000:
					demerit = noScore
				case delta > 0:
					demerit = delta * delta / distanceScore
				default:
					demerit = 0
				}
			}
			score := demerit + lengthScore/length
			if score < s1.score {
				s1.score, s1.link = score, s2
			}
			if score < s2.score {
				s2.score, s2.link = score, s1
			}
		}
	}
	for i := range a.segments {
		if s := &a.segments[i]; s.link != nil && s.link.link != s {
			s.serif = s.link.link
			s.link = nil
		}
	}
}

// addSegment adds a segment to an edge.
func (e *edge) addSegment(s *segment) {
	s.edgeNext = e.first
	e.last.edgeNext = s
	e.last = s
}

// newEdge makes an edge from one segment.
//
// Parameters:
//   - s: the segment.
//   - scale: the scale.
func newEdge(s *segment, scale int64) edge {
	position := fixed.Mul(s.pos, scale)
	s.edgeNext = s
	return edge{first: s, last: s, dir: s.dir, fpos: s.pos, opos: position, pos: position}
}

// eachSegment calls f for all segments of an edge.
func (e *edge) eachSegment(f func(s *segment)) {
	for s := e.first; ; s = s.edgeNext {
		f(s)
		if s.edgeNext == e.first {
			return
		}
	}
}

// findEdges groups the segments with almost the same position.
func (h *hints) findEdges(d dimension) {
	a := &h.axis[d]
	a.edges = a.edges[:0]
	scale := h.scale[d]
	minHeight, topToBottom := int64(0), false
	if d == horizontal {
		// Ignore very short horizontal segments.
		minHeight = fixed.Div(64, h.scale[vertical])
	} else {
		topToBottom = h.metrics.script().topToBottom
	}
	maxDelta := fixed.Div(32, scale)
	threshold := fixed.Div(min(fixed.Mul(h.metrics.axis[d].edgeDistance, scale), 64/4), scale)
	find := func(s *segment, sameDirection bool) *edge {
		for i := range a.edges {
			if e := &a.edges[i]; fixed.Abs(s.pos-e.fpos) < threshold && (!sameDirection || e.dir == s.dir) {
				return e
			}
		}
		return nil
	}
	for i := range a.segments {
		s := &a.segments[i]
		if s.height < minHeight || s.delta > maxDelta || s.dir == dirNone || s.serif != nil && 2*s.height < 3*minHeight {
			continue
		}
		if e := find(s, true); e != nil {
			e.addSegment(s)
		} else {
			a.insertEdge(newEdge(s, scale), topToBottom)
		}
	}
	for i := range a.segments {
		if s := &a.segments[i]; s.dir == dirNone {
			if e := find(s, false); e != nil {
				e.addSegment(s)
			}
		}
	}
	a.linkEdges()
}

// linkEdges finds the other side and the serif of each edge from the links of its segments.
func (a *axisHints) linkEdges() {
	for i := range a.edges {
		e := &a.edges[i]
		e.index = i
		e.eachSegment(func(s *segment) { s.edge = e })
	}
	for i := range a.edges {
		e := &a.edges[i]
		round, straight := 0, 0
		e.eachSegment(func(s *segment) {
			if s.round {
				round++
			} else {
				straight++
			}
			isSerif := s.serif != nil && s.serif.edge != nil && s.serif.edge != e
			if !isSerif && (s.link == nil || s.link.edge == nil) {
				return
			}
			target, other := &e.link, s.link
			if isSerif {
				target, other = &e.serif, s.serif
			}
			if *target == nil || s.distance(other) < fixed.Abs(e.fpos-(*target).fpos) {
				*target = other.edge
			}
			if isSerif {
				e.serif.flags |= edgeSerif
			}
		})
		e.flags = 0
		if round > 0 && round >= straight {
			e.flags = edgeRound
		}
		if e.serif != nil && e.link != nil {
			e.serif = nil
		}
	}
}
