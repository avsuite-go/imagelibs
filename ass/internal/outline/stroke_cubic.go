// Ported from libass 0.17.5: ass_outline.c.
// Copyright (C) 2014-2016 Vabishchevich Nikolay <vabnick@gmail.com>

package outline

import "math"

// cubicFlags describes the inner side of a cubic curve. The lowest bits have
// conditions, and the bits above them tell which conditions are necessary for one
// curve on the inner side.
type cubicFlags uint16

const (
	flagIntersection cubicFlags = 1 << iota
	flagZero0
	flagZero1
	flagClip0
	flagClip1
	flagRight // The inner side is the right one.

	flagBits = iota

	maskIntersection = flagIntersection << flagBits
	maskZero0        = flagZero0 << flagBits
	maskZero1        = flagZero1 << flagBits
	maskClip0        = flagClip0 << flagBits
	maskClip1        = flagClip1 << flagBits
)

// cubic is a cubic curve or a part of one.
type cubic struct {
	points  [4]Vector
	derived [3]direction // The normals of the lines between the points.
	normals [2]normal    // The normals at the two ends.
}

// split divides the curve into two parts. The second result is the normal in the
// middle, which does not have the length 1.
func (q *cubic) split() (parts [2]cubic, center direction) {
	parts[0].points, parts[1].points = SplitCubic(&q.points)
	first, second, last := q.derived[0].half(), q.derived[1].half(), q.derived[2].half()
	left, right := first.add(second).half(), second.add(last).half()
	center = left.add(right).half()
	parts[0].derived = [3]direction{first, left, center}
	parts[1].derived = [3]direction{center, right, last}
	return parts, center
}

// corner has the products that describe the angle between the two ends of a curve.
type corner struct {
	cos, sin float64    // The products of the two normals.
	dots     [2]float64 // The dot products of each normal and the line in the middle.
	crosses  [2]float64 // The cross products of each normal and the line in the middle.
	flags    cubicFlags
}

// bestRadius finds the factor for the length of the control lines that gives the
// smallest error of the radius. It returns false if the error is too large.
//
// Parameters:
//   - cos, sin: the products of the two normals.
//   - t: the tangent of the angle between the middle line and the sum of the normals.
//   - limit: the largest permitted error.
func bestRadius(cos, sin, t, limit float64) (radius float64, ok bool) {
	const weight = 0.4
	c1, ss := 1+cos, float64(sin*sin)
	ts, tt := float64(t*sin), float64(t*t)
	ttc := float64(tt * c1)
	ttcc := float64(ttc * c1)
	f0 := [3]float64{
		float64(10*weight*(cos-1)) + float64(9*weight*tt*cos),
		float64(2*(cos-1)) + float64(3*tt) + float64(2*ts),
		float64(2*(cos-1)) + float64(3*tt) - float64(2*ts),
	}
	f1 := [3]float64{
		18 * weight * (ss - float64(ttc*cos)),
		float64(2*ss) - float64(6*ttc) - float64(2*ts*(cos+4)),
		float64(2*ss) - float64(6*ttc) + float64(2*ts*(cos+4)),
	}
	f2 := [3]float64{
		9 * weight * (ttcc - ss) * cos,
		float64(3*ss) + float64(3*ttcc) + float64(6*ts*c1),
		float64(3*ss) + float64(3*ttcc) - float64(6*ts*c1),
	}

	aa, ab := 0.0, 0.0
	half := math.Sqrt(c1 / 2)
	inverse := 1.5 * half * (half + 1)
	for i := range f0 {
		a := float64(2*f2[i]) + float64(f1[i]*inverse)
		b := f2[i] - float64(f0[i]*inverse*inverse)
		aa += float64(a * a)
		ab += float64(a * b)
	}
	radius = ab / (float64(aa*inverse) + 1e-9)

	sum := 0.0
	for i := range f0 {
		e := f0[i] + float64(radius*(f1[i]+float64(radius*f2[i])))
		sum += float64(e * e)
	}
	return radius, sum < limit
}

