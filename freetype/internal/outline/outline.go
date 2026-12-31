// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/base/ftoutln.c of FreeType 2.14.3.

// Package outline holds the shape of a glyph as a list of contours.
package outline

import (
	"errors"
	"slices"

	"github.com/avsuite-go/imagelibs/freetype/internal/fixed"
)

// ErrInvalid tells that the points of an outline make no correct contour.
var ErrInvalid = errors.New("the outline is not correct")

// The type of a point is in the two lowest bits of its tag.
const (
	TagConic = 0 // a control point of a curve of the second degree
	TagOn    = 1 // a point on the curve
	TagCubic = 2 // a control point of a curve of the third degree
	TagMask  = 3
)

// These flags are the properties of an outline.
const (
	FlagEvenOdd     = 1 << 1
	FlagReverseFill = 1 << 2
	FlagOverlap     = 1 << 6
)

// Outline is a shape. The slice Contours holds the index of the last point of each contour.
type Outline struct {
	Points   []fixed.Vector
	Tags     []byte
	Contours []int
	Flags    int
}

// Reset removes all contours. It keeps the memory.
func (o *Outline) Reset() {
	o.Points, o.Tags, o.Contours, o.Flags = o.Points[:0], o.Tags[:0], o.Contours[:0], 0
}

// Clone returns an independent copy.
func (o *Outline) Clone() *Outline {
	return &Outline{slices.Clone(o.Points), slices.Clone(o.Tags), slices.Clone(o.Contours), o.Flags}
}

// Append adds the contours of the outline from.
func (o *Outline) Append(from *Outline) {
	base := len(o.Points)
	o.Points = append(o.Points, from.Points...)
	o.Tags = append(o.Tags, from.Tags...)
	for _, end := range from.Contours {
		o.Contours = append(o.Contours, base+end)
	}
}

// Check reports an error if the contours do not agree with the points.
func (o *Outline) Check() error {
	last := -1
	for _, end := range o.Contours {
		if end <= last || end >= len(o.Points) {
			return ErrInvalid
		}
		last = end
	}
	if last != len(o.Points)-1 {
		return ErrInvalid
	}
	return nil
}

// Translate moves all points by the distance d.
func (o *Outline) Translate(d fixed.Vector) {
	if d == (fixed.Vector{}) {
		return
	}
	for i := range o.Points {
		o.Points[i] = o.Points[i].Add(d)
	}
}

// Transform multiplies all points by the matrix m.
func (o *Outline) Transform(m *fixed.Matrix) {
	for i := range o.Points {
		o.Points[i] = o.Points[i].Transform(m)
	}
}

// Scale multiplies the coordinates by the 16.16 scales x and y.
func (o *Outline) Scale(x, y int64) {
	for i := range o.Points {
		p := &o.Points[i]
		p.X, p.Y = fixed.Mul(p.X, x), fixed.Mul(p.Y, y)
	}
}

// Embolden makes the shape thicker. It reports an error if the direction of the contours is not known.
//
// Parameters:
//   - strength: the distance that the width and the height increase.
func (o *Outline) Embolden(strength int64) error {
	strength /= 2
	if strength == 0 || len(o.Contours) == 0 {
		return nil
	}
	orientation := o.Orientation()
	if orientation == OrientationNone {
		return ErrInvalid
	}
	first := 0
	for _, last := range o.Contours {
		emboldenContour(o.Points[first:last+1], strength, orientation == OrientationTrueType)
		first = last + 1
	}
	return nil
}

// emboldenContour moves the points of a contour.
//
// Parameters:
//   - points: the points.
//   - strength: the distance from the contour to its new position.
//   - trueType: the black area is on the right side of the contour.
func emboldenContour(points []fixed.Vector, strength int64, trueType bool) {
	next := func(i int) int {
		if i+1 < len(points) {
			return i + 1
		}
		return 0
	}
	var in, anchor fixed.Vector
	var lengthIn, lengthAnchor int64
	// The index j goes through all points. The points from i to j have the same position. The index k is the first point that moves.
	i, j, k := len(points)-1, 0, -1
	for ; j != i && i != k; j = next(j) {
		out, lengthOut := anchor, lengthAnchor
		if j != k {
			unit, length := points[j].Sub(points[i]).Normalize()
			if length == 0 {
				continue
			}
			out, lengthOut = unit, int64(length)
		}
		if lengthIn != 0 {
			if k < 0 {
				k, anchor, lengthAnchor = i, in, lengthIn
			}
			move := cornerShift(in, out, min(lengthIn, lengthOut), strength, trueType)
			for ; i != j; i = next(i) {
				points[i] = points[i].Add(move)
			}
		} else {
			i = j
		}
		in, lengthIn = out, lengthOut
	}
}

