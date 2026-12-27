// Copyright (c) 2002-2014, Universite catholique de Louvain (UCL), Belgium
// Copyright (c) 2002-2014, Professor Benoit Macq
// Copyright (c) 2001-2003, David Janssens
// Copyright (c) 2002-2003, Yannick Verschueren
// Copyright (c) 2003-2007, Francois-Olivier Devaux
// Copyright (c) 2003-2014, Antonin Descampe
// Copyright (c) 2005, Herve Drolon, FreeImage Team
// Copyright (c) 2006-2007, Parvatha Elangovan
// Use of this source code is governed by the BSD license in the LICENSE file.
//
// Ported from OpenJPEG 2.5.4: src/lib/openjp2/pi.c, pi.h

package openjpeg

import (
	"iter"
	"strings"
)

// Progression is the order of the packets in the code stream. The letters are layer,
// resolution, component and position. The last letter changes first.
type Progression uint8

// The progression orders.
const (
	LRCP Progression = iota
	RLCP
	RPCL
	PCRL
	CPRL
)

// String gives the 4 letters of the order.
func (p Progression) String() string {
	if p > CPRL {
		return "unknown"
	}
	return [...]string{"LRCP", "RLCP", "RPCL", "PCRL", "CPRL"}[p]
}

// byPosition tells if the order uses the position of the precincts on the reference
// grid, and not their numbers.
func (p Progression) byPosition() bool { return p >= RPCL }

// packetID identifies a packet.
type packetID struct{ comp, res, precinct, layer int }

// packetRange selects packets and their order.
type packetRange struct {
	order          Progression
	layer0, layer1 int
	res0, res1     int
	comp0, comp1   int
	precinct0      int
	precinct1      int  // Used only if limited is true.
	area           rect // Used only if limited is true.
	limited        bool // Use only some positions, for a tile-part.
}

// packetGrid has the positions of all the precincts of a tile.
type packetGrid struct {
	rect
	comps        []gridComponent
	maxPrecincts int // Largest number of precincts in a resolution.
	maxRes       int
	layers       int
	dx, dy       int // Smallest size of a precinct on the reference grid.
	// done is the number of layers that the iterator gave for each precinct. Many
	// ranges can contain the same packet, but only the first one uses it.
	done []uint16
}

// gridComponent has the precincts of one component.
type gridComponent struct {
	dx, dy int
	res    []precinctGrid
	rects  []rect // Position of each resolution.
}

// newPacketGrid collects the precincts of a tile.
//
// Parameters:
//   - f: the picture.
//   - params: the coding parameters of the tile.
//   - n: the tile number.
func newPacketGrid(f *frameHeader, params *tileParams, n int) *packetGrid {
	g := &packetGrid{rect: f.tileRect(n), layers: params.layers}
	g.dx, g.dy = 1<<31-1, 1<<31-1
	for i, info := range f.comps {
		cp := &params.comps[i]
		c := gridComponent{dx: info.dx, dy: info.dy}
		tc := g.rect.ceilDiv(info.dx, info.dy)
		for r := range cp.numRes {
			pos := tc.ceilDivPow2(cp.numRes - 1 - r)
			p := newPrecinctGrid(pos, cp.precW[r], cp.precH[r])
			c.res = append(c.res, p)
			c.rects = append(c.rects, pos)
			g.maxPrecincts = max(g.maxPrecincts, p.w*p.h)
		}
		dx, dy := c.precinctSize()
		g.dx, g.dy = smallest(g.dx, dx), smallest(g.dy, dy)
		g.maxRes = max(g.maxRes, cp.numRes)
		g.comps = append(g.comps, c)
	}
	return g
}

// numPackets gives the largest possible number of packets.
func (g *packetGrid) numPackets() int { return g.maxPrecincts * len(g.comps) * g.maxRes * g.layers }

// count gives the exact number of packets.
func (g *packetGrid) count() int {
	n := 0
	for i := range g.comps {
		for _, p := range g.comps[i].res {
			n += p.w * p.h * g.layers
		}
	}
	return n
}

