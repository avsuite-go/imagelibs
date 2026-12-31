// Copyright (C) 2002-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/base/ftstroke.c of FreeType 2.14.3.

// Package stroke makes the outline of a line that follows the contours of a glyph. The line has round corners.
package stroke

import (
	"slices"

	"github.com/avsuite-go/imagelibs/freetype/internal/fixed"
	"github.com/avsuite-go/imagelibs/freetype/internal/outline"
)

// small tells if the distance from a to b is almost 0.
func small(a, b fixed.Vector) bool {
	const epsilon = 2
	return fixed.Abs(a.X-b.X) < epsilon && fixed.Abs(a.Y-b.Y) < epsilon
}

// border is one of the two edges of the line.
type border struct {
	outline.Outline
	start   int  // the first point of the contour
	movable bool // the last point is the end of a line, thus a corner can move it
}

// add adds points to the contour.
//
// Parameters:
//   - tag: the tag of the points before the last one. The last point is on the curve.
//   - points: the points.
func (b *border) add(tag byte, points ...fixed.Vector) {
	b.Points = append(b.Points, points...)
	for range len(points) - 1 {
		b.Tags = append(b.Tags, tag)
	}
	b.Tags = append(b.Tags, outline.TagOn)
	b.movable = false
}

// lineTo adds a line.
//
// Parameters:
//   - to: the end of the line.
//   - movable: a corner can move the end.
func (b *border) lineTo(to fixed.Vector, movable bool) {
	last := len(b.Points) - 1
	switch {
	case b.movable:
		b.Points[last] = to
	case last >= b.start && small(b.Points[last], to):
		return
	default:
		b.add(outline.TagOn, to)
	}
	b.movable = movable
}

// moveTo starts a contour.
func (b *border) moveTo(to fixed.Vector) {
	b.start, b.movable = len(b.Points), false
	b.lineTo(to, false)
}

// arcTo adds a part of a circle.
//
// Parameters:
//   - center, radius: the circle.
//   - start: the angle of the first point.
//   - total: the angle of the part.
func (b *border) arcTo(center fixed.Vector, radius, start, total int64) {
	arcs := int64(1)
	for fixed.Abs(total) > fixed.AnglePi2*arcs {
		arcs++
	}
	coefficient := fixed.Tan(total / (4 * arcs))
	coefficient += coefficient / 3

	// Each arc has not more than 90 degrees. The control points are on its tangents.
	p := fixed.Polar(radius, start)
	control := fixed.Vector{X: fixed.Mul(-p.Y, coefficient), Y: fixed.Mul(p.X, coefficient)}.Add(p.Add(center))
	for i := int64(1); i <= arcs; i++ {
		p = fixed.Polar(radius, start+i*total/arcs)
		end := p.Add(center)
		control2 := fixed.Vector{X: fixed.Mul(p.Y, coefficient), Y: fixed.Mul(-p.X, coefficient)}.Add(end)
		b.add(outline.TagCubic, control, control2, end)
		control = end.Sub(control2).Add(end)
	}
}

// close ends the contour.
//
// Parameters:
//   - reverse: change the direction of the contour.
func (b *border) close(reverse bool) {
	b.movable = false
	last := len(b.Points) - 1
	if last <= b.start {
		b.Points, b.Tags = b.Points[:b.start], b.Tags[:b.start]
		return
	}
	// The last point has the correct position of the first point.
	b.Points[b.start], b.Tags[b.start] = b.Points[last], b.Tags[last]
	b.Points, b.Tags = b.Points[:last], b.Tags[:last]
	if reverse {
		slices.Reverse(b.Points[b.start+1:])
		slices.Reverse(b.Tags[b.start+1:])
	}
	b.Contours = append(b.Contours, last-1)
}

// stroker makes the two borders. It implements outline.Sink and outline.Closer.
type stroker struct {
	radius      int64
	borders     [2]border
	center      fixed.Vector // the current position
	angleIn     int64        // the direction at the end of the previous segment
	lineLength  int64        // the length of the previous segment, or 0 for a curve
	start       fixed.Vector // the first point of the contour
	startAngle  int64
	startLength int64
	empty       bool // the contour has no segments
}

// rotation returns the angle from the direction of the contour to a border.
func rotation(side int) int64 { return fixed.AnglePi2 - int64(side)*fixed.AnglePi }

