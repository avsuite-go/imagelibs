// Copyright (c) 2002-2014, Universite catholique de Louvain (UCL), Belgium
// Copyright (c) 2002-2014, Professor Benoit Macq
// Copyright (c) 2001-2003, David Janssens
// Copyright (c) 2002-2003, Yannick Verschueren
// Copyright (c) 2003-2007, Francois-Olivier Devaux
// Copyright (c) 2003-2014, Antonin Descampe
// Copyright (c) 2005, Herve Drolon, FreeImage Team
// Copyright (c) 2006-2007, Parvatha Elangovan
// Copyright (c) 2008, 2011-2012, Centre National d'Etudes Spatiales (CNES), FR
// Copyright (c) 2012, CS Systemes d'Information, France
// Copyright (c) 2017, IntoPIX SA
// Use of this source code is governed by the BSD license in the LICENSE file.
//
// Ported from OpenJPEG 2.5.4: src/lib/openjp2/tcd.c, tcd.h

package openjpeg

import "math"

// The types below are the structure of a tile. The type parameter B is the type of a
// code block: decBlock or encBlock.

// tile is the root of the structure.
type tile[B any] struct {
	rect
	comps []tileComponent[B]
}

// tileComponent is one component of a tile.
type tileComponent[B any] struct {
	rect
	res []resolution[B]
}

// resolution is one resolution level. Level 0 is the smallest picture.
type resolution[B any] struct {
	rect
	pw, ph int // Number of precincts.
	bands  []band[B]
}

// band is one band of the wavelet transform.
type band[B any] struct {
	rect
	num       int // 0 LL, 1 HL, 2 LH, 3 HH.
	precincts []precinct[B]
	numBPS    int     // Number of bit planes.
	step      float32 // Quantisation step.
	// interest is the part that the decoder needs. Data out of it is ignored.
	interest rect
}

// precinct is a group of code blocks. A packet has the data of one precinct.
type precinct[B any] struct {
	rect
	blocks    []B
	inclusion tagTree // First layer with data for each block.
	zeros     tagTree // Number of bit planes without data for each block.
}

// codeBlock is the common part of the code blocks of the encoder and the decoder.
type codeBlock struct {
	rect
	numBPS  int // Number of coded bit planes.
	lenBits int // State of the code for the segment lengths.
}

// base gives access to the common part. This is the interface that the code for the
// tile structure uses.
func (b *codeBlock) base() *codeBlock { return b }

// blockPointer is the constraint for a pointer to a code block.
type blockPointer[B any] interface {
	*B
	base() *codeBlock
}

// maxTileItems is the largest number of precincts and code blocks in a tile. It is a
// protection against small files that make the decoder use very much memory.
const maxTileItems = 1 << 26

// newTile makes the structure of a tile.
//
// Parameters:
//   - f: the picture.
//   - params: the coding parameters of the tile.
//   - n: the tile number.
//   - encoder: true for the encoder. The gain of the bands is a part of the
//     quantisation step only there, or for the reversible transform.
func newTile[B any, P blockPointer[B]](f *frameHeader, params *tileParams, n int, encoder bool) (*tile[B], error) {
	t := &tile[B]{rect: f.tileRect(n), comps: make([]tileComponent[B], len(f.comps))}
	if t.empty() {
		return nil, errorf("tile %d is empty", n)
	}
	items := 0
	for i := range t.comps {
		info, cp := &f.comps[i], &params.comps[i]
		c := &t.comps[i]
		c.rect = t.rect.ceilDiv(info.dx, info.dy)
		c.res = make([]resolution[B], cp.numRes)
		step := 0
		for r := range c.res {
			res := &c.res[r]
			level := cp.numRes - 1 - r
			res.rect = c.rect.ceilDivPow2(level)
			grid := newPrecinctGrid(res.rect, cp.precW[r], cp.precH[r])
			res.pw, res.ph = grid.w, grid.h
			nums := []int{1, 2, 3}
			if r == 0 {
				nums = nums[:1]
				nums[0] = 0
			}
			res.bands = make([]band[B], len(nums))
			for j, num := range nums {
				b := &res.bands[j]
				b.num = num
				b.rect = c.bandRect(level, num)
				s := cp.steps[step]
				step++
				if encoder && b.empty() {
					continue
				}
				gain := bandGain(num)
				if !encoder && !cp.reversible {
					gain = 0
				}
				b.step = float32((1 + float64(s.mant)/2048) * math.Pow(2, float64(info.precision+gain-s.exp)))
				b.numBPS = s.exp + cp.guardBits - 1
				if items += res.pw * res.ph; items > maxTileItems {
					return nil, errorf("tile %d has too many precincts", n)
				}
				b.precincts = make([]precinct[B], res.pw*res.ph)
				for k := range b.precincts {
					p := &b.precincts[k]
					p.rect = grid.cell(k%res.pw, k/res.pw, num != 0).intersect(b.rect)
					w, h := cp.precW[r], cp.precH[r]
					if num != 0 {
						w, h = w-1, h-1
					}
					added := addBlocks[B, P](p, min(cp.blockW, w), min(cp.blockH, h))
					if items += added; items > maxTileItems {
						return nil, errorf("tile %d has too many code blocks", n)
					}
				}
			}
		}
	}
	return t, nil
}

