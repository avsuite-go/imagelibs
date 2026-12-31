// Ported from libass 0.17.5: ass_outline.c.
// Copyright (C) 2014-2016 Vabishchevich Nikolay <vabnick@gmail.com>

package outline

// SplitQuadratic divides a quadratic curve in its middle.
//
// Parameters:
//   - p: the points of the curve.
func SplitQuadratic(p *[3]Vector) (first, second [3]Vector) {
	a := Vector{p[0].X + p[1].X, p[0].Y + p[1].Y}
	b := Vector{p[1].X + p[2].X, p[1].Y + p[2].Y}
	center := Vector{(a.X + b.X + 2) >> 2, (a.Y + b.Y + 2) >> 2}
	return [3]Vector{p[0], {a.X >> 1, a.Y >> 1}, center}, [3]Vector{center, {b.X >> 1, b.Y >> 1}, p[2]}
}

// SplitCubic divides a cubic curve in its middle.
//
// Parameters:
//   - p: the points of the curve.
func SplitCubic(p *[4]Vector) (first, second [4]Vector) {
	a := Vector{p[0].X + p[1].X, p[0].Y + p[1].Y}
	b := Vector{p[1].X + p[2].X + 2, p[1].Y + p[2].Y + 2}
	c := Vector{p[2].X + p[3].X, p[2].Y + p[3].Y}
	ab := Vector{a.X + b.X, a.Y + b.Y}
	bc := Vector{b.X + c.X, b.Y + c.Y}
	center := Vector{(ab.X + bc.X - 1) >> 3, (ab.Y + bc.Y - 1) >> 3}
	return [4]Vector{p[0], {a.X >> 1, a.Y >> 1}, {ab.X >> 2, ab.Y >> 2}, center},
		[4]Vector{center, {bc.X >> 2, bc.Y >> 2}, {c.X >> 1, c.Y >> 1}, p[3]}
}