// cornerShift returns the distance that a corner moves.
//
// Parameters:
//   - in, out: the directions before and after the corner.
//   - length: the length of the shorter segment at the corner.
//   - strength, trueType: the same as for emboldenContour.
func cornerShift(in, out fixed.Vector, length, strength int64, trueType bool) fixed.Vector {
	move := fixed.Vector{X: strength, Y: strength}
	d := fixed.Mul(in.X, out.X) + fixed.Mul(in.Y, out.Y)
	// A corner of more than 160 degrees does not move.
	if d <= -0xF000 {
		return move
	}
	d += fixed.One
	shift := fixed.Vector{X: in.Y + out.Y, Y: in.X + out.X}
	q := fixed.Mul(out.X, in.Y) - fixed.Mul(out.Y, in.X)
	if trueType {
		shift.X, q = -shift.X, -q
	} else {
		shift.Y = -shift.Y
	}
	numerator, denominator := strength, d
	if fixed.Mul(strength, q) > fixed.Mul(length, d) {
		numerator, denominator = length, q
	}
	return move.Add(fixed.Vector{X: fixed.MulDiv(shift.X, numerator, denominator), Y: fixed.MulDiv(shift.Y, numerator, denominator)})
}

// Orientation is the direction of the contours that make black areas.
type Orientation int

// TrueType fonts fill to the right of a contour, and PostScript fonts fill to the left.
const (
	OrientationTrueType Orientation = iota
	OrientationPostScript
	OrientationNone
)

// Orientation finds the direction of the contours from the area of the shape.
func (o *Outline) Orientation() Orientation {
	if len(o.Points) == 0 {
		return OrientationTrueType
	}
	const limit = 0x1000000
	box := o.ControlBox()
	if box.XMin == box.XMax || box.YMin == box.YMax ||
		box.XMin < -limit || box.YMin < -limit || box.XMax > limit || box.YMax > limit {
		return OrientationNone
	}
	xshift := max(fixed.MSB(uint32(fixed.Abs(box.XMax)|fixed.Abs(box.XMin)))-14, 0)
	yshift := max(fixed.MSB(uint32(box.YMax-box.YMin))-14, 0)
	area := int64(0)
	first := 0
	for _, last := range o.Contours {
		px, py := o.Points[last].X>>xshift, o.Points[last].Y>>yshift
		for _, p := range o.Points[first : last+1] {
			x, y := p.X>>xshift, p.Y>>yshift
			area += (y - py) * (x + px)
			px, py = x, y
		}
		first = last + 1
	}
	switch {
	case area > 0:
		return OrientationPostScript
	case area < 0:
		return OrientationTrueType
	}
	return OrientationNone
}

// Sink receives the segments of an outline.
type Sink interface {
	// MoveTo starts a contour.
	MoveTo(to fixed.Vector)
	// LineTo adds a line.
	LineTo(to fixed.Vector)
	// ConicTo adds a curve of the second degree.
	ConicTo(control, to fixed.Vector)
	// CubicTo adds a curve of the third degree.
	CubicTo(control1, control2, to fixed.Vector)
}

// Closer is a Sink that closes the contours itself.
type Closer interface {
	Sink
	// Close ends a contour. It replaces the line to the first point.
	Close()
}

// middle returns the point between a and b.
func middle(a, b fixed.Vector) fixed.Vector {
	return fixed.Vector{X: (a.X + b.X) / 2, Y: (a.Y + b.Y) / 2}
}

// Decompose gives all segments of the outline to the sink. It closes each contour.
func (o *Outline) Decompose(sink Sink) error {
	closer, _ := sink.(Closer)
	first := 0
	for _, last := range o.Contours {
		if last < first || last >= len(o.Points) {
			return ErrInvalid
		}
		start, closed, err := decomposeContour(o.Points[first:last+1], o.Tags[first:last+1], sink)
		switch {
		case err != nil:
			return err
		case closer != nil:
			closer.Close()
		case !closed:
			sink.LineTo(start)
		}
		first = last + 1
	}
	return nil
}

// decomposeContour gives the segments of one contour to the sink.
//
// Parameters:
//   - points, tags: the points of the contour.
//   - sink: receives the segments.
//
// The result has the first point of the contour. The value closed is true if the last segment ends there.
func decomposeContour(points []fixed.Vector, tags []byte, sink Sink) (start fixed.Vector, closed bool, err error) {
	start = points[0]
	limit := len(points) - 1
	i := 0
	switch tags[0] & TagMask {
	case TagCubic:
		return start, false, ErrInvalid
	case TagConic:
		// The contour starts with a control point. Start at the last point, or between the two control points.
		if tags[limit]&TagMask == TagOn {
			start = points[limit]
			limit--
		} else {
			start = middle(start, points[limit])
		}
		i = -1
	}
	sink.MoveTo(start)
	for i < limit {
		i++
		switch tags[i] & TagMask {
		case TagOn:
			sink.LineTo(points[i])
		case TagConic:
			control := points[i]
			for {
				if i == limit {
					sink.ConicTo(control, start)
					return start, true, nil
				}
				i++
				if tags[i]&TagMask == TagOn {
					sink.ConicTo(control, points[i])
					break
				}
				if tags[i]&TagMask != TagConic {
					return start, false, ErrInvalid
				}
				sink.ConicTo(control, middle(control, points[i]))
				control = points[i]
			}
		default:
			if i+1 > limit || tags[i+1]&TagMask != TagCubic {
				return start, false, ErrInvalid
			}
			i += 2
			if i > limit {
				sink.CubicTo(points[i-2], points[i-1], start)
				return start, true, nil
			}
			sink.CubicTo(points[i-2], points[i-1], points[i])
		}
	}
	return start, false, nil
}
