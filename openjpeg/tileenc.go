// Copyright (c) 2002-2014, Universite catholique de Louvain (UCL), Belgium
// Copyright (c) 2002-2014, Professor Benoit Macq
// Copyright (c) 2001-2003, David Janssens
// Copyright (c) 2002-2003, Yannick Verschueren
// Copyright (c) 2003-2007, Francois-Olivier Devaux
// Copyright (c) 2003-2014, Antonin Descampe
// Copyright (c) 2005, Herve Drolon, FreeImage Team
// Copyright (c) 2008, 2011-2012, Centre National d'Etudes Spatiales (CNES), FR
// Copyright (c) 2012, CS Systemes d'Information, France
// Copyright (c) 2017, IntoPIX SA
// Use of this source code is governed by the BSD license in the LICENSE file.
//
// Ported from OpenJPEG 2.5.4: src/lib/openjp2/tcd.c, t1.c

package openjpeg

import (
	"iter"
	"sync"
)

// tileEncoder encodes one tile.
type tileEncoder struct {
	plan   *encodePlan
	params *tileParams
	number int
	grid   *packetGrid
	// parts has the packets of each tile-part.
	parts   []packetRange
	workers int

	tile       *tile[encBlock]
	blocks     []blockPlace
	distortion float64 // Decrease of the distortion for all passes.
}

// blockPlace is a code block, and its position in the tile.
type blockPlace struct {
	comp, res int
	band      *band[encBlock]
	block     *encBlock
}

// newTileEncoder prepares the encoder of a tile.
//
// Parameters:
//   - p: the plan.
//   - n: the tile number.
func newTileEncoder(p *encodePlan, n int) (*tileEncoder, error) {
	t := &tileEncoder{plan: p, params: p.tileParams(n), number: n}
	t.grid = newPacketGrid(&p.frameHeader, t.params, n)
	for _, r := range t.params.ranges(len(p.comps), t.grid.maxRes) {
		t.parts = append(t.parts, t.grid.divide(r, byte(p.options.TileParts))...)
	}
	if len(t.parts) > 255 {
		return nil, errorf("tile %d has %d tile-parts, but the limit is 255", n, len(t.parts))
	}
	return t, nil
}

// analysis has the functions that change the samples into coefficients. The type is int32 for
// the transform without loss, and float32 for the other one.
type analysis[T sample] struct {
	wavelet *wavelet[T]
	// fromSample subtracts a number from the samples.
	fromSample func(dst []T, src []int32, shift int32, info *componentInfo)
	// mix does the component transform.
	mix func(c0, c1, c2 []T)
	// toBlock gives the function that quantises the coefficients of a band.
	toBlock func(step float32) func(T) int32
}

// The two kinds of analysis.
var (
	reversibleAnalysis = &analysis[int32]{
		wavelet: wavelet53, fromSample: centerSamples, mix: rctForward,
		toBlock: func(float32) func(int32) int32 { return reversibleCoefficient },
	}
	irreversibleAnalysis = &analysis[float32]{
		wavelet: wavelet97, mix: ictForward, toBlock: quantizer,
		fromSample: func(dst []float32, src []int32, shift int32, info *componentInfo) {
			var part [256]int32
			for len(src) > 0 {
				n := min(len(src), len(part))
				centerSamples(part[:n], src[:n], shift, info)
				toFloat(dst[:n], part[:n])
				dst, src = dst[n:], src[n:]
			}
		},
	}
)

// centerSamples does dst = src-shift. It also limits the samples to the permitted range.
//
// Parameters:
//   - dst: the result.
//   - src: the samples.
//   - shift: the number to subtract.
//   - info: gives the range.
func centerSamples(dst, src []int32, shift int32, info *componentInfo) {
	lo, hi := info.sampleRange()
	addClamp(dst, src, -shift, lo-shift, hi-shift)
}

// encodeBlocks changes the samples of the tile into encoded code blocks.
func (t *tileEncoder) encodeBlocks() error {
	var err error
	if t.tile, err = newTile[encBlock](&t.plan.frameHeader, t.params, t.number, true); err != nil {
		return err
	}
	t.listBlocks()
	if t.params.comps[0].reversible {
		return encodeSamples(t, reversibleAnalysis)
	}
	return encodeSamples(t, irreversibleAnalysis)
}

// listBlocks finds all code blocks, and makes their layers.
func (t *tileEncoder) listBlocks() {
	for i := range t.tile.comps {
		c := &t.tile.comps[i]
		for r := range c.res {
			for j := range c.res[r].bands {
				b := &c.res[r].bands[j]
				for k := range b.precincts {
					blocks := b.precincts[k].blocks
					for l := range blocks {
						t.blocks = append(t.blocks, blockPlace{i, r, b, &blocks[l]})
					}
				}
			}
		}
	}
	layers := make([]blockLayer, len(t.blocks)*t.params.layers)
	for _, b := range t.blocks {
		b.block.layers, layers = layers[:t.params.layers:t.params.layers], layers[t.params.layers:]
	}
}

