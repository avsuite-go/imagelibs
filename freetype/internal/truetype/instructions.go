// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/truetype/ttinterp.c of FreeType 2.14.3.

package truetype

import "github.com/avsuite-go/imagelibs/freetype/internal/fixed"

// current returns the points after the movements.
func (z *zone) current() []fixed.Vector { return z.cur }

// original returns the scaled points before the movements.
func (z *zone) original() []fixed.Vector { return z.org }

// lineVector gives a vector the direction of the line between two points.
//
// Parameters:
//   - a: the points. The first point is in the second zone, and the second point is in the third zone.
//   - points: selects the positions of the points.
//   - v: receives the direction. An odd instruction turns it by 90 degrees.
//
// The result is false if a point does not exist.
func (m *interp) lineVector(a []int64, points func(*zone) []fixed.Vector, v *unitVector) bool {
	z1, z2 := points(m.zp[1]), points(m.zp[2])
	p1, p2 := int(uint16(a[0])), int(uint16(a[1]))
	if p1 >= len(z1) || p2 >= len(z2) {
		return false
	}
	d := z1[p1].Sub(z2[p2])
	switch {
	case d == fixed.Vector{}:
		d.X = unit14
	case m.opcode&1 != 0:
		d = fixed.Vector{X: -d.Y, Y: d.X}
	}
	v.set(d.X, d.Y)
	return true
}

// scaledDistance returns the distance between two points in font units after the scaling.
func (m *interp) scaledDistance(a, b *fixed.Vector) int64 {
	if m.xScale == m.yScale {
		return fixed.Mul(m.dual.distance(a, b), m.xScale)
	}
	return m.dual.project(fixed.Mul(a.X-b.X, m.xScale), fixed.Mul(a.Y-b.Y, m.yScale))
}

// originalDistance returns the distance from the point p2 to the point p1 before the movements.
func (m *interp) originalDistance(z1 *zone, p1 int, z2 *zone, p2 int) int64 {
	if m.gep[0] == 0 || m.gep[1] == 0 {
		return m.dual.distance(&z1.org[p1], &z2.org[p2])
	}
	return m.scaledDistance(&z1.orus[p1], &z2.orus[p2])
}

// intersect moves a point to the intersection of two lines (ISECT).
func (m *interp) intersect(a []int64) {
	p := int(uint16(a[0]))
	a0, a1, b0, b1 := int(uint16(a[1])), int(uint16(a[2])), int(uint16(a[3])), int(uint16(a[4]))
	za, zb, z := m.zp[1].cur, m.zp[0].cur, m.zp[2]
	if max(a0, a1) >= len(za) || max(b0, b1) >= len(zb) || p >= len(z.cur) {
		return
	}
	db, da, d := zb[b1].Sub(zb[b0]), za[a1].Sub(za[a0]), zb[b0].Sub(za[a0])
	discriminant := fixed.MulDiv(da.X, -db.Y, 64) + fixed.MulDiv(da.Y, db.X, 64)
	dot := fixed.MulDiv(da.X, db.X, 64) + fixed.MulDiv(da.Y, db.Y, 64)
	// Lines with an angle of less than 3 degrees have no usable intersection.
	if 19*fixed.Abs(discriminant) > fixed.Abs(dot) {
		val := fixed.MulDiv(d.X, -db.Y, 64) + fixed.MulDiv(d.Y, db.X, 64)
		z.cur[p] = za[a0].Add(fixed.Vector{X: fixed.MulDiv(val, da.X, discriminant), Y: fixed.MulDiv(val, da.Y, discriminant)})
	} else {
		sum := za[a0].Add(za[a1]).Add(zb[b0]).Add(zb[b1])
		z.cur[p] = fixed.Vector{X: sum.X / 4, Y: sum.Y / 4}
	}
	z.tags[p] |= touchX | touchY
}

// touchPoint rounds the position of a point and makes it a reference point (MDAP).
func (m *interp) touchPoint(p int) {
	z := m.zp[0]
	if p >= len(z.cur) {
		return
	}
	distance := int64(0)
	if m.opcode&1 != 0 {
		position := m.proj.project(z.cur[p].X, z.cur[p].Y)
		distance = m.roundDistance(position) - position
	}
	m.movePoint(z, p, distance)
	m.rp[0], m.rp[1] = p, p
}

