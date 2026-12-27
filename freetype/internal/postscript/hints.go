// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Copyright 2007-2014 Adobe Systems Incorporated.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/psaux/pshints.c of FreeType 2.14.3.

package postscript

// These bits tell the type of a hint.
const (
	ghostBottom = 1 << iota // a single bottom edge
	ghostTop                // a single top edge
	pairBottom              // the bottom edge of a stem
	pairTop                 // the top edge of a stem
	locked                  // the position in pixels is final
	synthetic               // the hint is not from the program
)

const (
	maxHints = 96           // the maximum number of stems in a glyph
	maxEdges = 2 * maxHints // the maximum number of edges in a hintMap
)

// hint is a horizontal edge.
type hint struct {
	flags int
	index int   // the stem that has the edge
	cs    int32 // the position in font units
	ds    int32 // the position in pixels
	scale int32 // the scale from this edge to the next edge
}

func (h *hint) valid() bool    { return h.flags != 0 }
func (h *hint) isPair() bool   { return h.flags&(pairBottom|pairTop) != 0 }
func (h *hint) isTop() bool    { return h.flags&(pairTop|ghostTop) != 0 }
func (h *hint) isBottom() bool { return h.flags&(pairBottom|ghostBottom) != 0 }
func (h *hint) isLocked() bool { return h.flags&locked != 0 }

// stem is a horizontal stem from the program of a glyph.
type stem struct {
	min, max           int32 // in font units
	minPixel, maxPixel int32 // the position in pixels, if used is true
	used               bool
}

// edges returns the two edges of the stem. An edge that does not exist has no flags.
//
// Parameters:
//   - index: the index of the stem.
//   - origin: the distance of the stem from its position in the program.
//   - scale: the scale from font units to pixels.
func (s *stem) edges(index int, origin, scale int32) (bottom, top hint) {
	switch width := s.max - s.min; {
	case width == toFixed(-21):
		bottom = hint{flags: ghostBottom, cs: s.max}
	case width == toFixed(-20):
		top = hint{flags: ghostTop, cs: s.min}
	case width < 0:
		bottom, top = hint{flags: pairBottom, cs: s.max}, hint{flags: pairTop, cs: s.min}
	default:
		bottom, top = hint{flags: pairBottom, cs: s.min}, hint{flags: pairTop, cs: s.max}
	}
	place := func(h *hint, pixel int32) {
		h.cs += origin
		h.scale, h.index = scale, index
		if h.valid() && s.used {
			h.ds = pixel
			h.flags |= locked
		} else {
			h.ds = mul(h.cs, scale)
		}
	}
	place(&bottom, s.minPixel)
	place(&top, s.maxPixel)
	return bottom, top
}

// hintMask selects the stems that are active.
type hintMask struct {
	valid   bool
	changed bool // the hintMap is not up to date
	count   int  // the number of stems
	bits    [(maxHints + 7) / 8]byte
}

// setCount sets the number of stems. The result is false if the number is not usable.
func (m *hintMask) setCount(n int) bool {
	if n > maxHints {
		return false
	}
	m.count, m.valid, m.changed = n, true, true
	return true
}

// setAll makes all n stems active. The result is false if there are too many stems.
func (m *hintMask) setAll(n int) bool {
	if !m.setCount(n) {
		return false
	}
	for i := range (n + 7) / 8 {
		m.bits[i] = 0xFF
	}
	return true
}

// has tells if stem i is active.
func (m *hintMask) has(i int) bool { return m.bits[i>>3]&(0x80>>(i&7)) != 0 }

// remove makes stem i inactive.
func (m *hintMask) remove(i int) { m.bits[i>>3] &^= 0x80 >> (i & 7) }

// hintMap converts vertical positions from font units to pixels. The positions between two edges have their own scale.
type hintMap struct {
	valid, hinted bool
	scale         int32
	edges         []hint
	last          int // the index of the edge from the last conversion
}

// reset removes the edges.
//
// Parameters:
//   - hinted: use the edges.
//   - scale: the scale outside the edges.
func (m *hintMap) reset(hinted bool, scale int32) {
	*m = hintMap{hinted: hinted, scale: scale, edges: m.edges[:0]}
}