// cubicOffset finds the control points of the edge of a cubic curve.
//
// Parameters:
//   - k: the angle between the two ends.
//   - n: the normals at the two ends.
//   - to: the sides to examine.
//
// Results: the two control points, and the sides whose error is not too large.
func (s *stroker) cubicOffset(k *corner, n *[2]normal, to sides) (offsets [2]direction, good sides) {
	cos, sin, dc, ds := k.cos, k.sin, &k.dots, &k.crosses
	t := (ds[0] + ds[1]) / (dc[0] + dc[1])
	radius, ok := bestRadius(cos, sin, t, s.cubicError)
	if !ok {
		return offsets, 0
	}
	r := float64(radius*(1+cos)) - 1
	r0 := float64(t*r) - float64(radius*sin)
	r1 := float64(t*r) + float64(radius*sin)

	side, testSin, test0, test1 := left, sin, r0, r1
	if k.flags&flagRight != 0 {
		side, testSin, test0, test1 = right, -sin, -r0, -r1
	}
	if to&side != 0 {
		flags := cubicFlags(0)
		set := func(condition bool, flag cubicFlags) {
			if condition {
				flags |= flag
			}
		}
		set(2*testSin*r < dc[0]+dc[1], flagIntersection)
		set(n[0].length-test0 < 0, flagZero0)
		set(n[1].length+test1 < 0, flagZero1)
		set(n[0].length+dc[0]+testSin-float64(test1*cos) < 0, flagClip0)
		set(n[1].length+dc[1]+testSin+float64(test0*cos) < 0, flagClip1)
		if (flags^k.flags)&(k.flags>>flagBits) != 0 {
			if to &^= side; to == 0 {
				return offsets, 0
			}
		}
	}

	// The error of the angle is not too large if this is true for the control points of
	// the cross product and the dot product of the curve and its derivative.
	goodAngles := func(cross0, dot0, cross1, dot1 float64) bool {
		return math.Abs(cross0) < s.angleError*dot0 && math.Abs(cross1) < s.angleError*dot1
	}
	d0c, d0s := float64(2*dc[0]), float64(2*ds[0])
	d1c, d1s := float64(2*dc[1]), float64(2*ds[1])
	if !goodAngles(d0s+float64(3*r0*n[0].length), d0c+float64(3*n[0].length),
		d1s+float64(3*r1*n[1].length), d1c+float64(3*n[1].length)) {
		return offsets, 0
	}
	cl0, sl0 := float64(cos*n[0].length), float64(sin*n[0].length)
	cl1, sl1 := float64(cos*n[1].length), float64(-sin*n[1].length)
	if !goodAngles(
		d0s+float64(r0*d0c)-sl0+float64(r1*cl0)-sl1/3, d0c-float64(r0*d0s)+cl0+float64(r1*sl0)+cl1/3,
		d1s+float64(r1*d1c)-sl1+float64(r0*cl1)-sl0/3, d1c-float64(r1*d1s)+cl1+float64(r0*sl1)+cl0/3,
	) {
		return offsets, 0
	}
	for i, r := range [...]float64{r0, r1} {
		v := n[i].v
		offsets[i] = direction{v.x + float64(v.y*r), v.y - float64(v.x*r)}
	}
	return offsets, to
}

// skipsInner tells if lines must replace the inner side of a cubic curve.
//
// Parameters:
//   - q: the curve.
//   - k: the angle between the two ends.
//   - f, g: the positions of the inner sides of the ends, relative to each other.
func (q *cubic) skipsInner(k *corner, f, g *[2]float64) bool {
	l0, l1 := q.normals[0].length, q.normals[1].length
	d := float64((f[0]+k.dots[1])*l1) + float64((f[1]+k.dots[0])*l0)
	d = float64((d + q.derived[1].dot(q.derived[1])) / 2)
	if !(d < g[0] && d < g[1]) {
		return false
	}
	root := math.Sqrt(d / (2 - d))
	h0 := (float64(f[0]*root) + g[0]) * l1
	h1 := (float64(f[1]*root) + g[1]) * l0
	root *= (4.0 / 3) * d
	return h0 > root && h1 > root
}

// innerFlags finds the conditions for one curve on the inner side.
//
// Parameters:
//   - k: the angle between the two ends. The function changes its flags.
//   - f, g: the positions of the inner sides of the ends, relative to each other.
//   - sin: the absolute sine of the angle.
//
// The result is false if one curve is not possible.
func (k *corner) innerFlags(f, g *[2]float64, sin float64) bool {
	if k.crosses[0] < 0 {
		k.flags ^= maskIntersection
	}
	if k.crosses[1] < 0 {
		k.flags ^= maskIntersection | flagIntersection
	}
	parallel := k.flags&maskIntersection != 0
	badness := 1
	if parallel {
		badness = 0
	}
	ends := [...]struct{ maskZero, flagZero, maskClip, flagClip, other cubicFlags }{
		{maskZero0, flagZero0, maskClip0, flagClip0, maskIntersection | flagIntersection},
		{maskZero1, flagZero1, maskClip1, flagClip1, maskIntersection},
	}
	for i, end := range ends {
		if k.cos+g[i] < 1 {
			if parallel {
				k.flags ^= end.maskZero | end.flagZero
				if k.cos < 0 {
					k.flags ^= end.maskClip
				}
				if f[i] > sin {
					k.flags ^= end.flagZero | end.flagClip
				}
			}
			badness++
			continue
		}
		k.flags ^= end.other
		if !parallel {
			k.flags ^= end.maskZero
			if k.cos > 0 {
				k.flags ^= end.maskClip
			}
		}
	}
	return badness <= 2
}