// moveStackIndirect moves a point to a distance from the reference point (MSIRP).
func (m *interp) moveStackIndirect(p int, distance int64) {
	z, base, rp := m.zp[1], m.zp[0], m.rp[0]
	if p >= len(z.cur) || rp >= len(base.cur) {
		return
	}
	if m.gep[1] == 0 {
		z.org[p] = base.org[rp].Add(fixed.Vector{X: fixed.Mul(distance, m.move.X), Y: fixed.Mul(distance, m.move.Y)})
		z.cur[p] = z.org[p]
	}
	m.movePoint(z, p, distance-m.proj.distance(&z.cur[p], &base.cur[rp]))
	m.rp[1], m.rp[2] = rp, p
	if m.opcode&1 != 0 {
		m.rp[0] = p
	}
}

// moveIndirectAbsolute moves a point to the position of a control value (MIAP).
func (m *interp) moveIndirectAbsolute(p int, entry int64) {
	z := m.zp[0]
	if p < len(z.cur) && uint64(entry) < uint64(len(m.cvt)) {
		distance := m.readCVT(entry)
		if m.gep[0] == 0 {
			z.org[p] = fixed.Vector{X: mul14(distance, m.free.x), Y: mul14(distance, m.free.y)}
			z.cur[p] = z.org[p]
		}
		position := m.proj.project(z.cur[p].X, z.cur[p].Y)
		if m.opcode&1 != 0 {
			if fixed.Abs(distance-position) > m.cvtCutIn {
				distance = position
			}
			distance = m.roundDistance(distance)
		}
		m.movePoint(z, p, distance-position)
	}
	m.rp[0], m.rp[1] = p, p
}

// keepMinimum makes a distance not smaller than the minimum distance.
//
// Parameters:
//   - distance: the distance.
//   - original: the distance that gives the sign.
func (m *interp) keepMinimum(distance, original int64) int64 {
	if original >= 0 {
		return max(distance, m.minDistance)
	}
	return min(distance, -m.minDistance)
}

// finishRelative sets the reference points after the instructions MDRP and MIRP.
func (m *interp) finishRelative(p int) {
	m.rp[1], m.rp[2] = m.rp[0], p
	if m.opcode&16 != 0 {
		m.rp[0] = p
	}
}

// moveDirectRelative keeps the original distance between a point and the reference point (MDRP).
func (m *interp) moveDirectRelative(p int) {
	z, base, rp := m.zp[1], m.zp[0], m.rp[0]
	if p < len(z.cur) && rp < len(base.cur) {
		original := m.originalDistance(z, p, base, rp)
		if m.singleCutIn > 0 && original < m.singleValue+m.singleCutIn && original > m.singleValue-m.singleCutIn {
			if original >= 0 {
				original = m.singleValue
			} else {
				original = -m.singleValue
			}
		}
		distance := original
		if m.opcode&4 != 0 {
			distance = m.roundDistance(original)
		}
		if m.opcode&8 != 0 {
			distance = m.keepMinimum(distance, original)
		}
		m.movePoint(z, p, distance-m.proj.distance(&z.cur[p], &base.cur[rp]))
	}
	m.finishRelative(p)
}

// moveIndirectRelative moves a point to a distance from the reference point that a control value gives (MIRP).
//
// Parameters:
//   - p: the point.
//   - entry: the index of the control value plus 1. The value 0 gives the distance 0.
func (m *interp) moveIndirectRelative(p int, entry int64) {
	z, base, rp := m.zp[1], m.zp[0], m.rp[0]
	if p >= len(z.cur) || rp >= len(base.cur) || uint64(entry) > uint64(len(m.cvt)) {
		m.finishRelative(p)
		return
	}
	value := int64(0)
	if entry != 0 {
		value = m.readCVT(entry - 1)
	}
	if fixed.Abs(value-m.singleValue) < m.singleCutIn {
		if value >= 0 {
			value = m.singleValue
		} else {
			value = -m.singleValue
		}
	}
	if m.gep[1] == 0 {
		z.org[p] = base.org[rp].Add(fixed.Vector{X: mul14(value, m.free.x), Y: mul14(value, m.free.y)})
		z.cur[p] = z.org[p]
	}
	original := m.dual.distance(&z.org[p], &base.org[rp])
	current := m.proj.distance(&z.cur[p], &base.cur[rp])
	if m.autoFlip && original^value < 0 {
		value = -value
	}
	if m.opcode&4 != 0 {
		if m.gep[0] == m.gep[1] && fixed.Abs(value-original) > m.cvtCutIn {
			value = original
		}
		value = m.roundDistance(value)
	}
	if m.opcode&8 != 0 {
		value = m.keepMinimum(value, original)
	}
	m.movePoint(z, p, value-current)
	m.finishRelative(p)
}