// copyFrom copies the contents of the hintMap from.
func (m *hintMap) copyFrom(from *hintMap) {
	edges := append(m.edges[:0], from.edges...)
	*m = *from
	m.edges = edges
}

// pixel converts the position y to pixels.
func (m *hintMap) pixel(y int32) int32 {
	e := m.edges
	if len(e) == 0 || !m.hinted {
		return mul(y, m.scale)
	}
	i := m.last
	for i < len(e)-1 && y >= e[i+1].cs {
		i++
	}
	for i > 0 && y < e[i].cs {
		i--
	}
	m.last = i
	scale := e[i].scale
	if y < e[i].cs {
		scale = m.scale
	}
	return mul(y-e[i].cs, scale) + e[i].ds
}

// insert adds the edges of a stem. It does nothing if they are in conflict with the edges that are already in the map.
//
// Parameters:
//   - initial: the map that gives the approximate position of the stem.
//   - bottom, top: the edges. One of them can be invalid.
func (m *hintMap) insert(initial *hintMap, bottom, top *hint) {
	first, second := bottom, top
	isPair := bottom.valid() && top.valid()
	if !bottom.valid() {
		first = top
	}
	if isPair && top.cs < bottom.cs {
		return
	}
	at := 0
	for at < len(m.edges) && m.edges[at].cs < first.cs {
		at++
	}
	if at < len(m.edges) {
		next := &m.edges[at]
		if next.cs == first.cs || isPair && next.cs <= second.cs || next.flags&pairTop != 0 {
			return
		}
	}

	if initial.valid && !first.isLocked() {
		if isPair {
			middle := initial.pixel(first.cs + (second.cs-first.cs)/2)
			half := mul((second.cs-first.cs)/2, m.scale)
			first.ds, second.ds = middle-half, middle+half
		} else {
			first.ds = initial.pixel(first.cs)
		}
	}

	if at > 0 && first.ds < m.edges[at-1].ds {
		return
	}
	highest, count := first, 1
	if isPair {
		highest, count = second, 2
	}
	if at < len(m.edges) && highest.ds > m.edges[at].ds || len(m.edges)+count > maxEdges {
		return
	}
	m.edges = append(m.edges, hint{}, hint{})[:len(m.edges)+count]
	copy(m.edges[at+count:], m.edges[at:])
	m.edges[at] = *first
	if isPair {
		m.edges[at+1] = *second
	}
}

// hintMove is a possible later move of an edge.
type hintMove struct {
	edge int
	up   int32
}

// fraction returns the part of x after the binary point.
func fraction(x int32) int32 { return x & 0xFFFF }

// bestMove finds the shortest move that brings an edge of a stem to a full pixel.
//
// Parameters:
//   - i, j: the indexes of the two edges of the stem. They are equal for a single edge.
//
// The value up is not 0 if a move up is better, but only possible if the next edge moves too.
func (m *hintMap) bestMove(i, j int) (move, up int32) {
	low, high := m.edges[i].ds, m.edges[j].ds
	toNext := func(f int32) int32 {
		if f == 0 {
			return 0
		}
		return one - f
	}
	moveUp := min(toNext(fraction(low)), toNext(fraction(high)))
	moveDown := max(-fraction(low), -fraction(high))
	roomAbove := j >= len(m.edges)-1 || m.edges[j+1].ds >= high+moveUp+minCounter
	roomBelow := i == 0 || m.edges[i-1].ds <= low+moveDown-minCounter
	save := false
	switch {
	case roomAbove && roomBelow:
		move = moveUp
		if -moveDown < moveUp {
			move = moveDown
		}
	case roomAbove:
		move = moveUp
	case roomBelow:
		move, save = moveDown, moveUp < -moveDown
	default:
		save = true
	}
	if save && j < len(m.edges)-1 && !m.edges[j+1].isLocked() {
		up = moveUp - move
	}
	return move, up
}

