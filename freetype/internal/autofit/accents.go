// Copyright (C) 2003-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/autofit/aflatin.c and src/autofit/afadjust.c of FreeType 2.14.3.

package autofit

import "github.com/avsuite-go/imagelibs/freetype/internal/fixed"

// accentFlags tells how to move the accents of a glyph. The flag for the bottom is the flag for the top, shifted by
// one bit.
type accentFlags uint32

const (
	accentOuter        accentFlags = 0x1    // move the last contour
	accentInner        accentFlags = 0x4    // move the last contour but one
	accentOuterTilde   accentFlags = 0x10   // the last contour is a tilde
	accentInnerTilde   accentFlags = 0x40   // the last contour but one is a tilde
	accentNoCapital    accentFlags = 0x100  // the accent of a capital letter does not use the zones
	accentNoSmall      accentFlags = 0x400  // the accent of a small letter does not use the zones
	accentAnyHeight    accentFlags = 0x1000 // this flag has no bottom part
	accentAllTildes    accentFlags = 0xF0
	unlimited                      = 1 << 40
	minAccentDistance              = 64
	centerAccentHeight             = 3 * 64
)

// side is the top or the bottom of a glyph.
type side int64

const (
	top    side = 1
	bottom side = -1
)

// has tells if a flag is set for a side.
func (f accentFlags) has(s side, flag accentFlags) bool {
	if s == bottom {
		flag <<= 1
	}
	return f&flag != 0
}

// extent returns the vertical extent of a contour. For the bottom, the values are negative. Thus near is always
// smaller than far, and far is the end of the contour that is away from the letter.
func (h *hints) extent(s side, contour int) (near, far int64) {
	if s == top {
		return h.minY[contour], h.maxY[contour]
	}
	return -h.maxY[contour], -h.minY[contour]
}

// findExtents calculates the vertical extents of all contours.
func (h *hints) findExtents() {
	h.minY, h.maxY = h.minY[:0], h.maxY[:0]
	for _, first := range h.contours {
		low, high := int64(unlimited), int64(-unlimited)
		if h.points[h.points[first].next].next != first {
			h.eachPoint(first, func(p *point) { low, high = min(low, p.y), max(high, p.y) })
		}
		h.minY, h.maxY = append(h.minY, low), append(h.maxY, high)
	}
}

// eachPoint calls f for all points of a contour. The first point is the last.
func (h *hints) eachPoint(first int, f func(p *point)) {
	for i := h.points[first].next; ; i = h.points[i].next {
		f(&h.points[i])
		if i == first {
			return
		}
	}
}

// outerContour returns the contour that is the most far from the letter.
func (h *hints) outerContour(s side) int {
	best, bestNear, bestFar := 0, int64(unlimited), int64(-unlimited)
	for i := range h.contours {
		if near, far := h.extent(s, i); far > bestFar || far == bestFar && near > bestNear {
			best, bestNear, bestFar = i, near, far
		}
	}
	return best
}

// innerContour returns the contour before the outer contour.
func (h *hints) innerContour(s side) int {
	if len(h.contours) < 3 {
		return 0
	}
	outer := h.outerContour(s)
	outerNear, _ := h.extent(s, outer)
	best, bestFar := 0, int64(-unlimited)
	for i := range h.contours {
		if near, far := h.extent(s, i); i != outer && far > bestFar && near < outerNear {
			best, bestFar = i, far
		}
	}
	return best
}

// moveContour moves all points of a contour.
func (h *hints) moveContour(first int, delta int64) {
	h.eachPoint(first, func(p *point) { p.y += delta })
}

// moveOutward moves the contours after a position away from the letter.
func (h *hints) moveOutward(s side, limit, delta int64) {
	for i, first := range h.contours {
		if near, far := h.extent(s, i); near < far && near > limit {
			h.moveContour(first, int64(s)*delta)
		}
	}
}

// ignoreContours removes the contours at a side from the search for segments.
//
// Parameters:
//   - s: the side.
//   - contour: the first contour at this side.
func (h *hints) ignoreContours(s side, contour int) {
	limit := h.minY[contour]
	for i, first := range h.contours {
		if h.minY[i] < h.maxY[i] && (s == top && h.minY[i] >= limit || s == bottom && h.maxY[i] <= limit) {
			h.eachPoint(first, func(p *point) {
				p.flags |= pointIgnore
				if p.flags&pointControl == 0 {
					p.flags |= pointTouchY
				}
			})
		}
	}
}

