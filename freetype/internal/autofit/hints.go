// Copyright (C) 2003-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/autofit/afhints.c of FreeType 2.14.3.

package autofit

import (
	"slices"

	"github.com/avsuite-go/imagelibs/freetype/internal/fixed"
	"github.com/avsuite-go/imagelibs/freetype/internal/outline"
)

// direction is the main direction of a line. The opposite direction has the opposite sign.
type direction int8

const (
	dirNone  direction = 4
	dirRight direction = 1
	dirLeft  direction = -1
	dirUp    direction = 2
	dirDown  direction = -2
)

// opposite tells if two directions are opposite.
func (d direction) opposite(e direction) bool { return d+e == 0 }

// axis returns the direction without its sign.
func (d direction) axis() direction {
	if d < 0 {
		return -d
	}
	return d
}

// dimension selects the horizontal or the vertical direction of the hints.
type dimension int

const (
	horizontal dimension = iota
	vertical
	dimensions
)

// These flags describe a point.
const (
	pointConic = 1 << iota
	pointCubic
	pointTouchX // the x coordinate has its final value
	pointTouchY
	pointWeak   // the point follows its neighbors
	pointIgnore // the point is not a part of a segment

	pointControl = pointConic | pointCubic
)

// touch returns the flag for a coordinate with its final value.
func (d dimension) touch() uint8 {
	if d == horizontal {
		return pointTouchX
	}
	return pointTouchY
}

// point is a point of the outline.
type point struct {
	flags      uint8
	in, out    direction // the directions of the lines before and after the point
	next, prev int       // the neighbors on the contour
	fx, fy     int64     // the position in font units
	ox, oy     int64     // the scaled position
	x, y       int64     // the position with hints
	u, v       int64     // temporary values
}

// position returns the coordinate with hints.
func (p *point) position(d dimension) *int64 {
	if d == horizontal {
		return &p.x
	}
	return &p.y
}

// segment is a line of points with almost the same coordinate.
type segment struct {
	index                      int
	round                      bool // the segment has a round shape
	dir                        direction
	pos, delta                 int64 // the position, and the largest distance from it
	minCoord, maxCoord, height int64 // the extent in the direction of the line
	edge                       *edge
	edgeNext                   *segment // the next segment on the same edge
	link                       *segment // the other side of the stem
	serif                      *segment // the segment that has the serif
	score, length              int64
	first, last                int // the points
}

// distance returns the distance between two segments.
func (s *segment) distance(t *segment) int64 { return fixed.Abs(s.pos - t.pos) }

// These flags describe an edge.
const (
	edgeRound = 1 << iota
	edgeSerif
	edgeDone
	edgeNeutral // the edge is at a neutral zone
	edgeNoBlue  // the edge must not use a zone
)

// edge is a group of segments with the same position.
type edge struct {
	index       int
	fpos        int64 // the position in font units
	opos, pos   int64 // the scaled position, and the position with hints
	flags       uint8
	dir         direction
	scale       int64 // the scale to the next edge
	blue        *width
	link, serif *edge
	first, last *segment
}

// has tells if the edge has a flag.
func (e *edge) has(flag uint8) bool { return e.flags&flag != 0 }

// axisHints has the segments and the edges for one dimension.
type axisHints struct {
	segments []segment
	edges    []edge
	major    direction // the direction of the lower or the left side of a stem
}

// insertEdge adds an edge at its position in the sorted list.
//
// Parameters:
//   - e: the edge.
//   - topToBottom: the largest position is the first.
func (a *axisHints) insertEdge(e edge, topToBottom bool) {
	i := len(a.edges)
	for i > 0 {
		before := a.edges[i-1].fpos
		if topToBottom && before > e.fpos || !topToBottom && before < e.fpos || before == e.fpos && e.dir == a.major {
			break
		}
		i--
	}
	a.edges = slices.Insert(a.edges, i, e)
}

// hints has the outline of a glyph and the data for its hints.
type hints struct {
	points   []point
	contours []int // the first point of each contour
	minY     []int64
	maxY     []int64
	axis     [dimensions]axisHints
	metrics  *styleMetrics
	scale    [dimensions]int64

	noHorizontal bool
	noAdvance    bool // the hints do not change the advance
	adjustStems  bool // round the widths of the stems
	mono         bool // the glyph becomes a picture without gray levels
}

// computeDirection returns the main direction of the vector (dx, dy).
func computeDirection(dx, dy int64) direction {
	var dir direction
	var long, short int64
	switch {
	case dy >= dx && dy >= -dx:
		dir, long, short = dirUp, dy, dx
	case dy >= dx:
		dir, long, short = dirLeft, -dx, dy
	case dy >= -dx:
		dir, long, short = dirRight, dx, dy
	default:
		dir, long, short = dirDown, -dy, dx
	}
	if long <= 14*fixed.Abs(short) {
		return dirNone
	}
	return dir
}

