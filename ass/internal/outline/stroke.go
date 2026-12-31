// Ported from libass 0.17.5: ass_outline.c.
// Copyright (C) 2014-2016 Vabishchevich Nikolay <vabnick@gmail.com>

package outline

import "math"

// The edge of an outline consists of two outlines, one on each side of the original
// line. Each line or curve gives independent parts of the result:
//
//   - A line moves by the width of the edge.
//   - The points of a curve move by the width of the edge. If the error of the new
//     curve is too large, the algorithm divides the original curve into two parts.
//   - An arc connects two segments on the outer side of a corner.
//   - A curve with a radius smaller than the width of the edge gives lines on its
//     inner side.
//
// The calculation of directions and lengths uses the normal space. In this space,
// the width of the edge is 1 in all directions.

// direction is a vector in the normal space.
type direction struct{ x, y float64 }

// dot returns the dot product.
func (a direction) dot(b direction) float64 { return float64(a.x*b.x) + float64(a.y*b.y) }

// cross returns the cross product.
func (a direction) cross(b direction) float64 { return float64(a.x*b.y) - float64(a.y*b.x) }

// length returns the length.
func (a direction) length() float64 { return math.Sqrt(float64(a.x*a.x) + float64(a.y*a.y)) }

// scale returns the vector multiplied by a factor.
func (a direction) scale(f float64) direction { return direction{float64(a.x * f), float64(a.y * f)} }

// add returns the sum of two vectors.
func (a direction) add(b direction) direction { return direction{a.x + b.x, a.y + b.y} }

// half returns the vector with half of its length.
func (a direction) half() direction { return direction{float64(a.x / 2), float64(a.y / 2)} }

// normal is a direction with the length 1. It is perpendicular to a line.
type normal struct {
	v      direction
	length float64 // The length of the line in the normal space.
}

// newNormal converts a direction of any length.
func newNormal(d direction) normal {
	length := d.length()
	return normal{d.scale(1 / length), length}
}

// halfLength returns the normal of a line with half of the length.
func (n normal) halfLength() normal { return normal{n.v, n.length / 2} }

// sides selects the two outlines of the result.
type sides uint8

const (
	left  sides = 1
	right sides = 2
	both        = left | right
)

// inner returns the side that is on the inner side of a corner.
//
// Parameters:
//   - cross: the cross product of the normals before and after the corner.
func inner(cross float64) sides {
	if cross < 0 {
		return left
	}
	return right
}

// stroker makes the two outlines.
type stroker struct {
	result           [2]*Outline
	contourFirst     [2]int // The index of the first point of the contour.
	failed           bool   // A coordinate is too large.
	borderX, borderY float64
	scaleX, scaleY   float64 // The inverse of the width of the edge.
	tolerance        int32   // The permitted error.

	contourStart          bool  // The contour has no points.
	firstSkip, lastSkip   sides // The sides that do not have the first and the last point.
	firstNormal           direction
	lastNormal            direction
	firstPoint, lastPoint Vector

	mergeCos       float64 // The cosine of the largest angle that does not need an arc.
	splitCos       float64 // The cosine of the largest angle of an arc that is one curve.
	minLength      float64 // The smallest length of a line in the normal space.
	quadraticError float64 // The limit for the error of the radius of a quadratic curve.
	cubicError     float64 // The limit for the error of the radius of a cubic curve.
	angleError     float64 // The tangent of the largest error of the angle.
}

// Stroke returns the two outlines that are the edge of the outline. It returns false
// if the result is too large.
//
// Parameters:
//   - borderX, borderY: the width of the edge in the two directions. One of them must
//     not be smaller than tolerance.
//   - tolerance: the permitted error.
func (o *Outline) Stroke(borderX, borderY, tolerance int32) (result [2]*Outline, ok bool) {
	for i := range result {
		result[i] = &Outline{
			Points: make([]Vector, 0, 2*len(o.Points)), Segments: make([]Segment, 0, 2*len(o.Segments)),
		}
	}
	relative := float64(tolerance) / float64(max(borderX, borderY))
	e := math.Sqrt(2 * relative)
	s := &stroker{
		result: result, borderX: float64(borderX), borderY: float64(borderY),
		scaleX: 1 / float64(max(tolerance, borderX)), scaleY: 1 / float64(max(tolerance, borderY)),
		tolerance: tolerance, contourStart: true,
		mergeCos:       1 - relative,
		splitCos:       1 + float64(8*relative) - float64(4*(1+relative)*e),
		minLength:      relative / 4,
		quadraticError: 8 * (1 + relative) * (1 + relative),
		cubicError:     390 * relative * relative,
		angleError:     e,
	}
	start, current := 0, 0
	for _, segment := range o.Segments {
		if start == current {
			s.lastPoint = o.Points[start]
		}
		n := segment.Points()
		current += n
		end := current
		if segment&End != 0 {
			end, start = start, current
		}
		switch points := o.Points[current-n+1 : current]; n {
		case 1:
			s.addLine(o.Points[end], both)
		case 2:
			s.addQuadratic(points[0], o.Points[end], both)
		case 3:
			s.addCubic(points[0], points[1], o.Points[end], both)
		}
		if start == current {
			s.closeContour(both)
		}
		if s.failed {
			return result, false
		}
	}
	return result, true
}