// prepareTildes makes the tildes of a glyph large enough to be visible, and puts them on the pixels.
func (h *hints) prepareTildes(flags accentFlags) {
	if flags&accentAllTildes == 0 {
		return
	}
	h.findExtents()
	for _, s := range [...]side{top, bottom} {
		if flags.has(s, accentInnerTilde) {
			i := h.innerContour(s)
			offset := h.stretchTilde(s, i)
			offset += int64(s) * h.alignTilde(s, i)
			near, _ := h.extent(s, i)
			h.moveOutward(s, near, offset)
		}
	}
	for _, s := range [...]side{top, bottom} {
		if flags.has(s, accentOuterTilde) {
			i := h.outerContour(s)
			h.stretchTilde(s, i)
			h.alignTilde(s, i)
		}
	}
}

// isWave tells if a point is an extreme point inside a tilde.
func (h *hints) isWave(p *point, low, high int64) bool {
	prev, next := &h.points[p.prev], &h.points[p.next]
	return p.flags&pointControl == 0 && prev.flags&pointControl != 0 && next.flags&pointControl != 0 &&
		prev.y == p.y && next.y == p.y && p.y != low && p.y != high
}

// stretchTilde makes a tilde higher if its wave is smaller than one pixel. The result is the change of the height.
func (h *hints) stretchTilde(s side, contour int) int64 {
	first := h.contours[contour]
	low, high := h.minY[contour], h.maxY[contour]
	if low == high {
		return 0
	}
	height := high - low
	const none = -1
	thickness := int64(none)
	h.eachPoint(first, func(p *point) {
		if !h.isWave(p, low, high) {
			return
		}
		prev, next := &h.points[p.prev], &h.points[p.next]
		for prev.flags&pointControl != 0 {
			prev = &h.points[prev.prev]
		}
		for next.flags&pointControl != 0 {
			next = &h.points[next.next]
		}
		var size int64
		switch {
		case next.y > p.y && prev.y > p.y:
			size = p.y - low
		case next.y < p.y && prev.y < p.y:
			size = high - p.y
		default:
			return
		}
		if size >= height/8 && (thickness == none || size < thickness) {
			thickness = size
		}
	})
	h.ignoreContours(s, contour)
	target := max(thickness, 0) + 64
	if height >= target {
		return 0
	}
	fixedY := low
	if s == bottom {
		fixedY = high
	}
	h.eachPoint(first, func(p *point) { p.y = (p.y-fixedY)*target/height + fixedY })
	return target - height
}

// alignTilde moves a tilde to the pixels. The result is the movement.
func (h *hints) alignTilde(s side, contour int) int64 {
	first := h.contours[contour]
	low, high := h.points[first].y, h.points[first].y
	h.eachPoint(first, func(p *point) { low, high = min(low, p.y), max(high, p.y) })
	near := low
	if s == bottom {
		near = high
	}
	delta := fixed.PixRound(near) - near
	if height := high - low; height < centerAccentHeight {
		delta += int64(s) * ((fixed.PixRound(height) - height) / 2)
	}
	h.moveContour(first, delta)
	return delta
}

// letterZones returns the active zones at the top and at the bottom of a kind of letters. A zone can be nil.
//
// Parameters:
//   - topFlag, bottomFlag: the flags of the zones.
func (a *axisMetrics) letterZones(topFlag, bottomFlag uint8) (upper, lower *blueZone) {
	for i := len(a.blues) - 1; i >= 0; i-- {
		b := &a.blues[i]
		if b.active && b.has(topFlag) {
			upper = b
		}
		if b.active && b.has(bottomFlag) {
			lower = b
		}
	}
	return upper, lower
}

// accentLimit prevents that the accents use the zones of the letters.
//
// The result is the largest height of an accent that separateAccents moves.
func (h *hints) accentLimit(flags accentFlags) int64 {
	if flags == 0 {
		return 0
	}
	m := &h.metrics.axis[vertical]
	capitalTop, capitalBottom := m.letterZones(blueTop, blueBottom)
	smallTop, smallBottom := m.letterZones(blueXHeight, blueSmallBottom)
	limit := int64(0)
	hasCapital, hasSmall := capitalTop != nil && capitalBottom != nil, smallTop != nil && smallBottom != nil
	switch {
	case flags&accentAnyHeight != 0:
	case hasSmall:
		limit = 2 * (smallTop.shoot.cur - smallBottom.shoot.cur) / 3
	case hasCapital:
		limit = (capitalTop.shoot.cur - capitalBottom.shoot.cur) / 2
	default:
		limit = fixed.Mul(h.metrics.unitsPerEM*4/10, h.metrics.scale[vertical])
	}
	if hasCapital {
		h.ignoreZones(flags, accentNoCapital, capitalTop, capitalBottom)
	}
	if hasSmall {
		h.ignoreZones(flags, accentNoSmall, smallTop, smallBottom)
	}
	return limit
}