// precinctSize gives the smallest size of the precincts of all resolutions on the
// reference grid. Sizes of 2^32 and more are ignored: the result is 0 if there is no
// smaller one.
func (c *gridComponent) precinctSize() (dx, dy int) {
	smaller := func(old, d, exp int) int {
		if exp >= 32 || d > (1<<32-1)>>uint(exp) {
			return old
		}
		if d <<= uint(exp); old == 0 || d < old {
			return d
		}
		return old
	}
	for r, p := range c.res {
		level := len(c.res) - 1 - r
		dx = smaller(dx, c.dx, p.expW+level)
		dy = smaller(dy, c.dy, p.expH+level)
	}
	return dx, dy
}

// at finds the precinct of a resolution that starts at a point of the reference grid.
//
// Parameters:
//   - comp, res: the component and the resolution.
//   - x, y: the point.
func (g *packetGrid) at(comp, res, x, y int) (precinct int, ok bool) {
	c := &g.comps[comp]
	p := &c.res[res]
	pos := c.rects[res]
	if p.w == 0 || p.h == 0 {
		return 0, false
	}
	level := uint(len(c.res) - 1 - res)
	// starts tells if a precinct starts at a coordinate. The first precinct starts at
	// the edge of the tile.
	starts := func(v, edge, d, first, exp int) bool {
		e := uint(exp) + level
		return v%(d<<e) == 0 || v == edge && first<<level&(1<<e-1) != 0
	}
	if !starts(y, g.y0, c.dy, pos.y0, p.expH) || !starts(x, g.x0, c.dx, pos.x0, p.expW) {
		return 0, false
	}
	i := ceilDiv(x, c.dx<<level)>>uint(p.expW) - p.x0
	j := ceilDiv(y, c.dy<<level)>>uint(p.expH) - p.y0
	return i + j*p.w, true
}

// packets gives the packets of a range in the correct order, without the packets that
// an earlier range of this grid had.
//
// Parameters:
//   - r: the range.
func (g *packetGrid) packets(r packetRange) iter.Seq[packetID] {
	return func(yield func(packetID) bool) {
		if r.comp0 >= len(g.comps) || r.comp1 > len(g.comps) {
			return
		}
		if g.done == nil {
			g.done = make([]uint16, g.maxPrecincts*len(g.comps)*g.maxRes)
		}
		// visit gives one packet. The result is false if the iteration must stop.
		visit := func(id packetID) bool {
			if id.layer >= g.layers {
				return false
			}
			done := &g.done[(id.res*len(g.comps)+id.comp)*g.maxPrecincts+id.precinct]
			if id.layer < int(*done) {
				return true
			}
			*done = uint16(id.layer + 1)
			return yield(id)
		}
		if r.order.byPosition() {
			g.visitPositions(&r, visit)
		} else {
			g.visitNumbers(&r, visit)
		}
	}
}

// visitNumbers calls a function for the packets of the orders LRCP and RLCP.
//
// Parameters:
//   - r: the range.
//   - visit: the function. It gives false to stop.
func (g *packetGrid) visitNumbers(r *packetRange, visit func(packetID) bool) {
	// inner does the loops that the two orders have in common.
	inner := func(layer, res int) bool {
		for comp := r.comp0; comp < r.comp1; comp++ {
			c := &g.comps[comp]
			if res >= len(c.res) {
				continue
			}
			end := c.res[res].w * c.res[res].h
			if r.limited {
				end = min(end, r.precinct1)
			}
			for p := r.precinct0; p < end; p++ {
				if !visit(packetID{comp, res, p, layer}) {
					return false
				}
			}
		}
		return true
	}
	res1 := min(r.res1, g.maxRes)
	if r.order == LRCP {
		for layer := r.layer0; layer < r.layer1; layer++ {
			for res := r.res0; res < res1; res++ {
				if !inner(layer, res) {
					return
				}
			}
		}
		return
	}
	for res := r.res0; res < res1; res++ {
		for layer := r.layer0; layer < r.layer1; layer++ {
			if !inner(layer, res) {
				return
			}
		}
	}
}