// encodeSamples does the transforms, and encodes the code blocks.
//
// Parameters:
//   - t: the tile.
//   - a: the functions for the kind of transform.
func encodeSamples[T sample](t *tileEncoder, a *analysis[T]) error {
	planes := make([]plane[T], len(t.tile.comps))
	for i := range planes {
		planes[i] = newPlane[T](t.tile.comps[i].rect)
		src, dst, info, shift := &t.plan.planes[i], &planes[i], &t.plan.comps[i], t.params.comps[i].dcShift
		parallel(t.workers, dst.height(), 32, func(rows iter.Seq[int]) {
			for y := range rows {
				from := src.row(y + dst.y0 - src.y0)[dst.x0-src.x0:][:dst.width()]
				a.fromSample(dst.row(y), from, shift, info)
			}
		})
	}
	switch t.params.transform {
	case transformStandard:
		transformRows(t.workers, planes[:3], a.mix)
	case transformCustom:
		if floats, ok := any(planes).([]plane[float32]); ok {
			t.plan.custom.apply(t.workers, floats)
		}
	}
	for i := range planes {
		res := t.tile.comps[i].res
		for r := len(res) - 1; r > 0; r-- {
			transform2D[T]{a.wavelet, planes[i].part(0, 0, res[r].rect), t.workers}.forward2D()
		}
	}
	return encodeCoefficients(t, a, planes)
}

// blockEncoders keeps the encoders that are not in use, for the next tile.
var blockEncoders = sync.Pool{New: func() any { return new(blockEncoder) }}

// encodeCoefficients encodes the code blocks.
//
// Parameters:
//   - t: the tile.
//   - a: the functions for the kind of transform.
//   - planes: the coefficients of each component. The low band of each level is at the top
//     left.
func encodeCoefficients[T sample](t *tileEncoder, a *analysis[T], planes []plane[T]) error {
	gains := make([]float64, len(t.blocks))
	var failure firstError
	parallel(t.workers, len(t.blocks), 1, func(items iter.Seq[int]) {
		e := blockEncoders.Get().(*blockEncoder)
		defer blockEncoders.Put(e)
		for i := range items {
			p := &t.blocks[i]
			x, y := p.block.x0-p.band.x0, p.block.y0-p.band.y0
			if p.res > 0 {
				// The high bands are at the right and at the bottom of the low band.
				low := t.tile.comps[p.comp].res[p.res-1].rect
				x += (p.band.num & 1) * low.width()
				y += (p.band.num >> 1) * low.height()
			}
			src := planes[p.comp].data[y*planes[p.comp].stride+x:]
			w, h, stride := p.block.width(), p.block.height(), planes[p.comp].stride
			if p.band.numBPS > maxSafeBits && !fitsBlock(src, stride, w, h, p.band.step) {
				failure.set(i, errorf("the coefficients of component %d are too large", p.comp))
				return
			}
			largest := load(e, src, stride, w, h, a.toBlock(p.band.step))
			gains[i] = e.encode(p.block, largest, p.band.num, t.params.comps[p.comp].blockStyle, t.weights(p))
			if p.block.numBPS > p.band.numBPS {
				failure.set(i, errorf("the coefficients of component %d are too large for %d guard bits",
					p.comp, t.params.comps[p.comp].guardBits))
				return
			}
		}
	})
	// The sum always has the same order, thus the rounding is always the same.
	for _, g := range gains {
		t.distortion += g
	}
	return failure.err
}

// maxSafeBits is the largest number of bit planes for which the coefficients cannot be too
// large for the block encoder. It has some reserve.
const maxSafeBits = 31 - nmseFracBits - 1

// fitsBlock tells if the block encoder can use the coefficients.
//
// Parameters:
//   - src: the coefficients.
//   - stride: distance between two rows.
//   - w, h: size of the code block.
//   - step: the quantisation step.
func fitsBlock[T sample](src []T, stride, w, h int, step float32) bool {
	const limit = 1 << (31 - nmseFracBits)
	for y := range h {
		for _, v := range src[y*stride:][:w] {
			if q := float64(v) / float64(step); q >= limit || q <= -limit {
				return false
			}
		}
	}
	return true
}

// weights gives the factors for the distortion of a code block.
//
// Parameters:
//   - p: the code block.
func (t *tileEncoder) weights(p *blockPlace) blockWeights {
	c := &t.params.comps[p.comp]
	w := blockWeights{component: 1, step: float64(p.band.step)}
	switch {
	case t.params.transform == transformCustom:
		w.component = t.plan.custom.norms[p.comp]
	case t.params.transform == transformStandard && p.comp < 3 && c.reversible:
		w.component = rctNorms[p.comp]
	case t.params.transform == transformStandard && p.comp < 3:
		w.component = ictNorms[p.comp]
	}
	w.band = bandNorm(c.reversible, c.numRes-1-p.res, p.band.num)
	if !c.reversible {
		w.step /= float64(int(1) << bandGain(p.band.num))
	}
	return w
}
