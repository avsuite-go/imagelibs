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
// Ported from OpenJPEG 2.5.4: src/lib/openjp2/tcd.c

package openjpeg

import "math"

// rateAllocator divides the coding passes of a tile between the quality layers.
type rateAllocator struct {
	*tileEncoder
	// lowest and highest are the limits of the decrease of the distortion for each byte.
	lowest, highest float64
	// largestError is the sum of the squared errors if all samples have the largest error.
	largestError float64
	// reached is the decrease of the distortion for all layers until now.
	reached float64
	// buf is the buffer for the packet headers when fits calculates a size.
	buf []byte
}

// allocate sets the number of passes in each layer of the code blocks.
//
// Parameters:
//   - rates: the size of each layer in bytes, or 0 without a limit. It can be nil.
//   - space: the largest size of all packets.
func (t *tileEncoder) allocate(rates []float32, space int) {
	o := &t.plan.options
	a := rateAllocator{tileEncoder: t, buf: make([]byte, space)}
	if len(o.BitPlanes) == 0 {
		a.measure()
	}
	for layer := range t.params.layers {
		size := space
		if len(rates) > 0 && rates[layer] > 0 {
			size = min(space, int(math.Ceil(float64(rates[layer]))))
		}
		gain := 0.0
		switch {
		case len(o.BitPlanes) > 0:
			a.fillBitPlanes(layer)
		case len(o.Quality) > 0 && o.Quality[layer] > 0:
			loss := a.largestError / math.Pow(10, float64(o.Quality[layer]/10))
			_, gain = a.fill(layer, a.threshold(layer, size, t.distortion-loss))
		case len(o.Quality) == 0 && rates[layer] > 0:
			_, gain = a.fill(layer, a.threshold(layer, size, 0))
		default:
			_, gain = a.fill(layer, -1)
		}
		a.reached += gain
		for _, p := range t.blocks {
			p.block.allocated += p.block.layers[layer].passes
		}
	}
}

// measure calculates the limits of the search for the best threshold.
func (a *rateAllocator) measure() {
	a.lowest = math.MaxFloat64
	samples := make([]int, len(a.tile.comps))
	for _, p := range a.blocks {
		samples[p.comp] += p.block.width() * p.block.height()
		previous := codingPass{}
		for _, pass := range p.block.passes {
			if n := pass.rate - previous.rate; n != 0 {
				slope := (pass.distortion - previous.distortion) / float64(n)
				a.lowest, a.highest = min(a.lowest, slope), max(a.highest, slope)
			}
			previous = pass
		}
	}
	for i, n := range samples {
		largest := float64(int(1)<<a.plan.comps[i].precision) - 1
		a.largestError += float64(largest * largest * float64(n))
	}
}

// threshold searches the threshold for a layer. A pass belongs to the layer if its decrease
// of the distortion for each byte is larger than the threshold.
//
// Parameters:
//   - layer: the layer.
//   - size: the largest size of all layers until this one.
//   - target: the necessary decrease of the distortion if the user gave the quality.
func (a *rateAllocator) threshold(layer, size int, target float64) float64 {
	byQuality := len(a.plan.options.Quality) > 0
	checkSize := !byQuality || a.plan.profile.isCinema() || a.plan.profile.isIMF()
	lo, hi := a.lowest, a.highest
	threshold, best := 0.0, 0.0
	fits := false
	for i := range 128 {
		next := (lo + hi) / 2
		if math.Abs(next-threshold) <= float64(0.5e-5*threshold) {
			break
		}
		threshold = next
		// If no code block changes, the size also does not change.
		changed, gain := a.fill(layer, threshold)
		if checkSize && (changed || i == 0) {
			fits = a.fits(layer+1, size)
		}
		ok := fits || !checkSize
		if byQuality && ok {
			ok = a.reached+gain < target
		}
		if ok {
			hi, best = threshold, threshold
		} else {
			lo = threshold
		}
	}
	if best == 0 {
		return threshold
	}
	return best
}

