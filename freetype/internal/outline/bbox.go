// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/base/ftbbox.c and src/base/ftoutln.c of FreeType 2.14.3.

package outline

import (
	"math"

	"github.com/avsuite-go/imagelibs/freetype/internal/fixed"
)

// Box is a rectangle that contains a shape.
type Box struct{ XMin, YMin, XMax, YMax int64 }

// add makes the box larger so that it contains p.
func (b *Box) add(p fixed.Vector) {
	b.XMin, b.XMax = min(b.XMin, p.X), max(b.XMax, p.X)
	b.YMin, b.YMax = min(b.YMin, p.Y), max(b.YMax, p.Y)
}

// emptyBox is a box without points.
var emptyBox = Box{math.MaxInt32, math.MaxInt32, -math.MaxInt32, -math.MaxInt32}

// ControlBox returns the box of all points, which includes the control points.
func (o *Outline) ControlBox() Box {
	if len(o.Points) == 0 {
		return Box{}
	}
	p := o.Points[0]
	box := Box{p.X, p.Y, p.X, p.Y}
	for _, p := range o.Points[1:] {
		box.add(p)
	}
	return box
}

// Box returns the exact box of the curves.
func (o *Outline) Box() (Box, error) {
	if len(o.Points) == 0 || len(o.Contours) == 0 {
		return Box{}, nil
	}
	control, on := emptyBox, emptyBox
	for i, p := range o.Points {
		control.add(p)
		if o.Tags[i]&TagMask == TagOn {
			on.add(p)
		}
	}
	if control == on {
		return on, nil
	}
	b := boxSink{box: on}
	err := o.Decompose(&b)
	return b.box, err
}

// boxSink finds the exact box of the curves that it receives.
type boxSink struct {
	last fixed.Vector
	box  Box
}

// MoveTo implements the interface Sink.
func (b *boxSink) MoveTo(to fixed.Vector) {
	b.box.add(to)
	b.last = to
}

// LineTo implements the interface Sink. The box contains the end of the line already.
func (b *boxSink) LineTo(to fixed.Vector) { b.last = to }

// ConicTo implements the interface Sink.
func (b *boxSink) ConicTo(control, to fixed.Vector) {
	b.box.add(to)
	conicRange(b.last.X, control.X, to.X, &b.box.XMin, &b.box.XMax)
	conicRange(b.last.Y, control.Y, to.Y, &b.box.YMin, &b.box.YMax)
	b.last = to
}

// CubicTo implements the interface Sink.
func (b *boxSink) CubicTo(control1, control2, to fixed.Vector) {
	cubicRange(b.last.X, control1.X, control2.X, to.X, &b.box.XMin, &b.box.XMax)
	cubicRange(b.last.Y, control1.Y, control2.Y, to.Y, &b.box.YMin, &b.box.YMax)
	b.last = to
}

// conicRange makes a range larger so that it contains a curve of the second degree in one dimension.
//
// Parameters:
//   - y1, y2, y3: the start, the control point and the end.
//   - low, high: the range.
func conicRange(y1, y2, y3 int64, low, high *int64) {
	if y2 >= *low && y2 <= *high {
		return
	}
	y1 -= y2
	y3 -= y2
	y2 += fixed.MulDiv(y1, y3, y1+y3)
	*low, *high = min(*low, y2), max(*high, y2)
}

// cubicRange makes a range larger so that it contains a curve of the third degree in one dimension.
//
// Parameters:
//   - p1, p2, p3, p4: the start, the control points and the end.
//   - low, high: the range.
func cubicRange(p1, p2, p3, p4 int64, low, high *int64) {
	if p2 > *high || p3 > *high {
		*high += cubicPeak(p1-*high, p2-*high, p3-*high, p4-*high)
	}
	if p2 < *low || p3 < *low {
		*low -= cubicPeak(*low-p1, *low-p2, *low-p3, *low-p4)
	}
}

// cubicPeak returns the largest positive value of a curve of the third degree, or 0.
// It divides the curve until the largest value is at an end.
//
// Parameters:
//   - q1, q2, q3, q4: the start, the control points and the end.
func cubicPeak(q1, q2, q3, q4 int64) int64 {
	shift := 27 - fixed.MSB(uint32(fixed.Abs(q1)|fixed.Abs(q2)|fixed.Abs(q3)|fixed.Abs(q4)))
	if shift > 0 {
		// Two more bits are sufficient.
		shift = min(shift, 2)
		q1, q2, q3, q4 = q1<<shift, q2<<shift, q3<<shift, q4<<shift
	} else {
		q1, q2, q3, q4 = q1>>-shift, q2>>-shift, q3>>-shift, q4>>-shift
	}
	peak := int64(0)
	for q2 > 0 || q3 > 0 {
		if q1+q2 > q3+q4 {
			// Keep the first half.
			a, b, c := q3+q4, q2+q3, q1+q2
			q4, q3, q2 = (a+b+b+c)>>3, (b+c)>>2, c>>1
		} else {
			// Keep the second half.
			a, b, c := q1+q2, q2+q3, q3+q4
			q1, q2, q3 = (a+b+b+c)>>3, (b+c)>>2, c>>1
		}
		if q1 == q2 && q1 >= q3 {
			peak = q1
			break
		}
		if q3 == q4 && q2 <= q4 {
			peak = q4
			break
		}
	}
	if shift > 0 {
		return peak >> shift
	}
	return peak << -shift
}