// processCubic adds a cubic curve. It divides the curve if necessary.
//
// Parameters:
//   - q: the curve.
//   - to: the sides that get the curve.
//   - first: the curve is at the start of a segment.
func (s *stroker) processCubic(q *cubic, to sides, first bool) {
	if s.failed {
		return
	}
	n, d := &q.normals, q.derived[1]
	k := &corner{
		cos: n[0].v.dot(n[1].v), sin: n[0].v.cross(n[1].v),
		dots: [2]float64{n[0].v.dot(d), n[1].v.dot(d)}, crosses: [2]float64{n[0].v.cross(d), n[1].v.cross(d)},
		flags: flagIntersection | flagRight,
	}
	f := [2]float64{
		float64(n[0].length*k.cos) + n[1].length + k.dots[1], float64(n[1].length*k.cos) + n[0].length + k.dots[0],
	}
	g := [2]float64{float64(n[0].length*k.sin) - k.crosses[1], float64(n[1].length*k.sin) + k.crosses[0]}
	absSin, check, skip := k.sin, to, inner(k.sin)
	if skip == left {
		absSin, g[0], g[1] = -absSin, -g[0], -g[1]
		k.flags = 0
	}

	if !(k.dots[0]+k.dots[1] > 0) {
		check = 0
	} else if to&skip != 0 {
		if f[0] < absSin && f[1] < absSin {
			if q.skipsInner(k, &f, &g) {
				s.skipCurve(q.points[0], q.points[3], n[0].v, f[0], f[1], absSin, skip, first)
				if to &^= skip; to == 0 {
					s.lastNormal = n[1].v
					return
				}
			}
			check ^= skip
		} else if !k.innerFlags(&f, &g, absSin) {
			check ^= skip
		}
	}
	if check != 0 {
		var offsets [2]direction
		if offsets, check = s.cubicOffset(k, n, check); check != 0 {
			s.emitFirst(q.points[0], Cubic, check)
			s.emit(q.points[1], offsets[0], None, check)
			s.emit(q.points[2], offsets[1], None, check)
			if to &^= check; to == 0 {
				s.lastNormal = n[1].v
				return
			}
		}
	}

	parts, center := q.split()
	middle := newNormal(center)
	if middle.length < s.minLength {
		s.splitAtCusp(q, &parts, center, to, first)
		return
	}
	parts[0].normals = [2]normal{n[0].halfLength(), middle}
	parts[1].normals = [2]normal{middle, n[1].halfLength()}
	s.processCubic(&parts[0], to, first)
	s.processCubic(&parts[1], to, false)
}

// splitAtCusp adds a curve that stops in its middle and changes its direction there.
//
// Parameters:
//   - q: the curve.
//   - parts: its two parts.
//   - center: the short normal in the middle.
//   - to: the sides that get the curve.
//   - first: the curve is at the start of a segment.
func (s *stroker) splitAtCusp(q *cubic, parts *[2]cubic, center direction, to sides, first bool) {
	var short [2]bool // The part is almost a point.
	var ends [2]normal
	for i := range parts {
		part := &parts[i]
		part.derived[1] = part.derived[1].add(center)
		if length := part.derived[1].length(); length < s.minLength {
			short[i], ends[i] = true, q.normals[i]
		} else {
			ends[i] = newNormal(part.derived[1])
		}
	}
	parts[0].derived[2], parts[1].derived[0] = direction{}, direction{}
	parts[0].normals = [2]normal{q.normals[0].halfLength(), ends[0]}
	parts[1].normals = [2]normal{ends[1], q.normals[1].halfLength()}

	add := func(i int, first bool) {
		if short[i] {
			s.emitFirst(parts[i].points[0], Line, to)
		} else {
			s.processCubic(&parts[i], to, first)
		}
	}
	add(0, first)
	s.startSegment(parts[0].points[2], ends[1].v, to)
	add(1, false)
}

// addCubic adds a cubic curve from the last point.
//
// Parameters:
//   - control0, control1, end: the other points of the curve.
//   - to: the sides that get the curve.
func (s *stroker) addCubic(control0, control1, end Vector, to sides) {
	points := [4]Vector{s.lastPoint, control0, control1, end}
	// If a control point is at the end of the curve, the other control point gives the
	// direction there.
	from, until := 1, 2
	first, last := between(points[0], control0), between(control1, end)
	if s.tooShort(first) {
		if first = between(points[0], control1); s.tooShort(first) {
			s.addLine(end, to)
			return
		}
		from = 0
	}
	if s.tooShort(last) {
		if last = between(control0, end); s.tooShort(last) {
			s.addLine(end, to)
			return
		}
		until = 3
	}
	if from == 0 && until == 3 {
		s.addLine(end, to)
		return
	}
	s.lastPoint = end
	q := &cubic{points: points}
	q.derived = [3]direction{
		s.perpendicular(first), s.perpendicular(between(points[from], points[until])), s.perpendicular(last),
	}
	q.normals = [2]normal{newNormal(q.derived[0]), newNormal(q.derived[2])}
	contourStart := s.contourStart
	s.startSegment(points[0], q.normals[0].v, to)
	s.processCubic(q, to, contourStart)
}