// load reads an outline.
//
// Parameters:
//   - o: the outline in font units.
//   - unitsPerEM: the size of the em square.
func (h *hints) load(o *outline.Outline, unitsPerEM int64) {
	h.contours = h.contours[:0]
	for d := range h.axis {
		h.axis[d].segments, h.axis[d].edges = h.axis[d].segments[:0], h.axis[d].edges[:0]
	}
	h.axis[horizontal].major, h.axis[vertical].major = dirUp, dirLeft
	if o.Orientation() == outline.OrientationPostScript {
		h.axis[horizontal].major, h.axis[vertical].major = dirDown, dirRight
	}
	h.points = slices.Grow(h.points[:0], len(o.Points))[:len(o.Points)]
	for i, v := range o.Points {
		p := point{in: dirNone, out: dirNone, next: i + 1, prev: i - 1, fx: int64(int16(v.X)), fy: int64(int16(v.Y)),
			ox: fixed.Mul(v.X, h.scale[horizontal]), oy: fixed.Mul(v.Y, h.scale[vertical])}
		p.x, p.y = p.ox, p.oy
		switch o.Tags[i] & outline.TagMask {
		case outline.TagConic:
			p.flags = pointConic
		case outline.TagCubic:
			p.flags = pointCubic
		}
		h.points[i] = p
	}
	near := 20 * unitsPerEM / 2048
	first := 0
	for _, last := range o.Contours {
		h.contours = append(h.contours, first)
		h.points[first].prev, h.points[last].next = last, first
		h.findDirections(first, near)
		first = last + 1
	}
	h.findWeakPoints()
}

// vector returns the vector from the point i to the point j in font units.
func (h *hints) vector(i, j int) (dx, dy int64) {
	return h.points[j].fx - h.points[i].fx, h.points[j].fy - h.points[i].fy
}

// connect stores the distance between two points that are important neighbors.
func (h *hints) connect(from, to int) {
	h.points[from].u, h.points[to].v = int64(to-from), int64(from-to)
}

// findDirections calculates the directions of all lines of a contour. It ignores short lines.
//
// Parameters:
//   - first: a point of the contour.
//   - near: the length of a short line.
func (h *hints) findDirections(first int, near int64) {
	// Start at a point after a long line.
	start := first
	for prev := h.points[first].prev; prev != first; prev = h.points[prev].prev {
		if dx, dy := h.vector(prev, start); fixed.Abs(dx)+fixed.Abs(dy) >= 2*near-1 {
			break
		}
		start = prev
	}

	current := start
	h.connect(start, start)
	var outX, outY int64
	for next := start; ; {
		p := next
		next = h.points[p].next
		dx, dy := h.vector(p, next)
		outX, outY = outX+dx, outY+dy
		if fixed.Abs(outX)+fixed.Abs(outY) < near {
			h.points[next].flags |= pointWeak
		} else {
			h.connect(current, next)
			dir := computeDirection(outX, outY)
			h.points[current].out = dir
			for current = h.points[current].next; current != next; current = h.points[current].next {
				h.points[current].in, h.points[current].out = dir, dir
			}
			h.points[next].in = dir
			h.connect(current, start)
			outX, outY = 0, 0
		}
		if next == start {
			return
		}
	}
}

// findWeakPoints marks the points that follow their neighbors.
func (h *hints) findWeakPoints() {
	for i := range h.points {
		p := &h.points[i]
		if p.flags&pointWeak != 0 || p.in != dirNone || p.out != dirNone {
			continue
		}
		next, prev := i+int(p.u), i+int(p.v)
		inX, inY := h.vector(prev, i)
		outX, outY := h.vector(i, next)
		if inX^outX >= 0 && inY^outY >= 0 {
			p.flags |= pointWeak
			h.connect(prev, next)
		}
	}
	for i := range h.points {
		p := &h.points[i]
		if p.flags&pointWeak != 0 {
			continue
		}
		weak := p.flags&pointControl != 0
		switch {
		case weak:
		case p.in != p.out:
			weak = p.in.opposite(p.out)
		case p.out != dirNone:
			weak = true
		default:
			next, prev := i+int(p.u), i+int(p.v)
			inX, inY := h.vector(prev, i)
			outX, outY := h.vector(i, next)
			if weak = fixed.CornerIsFlat(inX, inY, outX, outY); weak {
				h.connect(prev, next)
			}
		}
		if weak {
			p.flags |= pointWeak
		}
	}
}

// save writes the points with hints to an outline.
func (h *hints) save(o *outline.Outline) {
	for i := range h.points {
		o.Points[i] = fixed.Vector{X: h.points[i].x, Y: h.points[i].y}
	}
}

