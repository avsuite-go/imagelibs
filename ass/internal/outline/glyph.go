// Ported from libass 0.17.5: ass_outline.c.
// Copyright (C) 2014-2016 Vabishchevich Nikolay <vabnick@gmail.com>

package outline

// Kind tells what a point of a glyph does.
type Kind uint8

const (
	OnCurve          Kind = iota // The point is on the edge of the glyph.
	QuadraticControl             // The point controls a curve of the second degree.
	CubicControl                 // The point is one of the two that control a curve of the third degree.
)

// Point is a point of a glyph. The y axis goes up. If two points with the kind
// QuadraticControl are neighbors, a point on the curve is in the middle between them.
type Point struct {
	X, Y int64
	Kind Kind
}

// vector converts the point. It returns false if the coordinates are too large.
func (p Point) vector() (Vector, bool) {
	if max(p.X, -p.X, p.Y, -p.Y) > Max {
		return Vector{}, false
	}
	return Vector{int32(p.X), int32(-p.Y)}, true
}

// middle returns the point between two points.
func middle(a, b Vector) Vector { return Vector{(a.X + b.X) >> 1, (a.Y + b.Y) >> 1} }

// AddContour adds a contour of a glyph. It returns false if the contour is not
// correct, and then the outline is not usable.
//
// Parameters:
//   - points: the points of the contour.
func (o *Outline) AddContour(points []Point) bool {
	if len(points) < 3 {
		return true // Such contours are errors in fonts, and have no area.
	}
	first, ok := points[0].vector()
	if !ok || points[0].Kind == CubicControl {
		return false
	}
	if points[0].Kind == QuadraticControl {
		// The contour starts at its last point.
		last := points[len(points)-1]
		start, ok := last.vector()
		switch {
		case !ok || last.Kind == CubicControl:
			return false
		case last.Kind == OnCurve:
			points = points[:len(points)-1]
		default:
			start = middle(start, first)
		}
		o.Points = append(o.Points, start)
	}
	o.Points = append(o.Points, first)

	// controls is the number of control points after the last point on the curve.
	controls, kind, previous := 0, points[0].Kind, first
	if kind != OnCurve {
		controls = 1
	}
	segment := func() Segment {
		switch {
		case controls == 0:
			return Line
		case kind == QuadraticControl:
			return Quadratic
		case controls == 2:
			return Cubic
		}
		return None // A curve with one missing point.
	}
	for _, point := range points[1:] {
		v, ok := point.vector()
		if !ok {
			return false
		}
		switch {
		case point.Kind == OnCurve:
			s := segment()
			if s == None {
				return false
			}
			o.Segments = append(o.Segments, s)
			controls = 0
		case controls == 0:
			controls, kind = 1, point.Kind
		case kind != point.Kind:
			return false
		case kind == QuadraticControl:
			o.Segments = append(o.Segments, Quadratic)
			o.Points = append(o.Points, middle(previous, v))
		default:
			if controls++; controls > 2 {
				return false
			}
		}
		o.Points = append(o.Points, v)
		previous = v
	}
	s := segment()
	if s == None {
		return false
	}
	o.Segments = append(o.Segments, s|End)
	return true
}