// offset converts a direction to a distance.
func (s *stroker) offset(d direction) Vector {
	return Vector{int32(s.borderX * d.x), int32(s.borderY * d.y)}
}

// emit adds a point to the result.
//
// Parameters:
//   - p: the original point.
//   - d: the direction to the new point on the left side.
//   - segment: the segment that the point starts, or None.
//   - to: the sides that get the point.
func (s *stroker) emit(p Vector, d direction, segment Segment, to sides) {
	offset := s.offset(d)
	if to&left != 0 && !s.result[0].Add(Vector{p.X + offset.X, p.Y + offset.Y}, segment) {
		s.failed = true
	}
	if to&right != 0 && !s.result[1].Add(Vector{p.X - offset.X, p.Y - offset.Y}, segment) {
		s.failed = true
	}
}

// replaceFirst replaces the first point of the contour. See emit for the parameters.
func (s *stroker) replaceFirst(p Vector, d direction, to sides) {
	offset := s.offset(d)
	if to&left != 0 {
		s.result[0].Points[s.contourFirst[0]] = Vector{p.X + offset.X, p.Y + offset.Y}
	}
	if to&right != 0 {
		s.result[1].Points[s.contourFirst[1]] = Vector{p.X - offset.X, p.Y - offset.Y}
	}
}

// arcLevels is the largest number of times that an arc is divided into two parts.
const arcLevels = 15

// arc draws parts of a circle.
type arc struct {
	*stroker
	center Vector
	to     sides
	// factors has the factor for each level that gives a direction the length 1. The
	// first one gives the control point of the curve.
	factors [arcLevels + 1]float64
	levels  int
}

// newArc prepares an arc.
//
// Parameters:
//   - center: the center of the circle.
//   - cos: the cosine of the angle.
//   - to: the sides that get the arc.
func (s *stroker) newArc(center Vector, cos float64, to sides) *arc {
	a := &arc{stroker: s, center: center, to: to}
	var factors [arcLevels + 1]float64
	for cos < s.splitCos && a.levels < arcLevels {
		factors[a.levels] = math.Sqrt(0.5) / math.Sqrt(1+cos)
		cos = (1 + cos) * factors[a.levels]
		a.levels++
	}
	a.factors[0] = 1 / (1 + cos)
	for i := range a.levels {
		a.factors[i+1] = factors[a.levels-1-i]
	}
	return a
}

// draw adds the arc between two directions.
//
// Parameters:
//   - from, end: the directions.
//   - level: the number of times to divide the arc.
func (a *arc) draw(from, end direction, level int) {
	if a.failed {
		return
	}
	middle := from.add(end).scale(a.factors[level])
	if level > 0 {
		a.draw(from, middle, level-1)
		a.draw(middle, end, level-1)
		return
	}
	a.emit(a.center, from, Quadratic, a.to)
	a.emit(a.center, middle, None, a.to)
}

// drawArc adds an arc around a corner.
//
// Parameters:
//   - center: the corner.
//   - from, end: the normals before and after the corner.
//   - cos: the cosine of the angle.
//   - to: the sides that get the arc.
func (s *stroker) drawArc(center Vector, from, end direction, cos float64, to sides) {
	if cos >= 0 {
		a := s.newArc(center, cos, to)
		a.draw(from, end, a.levels)
		return
	}
	// The sum of the normals can be near zero. Thus the middle comes from their
	// difference.
	factor := math.Sqrt(0.5)
	if to&right != 0 {
		factor = -factor
	}
	factor /= math.Sqrt(1 - cos)
	middle := direction{(end.y - from.y) * factor, (from.x - end.x) * factor}
	a := s.newArc(center, math.Sqrt(max(0, 0.5+float64(0.5*cos))), to)
	a.draw(from, middle, a.levels)
	a.draw(middle, end, a.levels)
}