// begin adds a corner before a segment, or starts the borders.
//
// Parameters:
//   - angle: the direction of the segment.
//   - length: the length of the segment, or 0 for a curve.
func (s *stroker) begin(angle, length int64) {
	if s.empty {
		delta := fixed.Polar(s.radius, angle+fixed.AnglePi2)
		s.borders[0].moveTo(s.center.Add(delta))
		s.borders[1].moveTo(s.center.Sub(delta))
		s.startAngle, s.startLength, s.empty = angle, length, false
		return
	}
	turn := fixed.AngleDifference(s.angleIn, angle)
	if turn == 0 {
		return
	}
	inside := 0
	if turn < 0 {
		inside = 1
	}
	s.inside(inside, angle, length)
	outside := 1 - inside
	if turn == fixed.AnglePi {
		turn = -rotation(outside) * 2
	}
	s.borders[outside].arcTo(s.center, s.radius, s.angleIn+rotation(outside), turn)
}

// inside adds a corner to the shorter border.
//
// Parameters:
//   - side: the number of the border.
//   - angle, length: the same as for begin.
func (s *stroker) inside(side int, angle, length int64) {
	b := &s.borders[side]
	theta := fixed.AngleDifference(s.angleIn, angle) / 2
	const limit = 0x59C000 // almost 90 degrees
	if b.movable && length != 0 && fixed.Abs(theta) <= limit {
		// The two lines of the border have an intersection if they are sufficiently long.
		sigma := fixed.Unit(theta)
		necessary := fixed.Abs(fixed.MulDiv(s.radius, sigma.Y, sigma.X))
		if necessary != 0 && s.lineLength >= necessary && length >= necessary {
			distance := fixed.Div(s.radius, sigma.X)
			b.lineTo(s.center.Add(fixed.Polar(distance, s.angleIn+theta+rotation(side))), false)
			return
		}
	}
	b.movable = false
	b.lineTo(s.center.Add(fixed.Polar(s.radius, angle+rotation(side))), false)
}

// MoveTo implements the interface outline.Sink.
func (s *stroker) MoveTo(to fixed.Vector) {
	s.empty, s.center, s.start, s.angleIn = true, to, to, 0
}

// LineTo implements the interface outline.Sink.
func (s *stroker) LineTo(to fixed.Vector) {
	d := to.Sub(s.center)
	if d == (fixed.Vector{}) {
		return
	}
	length, angle := d.Length(), d.Atan2()
	s.begin(angle, length)
	delta := fixed.Polar(s.radius, angle+fixed.AnglePi2)
	s.borders[0].lineTo(to.Add(delta), true)
	s.borders[1].lineTo(to.Sub(delta), true)
	s.angleIn, s.center, s.lineLength = angle, to, length
}

// curve is a type of curve. The points of a curve are in the opposite sequence: the first one is its end.
type curve struct {
	degree     int
	depth      int   // the maximum number of divisions
	threshold  int64 // the largest angle of a curve that needs no division
	tag        byte  // the tag of the control points
	directions func(p []fixed.Vector, angles []int64)
	split      func(p []fixed.Vector)
}

// These are the two types of curves.
var (
	conic = curve{degree: 2, depth: 15, threshold: fixed.AnglePi / 6, tag: outline.TagConic,
		directions: conicDirections, split: splitConic}
	cubic = curve{degree: 3, depth: 11, threshold: fixed.AnglePi / 8, tag: outline.TagCubic,
		directions: cubicDirections, split: splitCubic}
)

// conicDirections finds the directions of the two lines between the control points. A line without a length has the
// direction of the other line. If the two have no length, the function does not change the angles.
func conicDirections(p []fixed.Vector, angles []int64) {
	first, second := !small(p[1], p[2]), !small(p[0], p[1])
	if first {
		angles[0] = p[1].Sub(p[2]).Atan2()
	}
	if second {
		angles[1] = p[0].Sub(p[1]).Atan2()
	}
	switch {
	case first && !second:
		angles[1] = angles[0]
	case second && !first:
		angles[0] = angles[1]
	}
}

// cubicDirections finds the directions of the three lines between the control points. A line without a length has the
// direction of a different line. If no line has a length, the function does not change the angles.
func cubicDirections(p []fixed.Vector, angles []int64) {
	var known [3]bool
	for i := range known {
		if from, to := p[3-i], p[2-i]; !small(to, from) {
			known[i], angles[i] = true, to.Sub(from).Atan2()
		}
	}
	switch known {
	case [3]bool{true, false, false}:
		angles[1], angles[2] = angles[0], angles[0]
	case [3]bool{false, true, false}:
		angles[0], angles[2] = angles[1], angles[1]
	case [3]bool{false, false, true}:
		angles[0], angles[1] = angles[2], angles[2]
	case [3]bool{false, true, true}:
		angles[0] = angles[1]
	case [3]bool{true, true, false}:
		angles[2] = angles[1]
	case [3]bool{true, false, true}:
		angles[1] = meanAngle(angles[0], angles[2])
	}
}

// meanAngle returns the angle in the middle between a and b.
func meanAngle(a, b int64) int64 { return a + fixed.AngleDifference(a, b)/2 }