// referenceShift returns the movement of the reference point for the instructions SHP, SHC and SHZ.
//
// The results are the distance, the zone and the index of the reference point, and false if the point does not exist.
func (m *interp) referenceShift() (dx, dy int64, z *zone, rp int, ok bool) {
	z, rp = m.zp[1], m.rp[2]
	if m.opcode&1 != 0 {
		z, rp = m.zp[0], m.rp[1]
	}
	if rp >= len(z.cur) {
		return 0, 0, z, 0, false
	}
	d := m.proj.distance(&z.cur[rp], &z.org[rp])
	return fixed.Mul(d, m.move.X), fixed.Mul(d, m.move.Y), z, rp, true
}

// shiftPoints moves points by the movement of the reference point (SHP).
func (m *interp) shiftPoints() {
	dx, dy, _, _, ok := m.referenceShift()
	if !ok && int64(m.newTop) >= m.loop {
		m.newTop -= int(m.loop)
		return
	}
	m.popPoints(func(p int) {
		if p < len(m.zp[2].cur) {
			m.shiftPoint(p, dx, dy, true)
		}
	})
}

// shiftRange moves a range of points by the movement of the reference point.
//
// Parameters:
//   - first, limit: the first point, and the point after the last point.
//   - touch: mark the points as moved.
func (m *interp) shiftRange(first, limit int, touch bool) {
	dx, dy, z, rp, ok := m.referenceShift()
	if !ok {
		return
	}
	for p := first; p < min(limit, len(m.zp[2].cur)); p++ {
		if z != m.zp[2] || rp != p {
			m.shiftPoint(p, dx, dy, touch)
		}
	}
}

// shiftContour moves a contour by the movement of the reference point (SHC).
func (m *interp) shiftContour(contour int) {
	z := m.zp[2]
	if m.gep[2] == 0 {
		if contour == 0 {
			m.shiftRange(0, len(z.cur), true)
		}
		return
	}
	if contour >= len(z.contours) {
		return
	}
	first := 0
	if contour > 0 {
		first = z.contourEnd(contour-1) + 1
	}
	m.shiftRange(first, z.contourEnd(contour)+1, true)
}

// shiftZone moves all points of a zone by the movement of the reference point (SHZ).
func (m *interp) shiftZone(n uint32) {
	z := m.zp[2]
	limit := 0
	switch {
	case n > 1:
		return
	case m.gep[2] == 0:
		limit = len(z.cur)
	case len(z.contours) > 0:
		limit = z.contourEnd(len(z.contours)-1) + 1
	}
	m.shiftRange(0, limit, false)
}

// deltaAllowed tells if an exception instruction can move a point although horizontal movements have no effect.
func (m *interp) deltaAllowed(z *zone, p int) bool {
	return m.keep != keepAll && (m.composite && m.free.y != 0 || z.tags[p]&touchY != 0)
}

// shiftPixels moves points by a distance (SHPIX).
func (m *interp) shiftPixels(distance int64) {
	twilight := m.gep[0] == 0 || m.gep[1] == 0 || m.gep[2] == 0
	dx, dy := mul14(distance, m.free.x), mul14(distance, m.free.y)
	m.popPoints(func(p int) {
		switch {
		case p >= len(m.zp[2].cur):
		case m.keep == 0:
			m.shiftPoint(p, dx, dy, true)
		case twilight || m.deltaAllowed(m.zp[2], p):
			m.shiftPoint(p, 0, dy, true)
		}
	})
}

// exceptions calls f for the arguments of a DELTA instruction that are for the current size.
//
// Parameters:
//   - count: the number of arguments.
//   - base: the difference between the size and the base size for the argument 0.
//   - f: receives the point or the index, and the distance.
func (m *interp) exceptions(count, base int64, f func(target, delta int64)) {
	if count < 0 || count > int64(m.newTop/2) {
		count = int64(m.newTop / 2)
	}
	m.newTop -= int(2 * count)
	size := m.currentPPEM() - m.deltaBase - base
	if size&^15 != 0 {
		return
	}
	for i := m.args - 1; count > 0; count-- {
		target, argument := m.stack[i], m.stack[i-1]
		i -= 2
		if argument&0xF0 != size<<4 {
			continue
		}
		steps := argument&15 - 8
		if steps >= 0 {
			steps++
		}
		f(target, steps<<(6-m.deltaShift))
	}
}

// deltaPoints moves points at some sizes (DELTAP).
//
// Parameters:
//   - count: the number of arguments.
//   - base: the difference between the size and the base size for the argument 0.
func (m *interp) deltaPoints(count, base int64) {
	m.exceptions(count, base, func(target, delta int64) {
		z, p := m.zp[0], int(uint16(target))
		if p < len(z.cur) && (m.keep == 0 || m.deltaAllowed(z, p)) {
			m.movePoint(z, p, delta)
		}
	})
}