// drawCircle adds a full circle.
//
// Parameters:
//   - center: the center.
//   - to: the sides that get the circle.
func (s *stroker) drawCircle(center Vector, to sides) {
	a := s.newArc(center, 0, to)
	normals := [...]direction{{1, 0}, {0, 1}, {-1, 0}, {0, -1}, {1, 0}}
	for i, n := range normals[:4] {
		a.draw(n, normals[i+1], a.levels)
	}
}

// startSegment starts a line or a curve. It connects it with the previous one.
//
// Parameters:
//   - p: the first point.
//   - n: the normal at this point.
//   - to: the sides that get the connection.
func (s *stroker) startSegment(p Vector, n direction, to sides) {
	if s.contourStart {
		s.contourStart = false
		s.firstSkip, s.lastSkip = 0, 0
		s.firstNormal, s.lastNormal = n, n
		s.firstPoint = p
		return
	}
	previous := s.lastNormal
	cos := previous.dot(n)
	if cos > s.mergeCos {
		s.lastNormal = previous.add(n).scale(1 / (1 + cos))
		return
	}
	s.lastNormal = n

	// The inner side of the corner has lines through the corner.
	skip := inner(previous.cross(n))
	if to&skip != 0 {
		s.emit(p, previous, Line, skip&^s.lastSkip)
		s.emit(p, direction{}, Line, skip)
	}
	s.lastSkip = skip
	if to &^= skip; to != 0 {
		s.drawArc(p, previous, n, cos, to)
	}
}

// emitFirst adds the first point of a segment. See emit for the parameters.
func (s *stroker) emitFirst(p Vector, segment Segment, to sides) {
	s.lastSkip &^= to
	s.emit(p, s.lastNormal, segment, to)
}

// skipCurve replaces the inner side of a curve with lines, because the curve has a
// radius that is too small.
//
// Parameters:
//   - start, end: the two ends of the curve.
//   - n: the normal at the start.
//   - f0, f1: the distances from the two ends to the point where the inner sides of
//     the ends meet. They are negative if there is no such point.
//   - sin: the absolute sine of the angle between the two ends.
//   - side: the inner side.
//   - first: the curve is at the start of a segment.
func (s *stroker) skipCurve(start, end Vector, n direction, f0, f1, sin float64, side sides, first bool) {
	if first {
		s.firstSkip |= side
	} else {
		s.emit(start, s.lastNormal, Line, side&^s.lastSkip)
	}
	s.lastSkip |= side
	if f0 < 0 || f1 < 0 {
		s.emit(start, direction{}, Line, side)
		s.emit(end, direction{}, Line, side)
	} else {
		s.emit(start, n.scale(f0/sin), Line, side)
	}
}

// tooShort tells if a distance is not larger than the permitted error.
func (s *stroker) tooShort(d Vector) bool {
	return d.X > -s.tolerance && d.X < s.tolerance && d.Y > -s.tolerance && d.Y < s.tolerance
}

// between returns the distance from one point to another one.
func between(from, to Vector) Vector { return Vector{to.X - from.X, to.Y - from.Y} }

// perpendicular converts a distance to the normal space and turns it by 90 degrees.
func (s *stroker) perpendicular(d Vector) direction {
	return direction{float64(d.Y) * s.scaleY, float64(-d.X) * s.scaleX}
}

// addLine adds a line from the last point.
//
// Parameters:
//   - end: the end of the line.
//   - to: the sides that get the line.
func (s *stroker) addLine(end Vector, to sides) {
	d := between(s.lastPoint, end)
	if s.tooShort(d) {
		return
	}
	n := newNormal(s.perpendicular(d)).v
	s.startSegment(s.lastPoint, n, to)
	s.emitFirst(s.lastPoint, Line, to)
	s.lastNormal, s.lastPoint = n, end
}

// quadraticOffset finds the control point of the edge of a quadratic curve. It
// returns false if the error is too large.
//
// Parameters:
//   - cos, sin: the dot product and the cross product of the two normals.
//   - n: the normals at the two ends.
func (s *stroker) quadraticOffset(cos, sin float64, n *[2]normal) (offset direction, ok bool) {
	if !(float64((3+cos)*(3+cos)) < s.quadraticError*(1+cos)) {
		return offset, false
	}
	factor := 1 / (1 + cos)
	l0, l1 := 2*n[0].length, 2*n[1].length
	dot0, cross0 := l0+float64(n[1].length*cos), (float64(l0*factor)-n[1].length)*sin
	dot1, cross1 := l1+float64(n[0].length*cos), (float64(l1*factor)-n[0].length)*sin
	if !(math.Abs(cross0) < s.angleError*dot0 && math.Abs(cross1) < s.angleError*dot1) {
		return offset, false
	}
	return n[0].v.add(n[1].v).scale(factor), true
}