// fill puts passes into a layer.
//
// Parameters:
//   - layer: the layer.
//   - threshold: the necessary decrease of the distortion for each byte. If it is negative, the
//     layer gets all remaining passes.
//
// The results tell if the layer is different than before, and give the decrease of the
// distortion.
func (a *rateAllocator) fill(layer int, threshold float64) (changed bool, gain float64) {
	for i := range a.blocks {
		b := a.blocks[i].block
		n := b.allocated
		if threshold < 0 {
			n = len(b.passes)
		} else {
			n = b.selectPasses(threshold)
		}
		l := &b.layers[layer]
		if l.passes != n-b.allocated {
			changed = true
			b.setLayer(layer, n)
		}
		gain += l.distortion
	}
	return changed, gain
}

// selectPasses gives the number of passes until the last one that is better than a threshold.
//
// Parameters:
//   - threshold: the necessary decrease of the distortion for each byte.
func (b *encBlock) selectPasses(threshold float64) int {
	const epsilon = 0x1p-52
	n := b.allocated
	var last codingPass
	if n > 0 {
		last = b.passes[n-1]
	}
	for i := n; i < len(b.passes); i++ {
		p := &b.passes[i]
		length, gain := p.rate-last.rate, p.distortion-last.distortion
		if length == 0 && gain != 0 || length != 0 && threshold-gain/float64(uint32(length)) < epsilon {
			n, last = i+1, *p
		}
	}
	return n
}

// setLayer sets the passes of a layer.
//
// Parameters:
//   - layer: the layer.
//   - n: the number of passes of this layer and all layers before it.
func (b *encBlock) setLayer(layer, n int) {
	l := &b.layers[layer]
	*l = blockLayer{passes: n - b.allocated}
	if l.passes == 0 {
		return
	}
	var before codingPass
	if b.allocated > 0 {
		before = b.passes[b.allocated-1]
	}
	last := &b.passes[n-1]
	l.start, l.length = before.rate, last.rate-before.rate
	l.distortion = last.distortion - before.distortion
}

// fillBitPlanes puts the passes into a layer that the option BitPlanes gives.
//
// Parameters:
//   - layer: the layer.
func (a *rateAllocator) fillBitPlanes(layer int) {
	for i := range a.blocks {
		p := &a.blocks[i]
		precision := a.plan.comps[p.comp].precision
		// planes gives the number of bit planes for all layers until one layer.
		planes := func(layer int) int {
			index := 0
			if p.res > 0 {
				index = p.band.num - 1
			}
			v := a.plan.options.BitPlanes[(layer*a.plan.options.Resolutions+p.res)*3+index]
			return int(float32(v) * (float32(precision) / 16))
		}
		// The bit planes that are zero for all samples do not need passes.
		zeros := precision - p.block.numBPS
		count := max(0, planes(layer)-zeros)
		if layer > 0 {
			before := planes(layer - 1)
			count = max(0, planes(layer)-before-max(0, zeros-before))
		}
		n := p.block.allocated + 3*count
		if p.block.allocated == 0 && count > 0 {
			n -= 2 // The first bit plane has only one pass.
		}
		p.block.setLayer(layer, min(n, len(p.block.passes)))
	}
}

// fits tells if the packets of some layers are not too large.
//
// Parameters:
//   - layers: number of layers.
//   - size: the largest size.
func (a *rateAllocator) fits(layers, size int) bool {
	e := packetEncoder{tile: a.tile, params: a.params, buf: a.buf[:size], dry: true}
	limit := a.plan.options.MaxComponentSize
	for i := range a.tile.comps {
		start := e.pos
		for r := range a.tile.comps[i].res {
			res := &a.tile.comps[i].res[r]
			for j := range res.pw * res.ph {
				for layer := range layers {
					if e.encode(packetID{i, r, j, layer}) != nil {
						return false
					}
				}
			}
		}
		if limit > 0 && e.pos-start > limit {
			return false
		}
	}
	return true
}