// alignEdgePoints moves the points of all segments to the positions of their edges.
func (h *hints) alignEdgePoints(d dimension) {
	for i := range h.axis[d].segments {
		s := &h.axis[d].segments[i]
		if s.edge != nil {
			h.moveSegment(d, s, func(p *int64) { *p = s.edge.pos })
		}
	}
}

// moveSegment changes the position of all points of a segment.
//
// Parameters:
//   - d: the dimension.
//   - s: the segment.
//   - move: changes one coordinate.
func (h *hints) moveSegment(d dimension, s *segment, move func(*int64)) {
	for i := s.first; ; i = h.points[i].next {
		p := &h.points[i]
		move(p.position(d))
		p.flags |= d.touch()
		if i == s.last {
			return
		}
	}
}

// alignStrongPoints moves the important points that are not on an edge.
func (h *hints) alignStrongPoints(d dimension) {
	edges := h.axis[d].edges
	if len(edges) == 0 {
		return
	}
	for i := range h.points {
		p := &h.points[i]
		if p.flags&(d.touch()|pointWeak) != 0 {
			continue
		}
		u, scaled := p.fx, p.ox
		if d == vertical {
			u, scaled = p.fy, p.oy
		}
		*p.position(d) = interpolateEdges(edges, u, scaled)
		p.flags |= d.touch()
	}
}

// interpolateEdges returns the position of a point relative to the edges around it.
//
// Parameters:
//   - edges: the edges.
//   - u: the position of the point in font units.
//   - scaled: the scaled position.
func interpolateEdges(edges []edge, u, scaled int64) int64 {
	if e := &edges[0]; e.fpos >= u {
		return e.pos - (e.opos - scaled)
	}
	if e := &edges[len(edges)-1]; e.fpos <= u {
		return e.pos + (scaled - e.opos)
	}
	low, high := 0, len(edges)
	if high <= 8 {
		for edges[low].fpos < u {
			low++
		}
		if edges[low].fpos == u {
			return edges[low].pos
		}
	} else {
		for low < high {
			mid := (low + high) / 2
			switch e := &edges[mid]; {
			case u < e.fpos:
				high = mid
			case u > e.fpos:
				low = mid + 1
			default:
				return e.pos
			}
		}
	}
	before, after := &edges[low-1], &edges[low]
	if before.scale == 0 {
		before.scale = fixed.Div(after.pos-before.pos, after.fpos-before.fpos)
	}
	return before.pos + fixed.Mul(u-before.fpos, before.scale)
}

// alignWeakPoints moves the points that follow their neighbors.
func (h *hints) alignWeakPoints(d dimension) {
	for i := range h.points {
		p := &h.points[i]
		if d == horizontal {
			p.u, p.v = p.x, p.ox
		} else {
			p.u, p.v = p.y, p.oy
		}
	}
	for _, first := range h.contours {
		h.alignContour(d, first, h.points[first].prev)
	}
	for i := range h.points {
		*h.points[i].position(d) = h.points[i].u
	}
}

// alignContour moves the points of a contour that have no final position.
//
// Parameters:
//   - d: the dimension.
//   - first, last: the first and the last point of the contour.
func (h *hints) alignContour(d dimension, first, last int) {
	i := first
	for i <= last && h.points[i].flags&d.touch() == 0 {
		i++
	}
	if i > last {
		return
	}
	firstTouched, touched := i, i
	for i++; i <= last; i++ {
		if h.points[i].flags&d.touch() != 0 {
			h.interpolate(touched+1, i-1, touched, i)
			touched = i
		}
	}
	if touched == firstTouched {
		delta := h.points[touched].u - h.points[touched].v
		if delta != 0 {
			for i := first; i <= last; i++ {
				if i != touched {
					h.points[i].u = h.points[i].v + delta
				}
			}
		}
		return
	}
	h.interpolate(touched+1, last, touched, firstTouched)
	h.interpolate(first, firstTouched-1, touched, firstTouched)
}

// interpolate moves the points from first to last with the movements of two other points.
func (h *hints) interpolate(first, last, ref1, ref2 int) {
	if first > last {
		return
	}
	a, b := &h.points[ref1], &h.points[ref2]
	if a.v > b.v {
		a, b = b, a
	}
	v1, v2, u1, u2 := a.v, b.v, a.u, b.u
	flat := u1 == u2 || v1 == v2
	scale := int64(0)
	if !flat {
		scale = fixed.Div(u2-u1, v2-v1)
	}
	for i := first; i <= last; i++ {
		p := &h.points[i]
		switch {
		case p.v <= v1:
			p.u = p.v + u1 - v1
		case p.v >= v2:
			p.u = p.v + u2 - v2
		case flat:
			p.u = u1
		default:
			p.u = u1 + fixed.Mul(p.v-v1, scale)
		}
	}
}