// quadratic is a quadratic curve or a part of one.
type quadratic struct {
	points  [3]Vector
	derived [2]direction // The normals of the lines between the points.
	normals [2]normal    // The normals at the two ends.
}

// split divides the curve into two parts. The second result is the normal in the
// middle, which does not have the length 1.
func (q *quadratic) split() (parts [2]quadratic, center direction) {
	parts[0].points, parts[1].points = SplitQuadratic(&q.points)
	first, last := q.derived[0].half(), q.derived[1].half()
	center = first.add(last).half()
	parts[0].derived = [2]direction{first, center}
	parts[1].derived = [2]direction{center, last}
	return parts, center
}

// processQuadratic adds a quadratic curve. It divides the curve if necessary.
//
// Parameters:
//   - q: the curve.
//   - to: the sides that get the curve.
//   - first: the curve is at the start of a segment.
func (s *stroker) processQuadratic(q *quadratic, to sides, first bool) {
	if s.failed {
		return
	}
	n := &q.normals
	cos, sin := n[0].v.dot(n[1].v), n[0].v.cross(n[1].v)
	check, skip := to, inner(sin)
	if to&skip != 0 {
		absSin := math.Abs(sin)
		f0 := float64(n[0].length*cos) + n[1].length
		f1 := float64(n[1].length*cos) + n[0].length
		g0, g1 := float64(n[0].length*absSin), float64(n[1].length*absSin)
		if f0 < absSin && f1 < absSin {
			if d := (float64(f0*n[1].length) + float64(f1*n[0].length)) / 2; d < g0 && d < g1 {
				s.skipCurve(q.points[0], q.points[2], n[0].v, f0, f1, absSin, skip, first)
				if to &^= skip; to == 0 {
					s.lastNormal = n[1].v
					return
				}
			}
			check ^= skip
		} else if cos+g0 < 1 && cos+g1 < 1 {
			check ^= skip
		}
	}
	if check != 0 {
		if offset, ok := s.quadraticOffset(cos, sin, n); ok {
			s.emitFirst(q.points[0], Quadratic, check)
			s.emit(q.points[1], offset, None, check)
			if to &^= check; to == 0 {
				s.lastNormal = n[1].v
				return
			}
		}
	}

	parts, center := q.split()
	middle := newNormal(center)
	if middle.length < s.minLength { // The curve returns to its start.
		s.emitFirst(q.points[0], Line, to)
		s.startSegment(parts[1].points[0], n[1].v, to)
		s.lastSkip &^= to
		s.emit(parts[1].points[0], n[1].v, Line, to)
		return
	}
	parts[0].normals = [2]normal{n[0].halfLength(), middle}
	parts[1].normals = [2]normal{middle, n[1].halfLength()}
	s.processQuadratic(&parts[0], to, first)
	s.processQuadratic(&parts[1], to, false)
}

// addQuadratic adds a quadratic curve from the last point.
//
// Parameters:
//   - control, end: the other points of the curve.
//   - to: the sides that get the curve.
func (s *stroker) addQuadratic(control, end Vector, to sides) {
	d0, d1 := between(s.lastPoint, control), between(control, end)
	if s.tooShort(d0) || s.tooShort(d1) {
		s.addLine(end, to)
		return
	}
	q := &quadratic{points: [3]Vector{s.lastPoint, control, end}}
	s.lastPoint = end
	q.derived = [2]direction{s.perpendicular(d0), s.perpendicular(d1)}
	q.normals = [2]normal{newNormal(q.derived[0]), newNormal(q.derived[1])}
	first := s.contourStart
	s.startSegment(q.points[0], q.normals[0].v, to)
	s.processQuadratic(q, to, first)
}

// closeContour ends a contour.
//
// Parameters:
//   - to: the sides that have the contour.
func (s *stroker) closeContour(to sides) {
	if s.contourStart { // The contour is one point.
		if to == both {
			to = left
		}
		s.drawCircle(s.lastPoint, to)
	} else {
		s.addLine(s.firstPoint, to)
		s.startSegment(s.firstPoint, s.firstNormal, to)
		s.emit(s.firstPoint, s.firstNormal, Line, to&^s.lastSkip&s.firstSkip)
		if s.lastNormal != s.firstNormal && !s.failed {
			s.replaceFirst(s.firstPoint, s.lastNormal, to&^s.lastSkip&^s.firstSkip)
		}
		s.contourStart = true
	}
	if s.failed {
		return
	}
	for i, side := range [...]sides{left, right} {
		if to&side != 0 {
			s.result[i].Close()
		}
		s.contourFirst[i] = len(s.result[i].Points)
	}
}