// bandGain gives the base-2 logarithm of the gain of a band.
//
// Parameters:
//   - num: the band number.
func bandGain(num int) int { return [4]int{0, 1, 1, 2}[num] }

// bandRect gives the position of a band in the coordinates of the band.
//
// Parameters:
//   - level: number of the decomposition levels above the resolution.
//   - num: the band number.
func (c *tileComponent[B]) bandRect(level, num int) rect {
	if num == 0 {
		return c.ceilDivPow2(level)
	}
	// The odd samples start with an offset of one sample of the resolution.
	x, y := (num&1)<<uint(level), (num>>1)<<uint(level)
	return rect{c.x0 - x, c.y0 - y, c.x1 - x, c.y1 - y}.ceilDivPow2(level + 1)
}

// precinctGrid gives the positions of the precincts of a resolution.
type precinctGrid struct {
	x0, y0     int // Position of the first precinct, in units of the precinct size.
	w, h       int // Number of precincts.
	expW, expH int // Exponents of the precinct size.
}

// newPrecinctGrid calculates the grid.
//
// Parameters:
//   - r: position of the resolution.
//   - expW, expH: exponents of the precinct size.
func newPrecinctGrid(r rect, expW, expH int) precinctGrid {
	g := precinctGrid{x0: r.x0 >> uint(expW), y0: r.y0 >> uint(expH), expW: expW, expH: expH}
	if r.x0 != r.x1 {
		g.w = ceilDivPow2(r.x1, expW) - g.x0
	}
	if r.y0 != r.y1 {
		g.h = ceilDivPow2(r.y1, expH) - g.y0
	}
	return g
}

// cell gives the position of a precinct.
//
// Parameters:
//   - i, j: column and row of the precinct.
//   - half: true for the bands of resolutions 1 and more, which have half the size of
//     the resolution.
func (g *precinctGrid) cell(i, j int, half bool) rect {
	i, j = i+g.x0, j+g.y0
	expW, expH := uint(g.expW), uint(g.expH)
	if half {
		// The caller makes sure that these exponents are not 0.
		expW, expH = expW-1, expH-1
	}
	return rect{i << expW, j << expH, (i + 1) << expW, (j + 1) << expH}
}

// addBlocks makes the code blocks of a precinct.
//
// Parameters:
//   - p: the precinct.
//   - expW, expH: exponents of the size of the code blocks.
//
// The result is the number of blocks.
func addBlocks[B any, P blockPointer[B]](p *precinct[B], expW, expH int) int {
	x0, y0 := p.x0>>uint(expW), p.y0>>uint(expH)
	w, h := ceilDivPow2(p.x1, expW)-x0, ceilDivPow2(p.y1, expH)-y0
	if w <= 0 || h <= 0 || w > maxTileItems || h > maxTileItems/w {
		return max(0, w) * max(0, h)
	}
	p.blocks = make([]B, w*h)
	p.inclusion, p.zeros = newTagTree(w, h), newTagTree(w, h)
	for i := range p.blocks {
		x, y := x0+i%w, y0+i/w
		cell := rect{x << uint(expW), y << uint(expH), (x + 1) << uint(expW), (y + 1) << uint(expH)}
		P(&p.blocks[i]).base().rect = cell.intersect(p.rect)
	}
	return w * h
}