// interpolatePoints moves points so that their relative positions between two reference points do not change (IP).
func (m *interp) interpolatePoints() {
	z0, z1, z2 := m.zp[0], m.zp[1], m.zp[2]
	rp1, rp2 := m.rp[1], m.rp[2]
	if rp1 >= len(z0.cur) {
		m.popPoints(func(int) {})
		return
	}
	twilight := m.gep[0] == 0 || m.gep[1] == 0 || m.gep[2] == 0
	original := func(z *zone, p int) int64 {
		switch {
		case twilight:
			return m.dual.distance(&z.org[p], &z0.org[rp1])
		case m.xScale == m.yScale:
			return m.dual.distance(&z.orus[p], &z0.orus[rp1])
		}
		return m.scaledDistance(&z.orus[p], &z0.orus[rp1])
	}
	base := z0.cur[rp1]
	var oldRange, newRange int64
	if rp2 < len(z1.cur) {
		oldRange, newRange = original(z1, rp2), m.proj.distance(&z1.cur[rp2], &base)
	}
	m.popPoints(func(p int) {
		if p >= len(z2.cur) {
			return
		}
		distance := original(z2, p)
		if distance != 0 && oldRange != 0 {
			distance = fixed.MulDiv(distance, newRange, oldRange)
		}
		m.movePoint(z2, p, distance-m.proj.distance(&z2.cur[p], &z0.cur[rp1]))
	})
}

// axis selects the horizontal or the vertical coordinate of a point.
func axis(v *fixed.Vector, horizontal bool) *int64 {
	if horizontal {
		return &v.X
	}
	return &v.Y
}

// interpolateUntouched moves the points that no instruction moved (IUP).
//
// Parameters:
//   - horizontal: move the points in the horizontal direction.
func (m *interp) interpolateUntouched(horizontal bool) {
	if m.keep == keepAll {
		return
	}
	if m.keep != 0 {
		m.keep |= 1 << (m.opcode & 1)
	}
	z := &m.pts
	mask := byte(touchY)
	if horizontal {
		mask = touchX
	}
	point := 0
	for contour := range z.contours {
		first, last := point, z.contourEnd(contour)
		if last < 0 || last >= len(z.cur) {
			last = len(z.cur) - 1
		}
		for point <= last && z.tags[point]&mask == 0 {
			point++
		}
		if point > last {
			continue
		}
		firstTouched, touched := point, point
		for point++; point <= last; point++ {
			if z.tags[point]&mask != 0 {
				z.interpolate(horizontal, touched+1, point-1, touched, point)
				touched = point
			}
		}
		if touched == firstTouched {
			z.shift(horizontal, first, last, touched)
			continue
		}
		z.interpolate(horizontal, touched+1, last, touched, firstTouched)
		z.interpolate(horizontal, first, firstTouched-1, touched, firstTouched)
	}
}

// shift moves the points from first to last by the movement of the point p.
func (z *zone) shift(horizontal bool, first, last, p int) {
	d := *axis(&z.cur[p], horizontal) - *axis(&z.org[p], horizontal)
	if d == 0 {
		return
	}
	for i := first; i <= last; i++ {
		if i != p {
			*axis(&z.cur[i], horizontal) += d
		}
	}
}

// interpolate moves the points from first to last with the movements of two other points.
//
// Parameters:
//   - horizontal: move the points in the horizontal direction.
//   - first, last: the points to move.
//   - ref1, ref2: the points that already moved.
func (z *zone) interpolate(horizontal bool, first, last, ref1, ref2 int) {
	if first > last {
		return
	}
	orus1, orus2 := *axis(&z.orus[ref1], horizontal), *axis(&z.orus[ref2], horizontal)
	if orus1 > orus2 {
		orus1, orus2 = orus2, orus1
		ref1, ref2 = ref2, ref1
	}
	org1, org2 := *axis(&z.org[ref1], horizontal), *axis(&z.org[ref2], horizontal)
	cur1, cur2 := *axis(&z.cur[ref1], horizontal), *axis(&z.cur[ref2], horizontal)
	flat := cur1 == cur2 || orus1 == orus2
	scale := int64(0)
	if !flat {
		scale = fixed.Div(cur2-cur1, orus2-orus1)
	}
	for i := first; i <= last; i++ {
		x := *axis(&z.org[i], horizontal)
		switch {
		case x <= org1:
			x += cur1 - org1
		case x >= org2:
			x += cur2 - org2
		case flat:
			x = cur1
		default:
			x = cur1 + fixed.Mul(*axis(&z.orus[i], horizontal)-orus1, scale)
		}
		*axis(&z.cur[i], horizontal) = x
	}
}