// ignoreZones marks the edges outside a letter so that they do not use the zones.
//
// Parameters:
//   - flags: the flags of the glyph.
//   - flag: the flag that selects a side.
//   - upper, lower: the zones of the letter.
func (h *hints) ignoreZones(flags, flag accentFlags, upper, lower *blueZone) {
	height := upper.shoot.cur - lower.shoot.cur
	for _, s := range [...]side{top, bottom} {
		if !flags.has(s, flag) {
			continue
		}
		limit := upper.shoot.cur + height/7 + 16
		if s == bottom {
			limit = lower.shoot.cur - height/7 - 16
		}
		edges := h.axis[vertical].edges
		for i := range edges {
			if e := &edges[i]; int64(s)*e.pos > int64(s)*limit {
				e.flags |= edgeNoBlue
			}
		}
	}
}

// separateAccents moves the accents so that they do not touch the letter.
//
// Parameters:
//   - flags: the flags of the glyph.
//   - limit: the largest height of an accent.
func (h *hints) separateAccents(flags accentFlags, limit int64) {
	const all = accentOuter | accentInner
	if flags&(all|all<<1) == 0 || len(h.contours) < 2 {
		return
	}
	h.findExtents()
	for _, s := range [...]side{top, bottom} {
		outer, inner := flags.has(s, accentOuter), flags.has(s, accentInner)
		if (outer || inner && len(h.contours) >= 3) && !h.separateAccent(s, flags, limit) {
			return
		}
	}
}

// separateAccent moves the accents at one side. The result is false if the glyph has no accent there.
func (h *hints) separateAccent(s side, flags accentFlags, limit int64) bool {
	outer, inner := flags.has(s, accentOuter), flags.has(s, accentInner)
	outerTilde, innerTilde := flags.has(s, accentOuterTilde), flags.has(s, accentInnerTilde)
	contour := 0
	if inner {
		contour = h.innerContour(s)
	} else {
		contour = h.outerContour(s)
	}
	near, far := h.extent(s, contour)
	height := far - near
	if !h.overlapsOthers(contour) || height > limit {
		return false
	}
	distance := int64(minAccentDistance)
	for i := range h.contours {
		if otherNear, otherFar := h.extent(s, i); i != contour && otherNear < near {
			distance = min(distance, near-otherFar)
		}
	}
	amount := minAccentDistance - distance
	centering := int64(0)
	if outerTilde || innerTilde {
		tilde := contour
		if !outer && !innerTilde {
			tilde = h.outerContour(s)
		}
		tildeNear, tildeFar := h.extent(s, tilde)
		position := near + amount
		if inner && outerTilde {
			position += height
		}
		if size := tildeFar - tildeNear; position%64 == 0 && size < centerAccentHeight {
			centering = (fixed.PixRound(size) - size) / 2
		}
	}
	total := amount
	if outer && outerTilde || inner && innerTilde {
		total += centering
	}
	if total != 0 && total >= -2 && (total <= 66 || amount <= 66) {
		start := near - height/8
		h.moveOutward(s, start, amount)
		if inner && outerTilde {
			h.moveOutward(s, start+height, centering)
		}
	}
	return true
}

// overlapsOthers tells if a contour has a horizontal overlap with the other contours.
func (h *hints) overlapsOthers(contour int) bool {
	low, high := int64(unlimited), int64(-unlimited)
	othersLow, othersHigh := low, high
	for i, first := range h.contours {
		if h.points[h.points[first].next].next == first {
			continue
		}
		h.eachPoint(first, func(p *point) {
			if i == contour {
				low, high = min(low, p.x), max(high, p.x)
			} else {
				othersLow, othersHigh = min(othersLow, p.x), max(othersHigh, p.x)
			}
		})
	}
	return low <= othersHigh && high >= othersLow
}
