// Ported from libass 0.17.5: ass_outline.c.
// Copyright (C) 2014-2016 Vabishchevich Nikolay <vabnick@gmail.com>

// Package outline has the shapes of glyphs and drawings, and the edges around them.
//
// The unit of the coordinates is 1/64 pixel or smaller. The y axis goes down.
package outline

import (
	"math"
	"slices"

	"github.com/avsuite-go/imagelibs/ass/internal/fixed"
)

// Max is the largest coordinate. The parts of a curve need 3 more bits.
const Max = 1<<28 - 1

// Vector is a point or a distance.
type Vector struct{ X, Y int32 }

// inRange tells if the coordinates are not too large.
func (v Vector) inRange() bool {
	return v.X >= -Max && v.X <= Max && v.Y >= -Max && v.Y <= Max
}

// Rect is a rectangle that contains points.
type Rect struct{ MinX, MinY, MaxX, MaxY int32 }

// EmptyRect contains no point.
var EmptyRect = Rect{math.MaxInt32, math.MaxInt32, math.MinInt32, math.MinInt32}

// Add makes the rectangle larger so that it contains a point.
func (r *Rect) Add(p Vector) {
	r.MinX, r.MaxX = min(r.MinX, p.X), max(r.MaxX, p.X)
	r.MinY, r.MaxY = min(r.MinY, p.Y), max(r.MaxY, p.Y)
}

// Union makes the rectangle larger so that it contains another one.
func (r *Rect) Union(o Rect) {
	r.MinX, r.MaxX = min(r.MinX, o.MinX), max(r.MaxX, o.MaxX)
	r.MinY, r.MaxY = min(r.MinY, o.MinY), max(r.MaxY, o.MaxY)
}

// Segment is a line or a curve. The two lowest bits are the number of its points.
type Segment uint8

const (
	None      Segment = 0
	Line      Segment = 1
	Quadratic Segment = 2
	Cubic     Segment = 3
	End       Segment = 4 // The mark for the last segment of a contour.
)

// Points returns the number of points that belong to the segment. The last point of
// a segment belongs to the next one.
func (s Segment) Points() int { return int(s & 3) }

// Outline is a list of closed contours. The last segment of a contour ends at the
// first point of the contour.
type Outline struct {
	Points   []Vector
	Segments []Segment
}

// Add adds a point, and the segment that it completes. It returns false if the
// coordinates are too large.
//
// Parameters:
//   - p: the point.
//   - s: the segment, or None.
func (o *Outline) Add(p Vector, s Segment) bool {
	if !p.inRange() {
		return false
	}
	o.Points = append(o.Points, p)
	if s != None {
		o.Segments = append(o.Segments, s)
	}
	return true
}

// Close marks the last segment as the end of a contour.
func (o *Outline) Close() { o.Segments[len(o.Segments)-1] |= End }

// AddRect adds a rectangle.
//
// Parameters:
//   - x0, y0, x1, y1: two opposite corners.
func (o *Outline) AddRect(x0, y0, x1, y1 int32) {
	o.Points = append(o.Points, Vector{x0, y0}, Vector{x1, y0}, Vector{x1, y1}, Vector{x0, y1})
	o.Segments = append(o.Segments, Line, Line, Line, Line|End)
}

// Rotate90 turns the outline to the left and moves it. It returns false if the
// result is too large.
//
// Parameters:
//   - offset: the distance after the rotation.
func (o *Outline) Rotate90(offset Vector) bool {
	for i, p := range o.Points {
		p = Vector{offset.X + p.Y, offset.Y - p.X}
		if !p.inRange() {
			return false
		}
		o.Points[i] = p
	}
	return true
}

// convert returns an outline with other points.
//
// Parameters:
//   - f: calculates a point. It returns false if the result is too large.
func (o *Outline) convert(f func(p Vector) (Vector, bool)) (*Outline, bool) {
	result := &Outline{Points: make([]Vector, len(o.Points)), Segments: slices.Clone(o.Segments)}
	for i, p := range o.Points {
		var ok bool
		if result.Points[i], ok = f(p); !ok {
			return nil, false
		}
	}
	return result, true
}

// Scale returns an outline whose size is multiplied by powers of 2. It returns false
// if the result is too large.
//
// Parameters:
//   - x, y: the exponents of the powers for the two directions.
func (o *Outline) Scale(x, y int) (*Outline, bool) {
	if len(o.Points) == 0 {
		return &Outline{}, true
	}
	x, y = max(x, -32), max(y, -32)
	limitX, limitY := int32(Max>>max(x, 0)), int32(Max>>max(y, 0))
	if limitX == 0 || limitY == 0 {
		return nil, false
	}
	return o.convert(func(p Vector) (Vector, bool) {
		if p.X < -limitX || p.X > limitX || p.Y < -limitY || p.Y > limitY {
			return p, false
		}
		return Vector{int32(int64(p.X) << (x + 32) >> 32), int32(int64(p.Y) << (y + 32) >> 32)}, true
	})
}

// Matrix is a transformation. The points have the third coordinate 1.
type Matrix [3][3]float64

// row multiplies a row of the matrix with a point.
func (m *Matrix) row(i int, p Vector) float64 {
	return float64(m[i][0]*float64(p.X)) + float64(m[i][1]*float64(p.Y)) + m[i][2]
}

// depth returns the distance of a point from the eye, which is not too small.
func (m *Matrix) depth(p Vector) float64 {
	const nearest = 0.1
	if d := m.row(2, p); d > nearest {
		return d
	}
	return nearest // Also if the distance is not a number.
}

// round converts a point. It returns false if the point is too large.
func round(x, y float64) (Vector, bool) {
	if !(math.Abs(x) < Max && math.Abs(y) < Max) {
		return Vector{}, false
	}
	return Vector{int32(fixed.Round(x)), int32(fixed.Round(y))}, true
}

// Transform returns the outline after a transformation that keeps parallel lines. It
// returns false if the result is too large.
//
// Parameters:
//   - m: the transformation. The function does not use the last row.
func (o *Outline) Transform(m *Matrix) (*Outline, bool) {
	return o.convert(func(p Vector) (Vector, bool) { return round(m.row(0, p), m.row(1, p)) })
}

// Project returns the outline after a transformation with perspective. It returns
// false if the result is too large.
//
// Parameters:
//   - m: the transformation.
func (o *Outline) Project(m *Matrix) (*Outline, bool) {
	return o.convert(func(p Vector) (Vector, bool) {
		w := 1 / m.depth(p)
		return round(m.row(0, p)*w, m.row(1, p)*w)
	})
}

// MinProjectedX returns the smallest horizontal coordinate after a transformation
// with perspective.
//
// Parameters:
//   - m: the transformation.
//   - limit: the result is not larger than this value.
func (o *Outline) MinProjectedX(m *Matrix, limit int32) int32 {
	for _, p := range o.Points {
		if x := m.row(0, p) / m.depth(p); !math.IsNaN(x) {
			limit = min(limit, int32(fixed.Round(min(max(x, -Max), Max))))
		}
	}
	return limit
}

// Bounds returns the rectangle that contains all points.
func (o *Outline) Bounds() Rect {
	r := EmptyRect
	for _, p := range o.Points {
		r.Add(p)
	}
	return r
}