// setScale calculates the scale between the edge i and the previous edge.
func (m *hintMap) setScale(i int) {
	if i == 0 {
		return
	}
	a, b := &m.edges[i-1], &m.edges[i]
	if a.cs != b.cs {
		a.scale = div(b.ds-a.ds, b.cs-a.cs)
	}
}

// adjust moves the stems to full pixels.
func (m *hintMap) adjust(moves []hintMove) []hintMove {
	moves = moves[:0]
	for i := 0; i < len(m.edges); i++ {
		j := i
		if m.edges[i].isPair() {
			j = min(i+1, len(m.edges)-1)
		}
		if !m.edges[i].isLocked() {
			move, up := m.bestMove(i, j)
			if up != 0 {
				moves = append(moves, hintMove{j, up})
			}
			m.edges[i].ds += move
			if j != i {
				m.edges[j].ds += move
			}
		}
		m.setScale(i)
		if j != i {
			m.setScale(j)
		}
		i = j
	}
	// Move the edges up that now have sufficient space.
	for k := len(moves) - 1; k >= 0; k-- {
		j, up := moves[k].edge, moves[k].up
		if m.edges[j+1].ds >= m.edges[j].ds+up+minCounter {
			m.edges[j].ds += up
			if m.edges[j].isPair() {
				m.edges[j-1].ds += up
			}
		}
	}
	return moves
}

// hints has the stems of a glyph and the maps that they make.
type hints struct {
	blues            *blues
	stems            []stem
	vertical         int // the number of vertical stems. Only the mask uses it.
	mask             hintMask
	origin           int32 // the vertical position of the glyph, if it is a part of a different glyph
	initial, current hintMap
	first            hintMap // the map at the start of the contour
	moves            []hintMove
	needed           bool // too many stems are an error
	tooMany          bool // the error occurred
}

// reset prepares the hints for a new glyph.
//
// Parameters:
//   - b: the zones of the font.
//   - hinted: move the stems.
//   - origin: the vertical position of the glyph.
//   - needed: too many stems are an error.
func (h *hints) reset(b *blues, hinted bool, origin int32, needed bool) {
	h.blues, h.origin, h.needed, h.tooMany = b, origin, needed, false
	h.clear()
	for _, m := range []*hintMap{&h.initial, &h.current, &h.first} {
		m.reset(hinted, b.scale)
	}
}

// clear removes the stems.
func (h *hints) clear() { h.stems, h.vertical, h.mask = h.stems[:0], 0, hintMask{} }

// addStem adds the horizontal stem from min to max.
func (h *hints) addStem(min, max int32) { h.stems = append(h.stems, stem{min: min, max: max}) }

// update makes the current map from the active stems.
func (h *hints) update() { h.build(&h.current, &h.mask, h.origin, false) }

// build makes a map from the stems.
//
// Parameters:
//   - m: receives the edges.
//   - mask: selects the stems.
//   - origin: the vertical position of the stems.
//   - initial: make the first map, which has only the stems in the zones of the font.
func (h *hints) build(m *hintMap, mask *hintMask, origin int32, initial bool) {
	if !initial && !h.initial.valid {
		h.build(&h.initial, &hintMask{}, origin, true)
	}
	if !mask.valid && !mask.setAll(len(h.stems)+h.vertical) {
		if h.needed {
			h.tooMany = true
		} else {
			m.hinted = false
		}
		return
	}
	m.edges, m.last = m.edges[:0], 0
	if len(h.stems) > mask.count {
		return
	}
	rest := *mask
	if h.blues.hasEmBox {
		bottom, top := h.blues.emBottom, h.blues.emTop
		m.insert(&h.initial, &bottom, &hint{})
		m.insert(&h.initial, &hint{}, &top)
	}
	for i := range h.stems {
		if !rest.has(i) {
			continue
		}
		bottom, top := h.stems[i].edges(i, origin, m.scale)
		if bottom.isLocked() || top.isLocked() || h.blues.capture(&bottom, &top) {
			m.insert(&h.initial, &bottom, &top)
			rest.remove(i)
		}
	}
	if initial {
		if n := len(m.edges); n == 0 || m.edges[0].cs > 0 || m.edges[n-1].cs < 0 {
			// The base line does not move.
			m.insert(&h.initial, &hint{flags: ghostBottom | locked | synthetic, scale: m.scale}, &hint{})
		}
	} else {
		for i := range h.stems {
			if rest.has(i) {
				bottom, top := h.stems[i].edges(i, origin, m.scale)
				m.insert(&h.initial, &bottom, &top)
			}
		}
	}
	h.moves = m.adjust(h.moves)
	if !initial {
		for i := range m.edges {
			e := &m.edges[i]
			if e.flags&synthetic != 0 {
				continue
			}
			s := &h.stems[e.index]
			s.used = true
			if e.isTop() {
				s.maxPixel = e.ds
			} else {
				s.minPixel = e.ds
			}
		}
	}
	m.valid, mask.changed = true, false
}