// shift divides the coordinates of a vector by a power of 2.
func shift(v fixed.Vector, n int) fixed.Vector { return fixed.Vector{X: v.X >> n, Y: v.Y >> n} }

// splitConic divides a curve of the second degree. The slice has space for the points of the two parts.
func splitConic(p []fixed.Vector) {
	a, b := p[0].Add(p[1]), p[1].Add(p[2])
	p[4], p[3], p[2], p[1] = p[2], shift(b, 1), shift(a.Add(b), 2), shift(a, 1)
}

// splitCubic divides a curve of the third degree. The slice has space for the points of the two parts.
func splitCubic(p []fixed.Vector) {
	a, b, c := p[0].Add(p[1]), p[1].Add(p[2]), p[2].Add(p[3])
	ab, bc := a.Add(b), b.Add(c)
	p[6], p[5], p[4], p[3], p[2], p[1] = p[3], shift(c, 1), shift(bc, 2), shift(ab.Add(bc), 3), shift(ab, 2), shift(a, 1)
}

// curveTo adds a curve. It divides the curve into parts with small angles.
//
// Parameters:
//   - c: the type of the curve.
//   - points: the points after the current position.
func (s *stroker) curveTo(c *curve, points ...fixed.Vector) {
	var stack [40]fixed.Vector
	flat := small(points[0], s.center)
	for i, p := range points {
		stack[c.degree-1-i] = p
		flat = flat && (i == 0 || small(p, points[i-1]))
	}
	to := points[c.degree-1]
	stack[c.degree] = s.center
	s.center = to
	if flat {
		return
	}
	s.center = stack[c.degree]
	first := true
	for level := 0; level >= 0; {
		arc := stack[level*c.degree:]
		var space [3]int64
		angles := space[:c.degree]
		for i := range angles {
			angles[i] = s.angleIn
		}
		if level < c.depth {
			c.directions(arc, angles)
			if !c.isSmall(angles) {
				if s.empty {
					s.angleIn = angles[0]
				}
				c.split(arc)
				level++
				continue
			}
		}
		if first {
			first = false
			s.begin(angles[0], 0)
		} else if fixed.Abs(fixed.AngleDifference(s.angleIn, angles[0])) > c.threshold/4 {
			s.center = arc[c.degree]
			s.begin(angles[0], 0)
		}
		s.addArc(c, arc, angles)
		s.angleIn = angles[c.degree-1]
		level--
	}
	s.center, s.lineLength = to, 0
}

// isSmall tells if a curve with these directions needs no division.
func (c *curve) isSmall(angles []int64) bool {
	for i := 1; i < len(angles); i++ {
		if fixed.Abs(fixed.AngleDifference(angles[i-1], angles[i])) >= c.threshold {
			return false
		}
	}
	return true
}

// addArc adds a curve with a small angle to the two borders.
//
// Parameters:
//   - c: the type of the curve.
//   - arc: the points of the curve.
//   - angles: the directions of the lines between the points.
func (s *stroker) addArc(c *curve, arc []fixed.Vector, angles []int64) {
	for side := range s.borders {
		var space [3]fixed.Vector
		points := space[:0]
		for i := 1; i < c.degree; i++ {
			theta := fixed.AngleDifference(angles[i-1], angles[i]) / 2
			length := fixed.Div(s.radius, fixed.Unit(theta).X)
			points = append(points, arc[c.degree-i].Add(fixed.Polar(length, angles[i-1]+theta+rotation(side))))
		}
		points = append(points, arc[0].Add(fixed.Polar(s.radius, angles[c.degree-1]+rotation(side))))
		s.borders[side].add(c.tag, points...)
	}
}

// ConicTo implements the interface outline.Sink.
func (s *stroker) ConicTo(control, to fixed.Vector) { s.curveTo(&conic, control, to) }

// CubicTo implements the interface outline.Sink.
func (s *stroker) CubicTo(control1, control2, to fixed.Vector) {
	s.curveTo(&cubic, control1, control2, to)
}

// Close implements the interface outline.Closer.
func (s *stroker) Close() {
	if s.empty {
		return
	}
	if !small(s.center, s.start) {
		s.LineTo(s.start)
	}
	s.begin(s.startAngle, s.startLength)
	s.borders[0].close(false)
	s.borders[1].close(true)
}

// Border returns one edge of a line that follows the contours of an outline.
//
// Parameters:
//   - o: the outline.
//   - radius: half of the width of the line.
//   - inside: return the edge in the black area, and not the edge outside this area.
func Border(o *outline.Outline, radius int64, inside bool) (outline.Outline, error) {
	side := 1
	if (o.Orientation() == outline.OrientationTrueType) != inside {
		side = 0
	}
	s := &stroker{radius: radius}
	if err := o.Decompose(s); err != nil {
		return outline.Outline{}, err
	}
	return s.borders[side].Outline, nil
}