// visitPositions calls a function for the packets of the orders RPCL, PCRL and CPRL.
//
// Parameters:
//   - r: the range.
//   - visit: the function. It gives false to stop.
func (g *packetGrid) visitPositions(r *packetRange, visit func(packetID) bool) {
	area := g.rect
	if r.limited {
		area = r.area
	}
	// layers visits all layers of the precinct at a point.
	layers := func(comp, res, x, y int) bool {
		if res >= len(g.comps[comp].res) {
			return true
		}
		p, ok := g.at(comp, res, x, y)
		if !ok {
			return true
		}
		for layer := r.layer0; layer < r.layer1; layer++ {
			if !visit(packetID{comp, res, p, layer}) {
				return false
			}
		}
		return true
	}
	// scan calls a function for all points where a precinct can start.
	scan := func(dx, dy int, point func(x, y int) bool) bool {
		if dx == 0 || dy == 0 {
			return false
		}
		for y := area.y0; y < area.y1; y += dy - y%dy {
			for x := area.x0; x < area.x1; x += dx - x%dx {
				if !point(x, y) {
					return false
				}
			}
		}
		return true
	}
	// compResolutions visits the resolutions of a component at a point.
	compResolutions := func(comp, x, y int) bool {
		for res := r.res0; res < min(r.res1, len(g.comps[comp].res)); res++ {
			if !layers(comp, res, x, y) {
				return false
			}
		}
		return true
	}

	dx, dy := 0, 0
	for i := range g.comps {
		cdx, cdy := g.comps[i].precinctSize()
		dx, dy = smallest(dx, cdx), smallest(dy, cdy)
	}
	switch r.order {
	case RPCL:
		for res := r.res0; res < min(r.res1, g.maxRes); res++ {
			if !scan(dx, dy, func(x, y int) bool {
				for comp := r.comp0; comp < r.comp1; comp++ {
					if !layers(comp, res, x, y) {
						return false
					}
				}
				return true
			}) {
				return
			}
		}
	case PCRL:
		scan(dx, dy, func(x, y int) bool {
			for comp := r.comp0; comp < r.comp1; comp++ {
				if !compResolutions(comp, x, y) {
					return false
				}
			}
			return true
		})
	case CPRL:
		for comp := r.comp0; comp < r.comp1; comp++ {
			cdx, cdy := g.comps[comp].precinctSize()
			if !scan(cdx, cdy, func(x, y int) bool { return compResolutions(comp, x, y) }) {
				return
			}
		}
	}
}

// smallest gives the smaller one of two sizes. A size of 0 is not known.
//
// Parameters:
//   - a, b: the sizes.
func smallest(a, b int) int {
	if a == 0 || b == 0 {
		return max(a, b)
	}
	return min(a, b)
}

// divide makes the ranges for the tile-parts. Each letter of the order until the given one
// has a separate range for each of its values.
//
// Parameters:
//   - r: all packets.
//   - letter: the last letter to divide, or 0 to make only one range.
func (g *packetGrid) divide(r packetRange, letter byte) []packetRange {
	letters := r.order.String()
	end := strings.IndexByte(letters, letter)
	out := []packetRange{r}
	for i := 0; i <= end; i++ {
		var divided []packetRange
		for _, from := range out {
			divided = append(divided, g.split(from, letters[i])...)
		}
		out = divided
	}
	return out
}

// split makes a range for each value of one letter.
//
// Parameters:
//   - r: the range to divide.
//   - letter: L, R, C or P.
func (g *packetGrid) split(r packetRange, letter byte) []packetRange {
	var out []packetRange
	each := func(first, end int, set func(p *packetRange, v int)) {
		for v := first; v < end; v++ {
			part := r
			set(&part, v)
			out = append(out, part)
		}
	}
	switch letter {
	case 'L':
		each(r.layer0, r.layer1, func(p *packetRange, v int) { p.layer0, p.layer1 = v, v+1 })
	case 'R':
		each(r.res0, r.res1, func(p *packetRange, v int) { p.res0, p.res1 = v, v+1 })
	case 'C':
		each(r.comp0, r.comp1, func(p *packetRange, v int) { p.comp0, p.comp1 = v, v+1 })
	case 'P':
		r.limited = true
		if !r.order.byPosition() {
			each(0, g.maxPrecincts, func(p *packetRange, v int) { p.precinct0, p.precinct1 = v, v+1 })
			break
		}
		for y := g.y0; y < g.y1; y += g.dy - y%g.dy {
			for x := g.x0; x < g.x1; x += g.dx - x%g.dx {
				r.area = rect{x, y, x + g.dx - x%g.dx, y + g.dy - y%g.dy}.intersect(g.rect)
				out = append(out, r)
			}
		}
	}
	return out
}