// element is a line or a curve in font units.
type element struct {
	isCurve    bool
	p1, p2, p3 point // the last point of a line is p1
}

// path applies the hints to the lines and the curves of a glyph. A new map can start at the end of an element, so the
// path keeps one element until the next element is available.
type path struct {
	*hints
	builder
	scaleX      int32
	start       point // in font units
	current     point // in font units
	pixel       point // the current point in pixels
	waiting     element
	hasWaiting  bool
	movePending bool // the contour has no elements
	isOpen      bool
	isClosing   bool
}

// place returns the position of a point in pixels.
func (p *path) place(m *hintMap, q point) point { return point{mul(p.scaleX, q.x), m.pixel(q.y)} }

// lineToPixel adds a line to the outline, if it has a length.
func (p *path) lineToPixel(to point) {
	if to == p.pixel {
		return
	}
	p.builder.start(p.pixel)
	p.add(to, 1)
	p.pixel = to
}

// flush adds the element that waits.
//
// Parameters:
//   - closing: the element is the last one of the contour.
func (p *path) flush(closing bool) {
	if e := &p.waiting; e.isCurve {
		p.builder.start(p.pixel)
		p.add(p.place(&p.hints.current, e.p1), 2)
		p.add(p.place(&p.hints.current, e.p2), 2)
		p.pixel = p.place(&p.hints.current, e.p3)
		p.add(p.pixel, 1)
	} else if closing {
		p.lineToPixel(p.place(&p.first, e.p1))
	} else {
		p.lineToPixel(p.place(&p.hints.current, e.p1))
	}
	if closing {
		p.lineToPixel(p.place(&p.first, p.start))
	}
}

// append adds an element after the element that waits.
func (p *path) append(e element) {
	if p.movePending {
		from := p.current
		if !p.hints.current.valid {
			p.moveTo(p.start)
		}
		p.builder.close()
		p.pixel = p.place(&p.hints.current, from)
		p.movePending, p.isOpen = false, true
	}
	if p.hasWaiting {
		p.flush(false)
	}
	p.waiting, p.hasWaiting = e, true
}

// moveTo starts a contour.
func (p *path) moveTo(to point) {
	p.closePath()
	p.current, p.start = to, to
	p.movePending = true
	if !p.hints.current.valid || p.mask.changed {
		p.update()
	}
	p.first.copyFrom(&p.hints.current)
}

// lineTo adds a line.
func (p *path) lineTo(to point) {
	newMap := p.mask.changed && !p.isClosing
	if p.current == to && !newMap {
		return
	}
	p.append(element{p1: to})
	if newMap {
		p.update()
	}
	p.current = to
}

// curveTo adds a curve of the third degree.
func (p *path) curveTo(p1, p2, p3 point) {
	p.append(element{true, p1, p2, p3})
	if p.mask.changed {
		p.update()
	}
	p.current = p3
}

// closePath closes the contour with a line to its start.
func (p *path) closePath() {
	if !p.isOpen {
		return
	}
	p.isClosing = true
	p.lineTo(p.start)
	if p.hasWaiting {
		p.flush(true)
	}
	p.movePending, p.isOpen, p.isClosing, p.hasWaiting = true, false, false, false
}
