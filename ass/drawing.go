// Ported from libass 0.17.5: ass_drawing.c.
// Copyright (C) 2009-2015 Grigori Goronzy <greg@chown.ath.cx>

package ass

import (
	"github.com/avsuite-go/imagelibs/ass/internal/fixed"
	"github.com/avsuite-go/imagelibs/ass/internal/outline"
)

// command is the type of a point in a drawing.
type command uint8

const (
	moveTo       command = iota // Ends the contour and starts a new one.
	moveOpen                    // Moves, but does not end the contour.
	lineTo                      // Draws a line.
	curveTo                     // Is the first of the three points of a Bézier curve.
	splineTo                    // Is the first of the first three points of a B-spline.
	extendSpline                // Adds one point to a B-spline.
	continued                   // Belongs to the curve that starts at a previous point.
)

// step is one point of a drawing.
type step struct {
	command command
	point   outline.Vector
}

// drawingReader reads the text of a drawing.
type drawingReader struct {
	text  string
	steps []step
	count int // The number of points, without those that close a spline.
}

// point reads one point. It returns false if there is no point. It then also
// removes a coordinate that has no partner.
func (r *drawingReader) point() (p outline.Vector, ok bool) {
	x, end := scanFloat(r.text)
	r.text = r.text[end:]
	if end == 0 {
		return p, false
	}
	y, end := scanFloat(r.text)
	r.text = r.text[end:]
	return outline.Vector{X: fixed.D6(x), Y: fixed.D6(y)}, end != 0
}

// points reads as many groups of points as possible.
//
// Parameters:
//   - c: the command of the first point of each group.
//   - size: the number of points in a group, from 1 to 3.
//   - limit: the largest number of groups, or a negative number.
func (r *drawingReader) points(c command, size, limit int) (groups int) {
	for ; groups != limit; groups++ {
		start := len(r.steps)
		for i := range size {
			p, ok := r.point()
			if !ok {
				r.steps = r.steps[:start]
				return groups
			}
			r.steps = append(r.steps, step{continued, p})
			if i == 0 {
				r.steps[start].command = c
			}
		}
		r.count += size
	}
	return groups
}

// read converts the text to points. The result is empty if the drawing is not
// correct.
func (r *drawingReader) read() []step {
	hasMove, spline := false, -1 // spline is the index of the point before an open B-spline.
	for r.text != "" {
		c := r.text[0]
		r.text = r.text[1:]
		if c != 'm' && c != 'n' && len(r.steps) == 0 {
			continue // The other commands need a position.
		}
		switch c {
		case 'm':
			hasMove = true
			r.points(moveTo, 1, -1)
		case 'n':
			if start := len(r.steps); r.points(moveOpen, 1, -1) > 0 && start == 0 && !hasMove {
				return nil // The first command must be "m".
			}
		case 'l':
			r.points(lineTo, 1, -1)
		case 'b':
			r.points(curveTo, 3, -1)
		case 's':
			start := len(r.steps) - 1
			if spline = -1; r.points(splineTo, 3, 1) == 0 {
				continue
			}
			spline = start
			r.points(extendSpline, 1, -1)
		case 'p':
			if r.count >= 3 {
				r.points(extendSpline, 1, -1)
			}
		case 'c':
			if spline >= 0 {
				for _, s := range r.steps[spline:][:3] {
					r.steps = append(r.steps, step{extendSpline, s.point})
				}
				spline = -1
			}
		}
	}
	return r.steps
}

// splineCurve converts four points of a B-spline to a Bézier curve.
func splineCurve(p [4]outline.Vector) [4]outline.Vector {
	convert := func(p0, p1, p2, p3 int32) (int32, int32, int32, int32) {
		d01, d12, d23 := (p1-p0)/3, (p2-p1)/3, (p3-p2)/3
		return p1 + (d12-d01)>>1, p1 + d12, p2 - d12, p2 + (d23-d12)>>1
	}
	var r [4]outline.Vector
	r[0].X, r[1].X, r[2].X, r[3].X = convert(p[0].X, p[1].X, p[2].X, p[3].X)
	r[0].Y, r[1].Y, r[2].Y, r[3].Y = convert(p[0].Y, p[1].Y, p[2].Y, p[3].Y)
	return r
}

// parseDrawing converts the text of a drawing to an outline. It returns false if a
// coordinate is too large.
//
// Parameters:
//   - text: the commands and the coordinates.
//
// Results: the outline, and the rectangle that contains all points, also those that
// the outline does not have.
func parseDrawing(text string) (o *outline.Outline, bounds outline.Rect, ok bool) {
	r := drawingReader{text: text}
	steps := r.read()
	o, bounds = &outline.Outline{}, outline.EmptyRect
	started := false
	var pen outline.Vector
	closeContour := func() {
		if started {
			o.Segments = append(o.Segments, outline.Line)
			o.Close()
		}
		started = false
	}
	for i, s := range steps {
		first := i - 1
		switch s.command {
		case continued:
			continue
		case moveTo, moveOpen:
			pen = s.point
			bounds.Add(pen)
			if s.command == moveTo {
				closeContour()
			}
			continue
		case lineTo:
			bounds.Add(s.point)
			if !started && !o.Add(pen, outline.None) || !o.Add(s.point, outline.Line) {
				return nil, bounds, false
			}
			started = true
			continue
		case extendSpline:
			first = i - 3
		}
		var p [4]outline.Vector
		for j := range p {
			p[j] = steps[first+j].point
			bounds.Add(p[j])
		}
		if s.command != curveTo {
			p = splineCurve(p)
		}
		if !started && !o.Add(p[0], outline.None) ||
			!o.Add(p[1], outline.None) || !o.Add(p[2], outline.None) || !o.Add(p[3], outline.Cubic) {
			return nil, bounds, false
		}
		started = true
	}
	closeContour()
	return o, bounds, true
}
