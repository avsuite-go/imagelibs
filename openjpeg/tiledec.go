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
// Ported from OpenJPEG 2.5.4: src/lib/openjp2/tcd.c, t1.c

package openjpeg

import (
	"iter"
	"sync"
)

// tileDecoder decodes one tile.
type tileDecoder struct {
	frame  *frameHeader
	params *tileParams
	custom *customTransform // Used for transformCustom. It can be nil.
	number int              // The tile number.

	window  rect   // The part of the reference grid to decode.
	reduce  int    // Number of the highest resolutions to ignore.
	layers  int    // Number of quality layers to decode.
	used    []bool // The components to decode. If it is nil, all of them.
	strict  bool
	workers int

	headers *[]byte // Packet headers from PPM or PPT markers, or nil.
	tile    *tile[decBlock]
	comps   []componentDecoder
}

// componentDecoder is the state of one component.
type componentDecoder struct {
	info     *componentInfo
	params   *componentParams
	tile     *tileComponent[decBlock]
	want     rect // The part to decode, in the coordinates of the highest resolution.
	resFound int  // The highest resolution for which there is data.
	samples  sampleBuffer
}

// uses tells if the decoder decodes a component.
//
// Parameters:
//   - i: number of the component.
func (t *tileDecoder) uses(i int) bool { return t.used == nil || t.used[i] }

// decode decodes the tile.
//
// Parameters:
//   - data: the packets.
//   - dst: the planes of the picture that get the samples. Planes that are not in use
//     are ignored.
func (t *tileDecoder) decode(data []byte, dst []plane[int32]) error {
	var err error
	if t.tile, err = newTile[decBlock](t.frame, t.params, t.number, false); err != nil {
		return err
	}
	t.comps = make([]componentDecoder, len(t.tile.comps))
	for i := range t.comps {
		c := &t.comps[i]
		c.info, c.params, c.tile = &t.frame.comps[i], &t.params.comps[i], &t.tile.comps[i]
		if t.uses(i) {
			top := c.params.numRes - 1 - t.reduce
			c.want = t.window.ceilDiv(c.info.dx, c.info.dy).intersect(c.tile.rect).ceilDivPow2(t.reduce)
			c.planLevels(top, c.want)
		}
	}
	if err := t.readPackets(data); err != nil {
		return err
	}
	if err := t.decodeBlocks(); err != nil {
		return err
	}
	for i := range t.comps {
		if t.uses(i) {
			t.comps[i].samples.synthesize(t.workers)
		}
	}
	if err := t.inverseTransform(); err != nil {
		return err
	}
	for i := range t.comps {
		if t.uses(i) {
			c := &t.comps[i]
			c.samples.store(&dst[i], c.want, c.info, c.params.dcShift, t.workers)
		}
	}
	return nil
}

// levelPlan tells which part of a resolution is necessary for a part of the picture.
type levelPlan struct {
	// need is the part that must be correct after the wavelet transform.
	need rect
	// work is the part that the transform calculates. It is larger, because samples
	// near its edges can be incorrect.
	work rect
}

// planLevels calculates the necessary part of each resolution, and of the bands.
//
// Parameters:
//   - top: the highest resolution to decode.
//   - want: the necessary part of this resolution.
func (c *componentDecoder) planLevels(top int, want rect) []levelPlan {
	margin := wavelet97.margin
	if c.params.reversible {
		margin = wavelet53.margin
	}
	plan := make([]levelPlan, top+1)
	for r := top; r > 0; r-- {
		p := &plan[r]
		p.need = want
		if !want.empty() {
			// Start and end at an even position, or at the edge of the resolution.
			p.work = rect{
				(want.x0>>1 - margin) * 2, (want.y0>>1 - margin) * 2,
				((want.x1+1)>>1 + margin) * 2, ((want.y1+1)>>1 + margin) * 2,
			}.intersect(c.tile.res[r].rect)
		}
		want = p.work.ceilDivPow2(1)
		for i := range c.tile.res[r].bands {
			b := &c.tile.res[r].bands[i]
			b.interest = halfBand(p.work, b.num)
		}
	}
	plan[0] = levelPlan{want, want}
	c.tile.res[0].bands[0].interest = want
	return plan
}

// halfBand gives the part of a band that belongs to a part of a resolution.
//
// Parameters:
//   - r: the part of the resolution.
//   - num: the band number.
func halfBand(r rect, num int) rect {
	x, y := num&1, num>>1
	return rect{r.x0 - x, r.y0 - y, r.x1 - x, r.y1 - y}.ceilDivPow2(1)
}

// readPackets finds the data of all code blocks.
//
// Parameters:
//   - data: the packets.
func (t *tileDecoder) readPackets(data []byte) error {
	d := packetDecoder{tile: t.tile, params: t.params, headers: t.headers, strict: t.strict}
	grid := newPacketGrid(t.frame, t.params, t.number)
	for _, r := range t.params.ranges(len(t.comps), grid.maxRes) {
		// The components for which all packets of the range were skipped until now.
		skippedAll := make([]bool, len(t.comps))
		for i := range skippedAll {
			skippedAll[i] = true
		}
		for id := range grid.packets(r) {
			c := &t.comps[id.comp]
			top := max(c.params.numRes-1-t.reduce, 0)
			skip := id.layer >= t.layers || id.res > top || !c.needsPrecinct(id)
			n, err := d.decode(id, data, skip)
			if err != nil {
				return err
			}
			data = data[n:]
			if !skip {
				skippedAll[id.comp] = false
				c.resFound = max(c.resFound, id.res)
			} else if skippedAll[id.comp] && c.resFound == 0 {
				c.resFound = top
			}
		}
	}
	return nil
}

// ranges gives the packet ranges for the decoder.
//
// Parameters:
//   - comps: number of components.
//   - maxRes: largest number of resolutions.
func (t *tileParams) ranges(comps, maxRes int) []packetRange {
	if len(t.changes) == 0 {
		return []packetRange{{order: t.order, layer1: t.layers, res1: maxRes, comp1: comps}}
	}
	var out []packetRange
	for _, c := range t.changes {
		out = append(out, packetRange{
			order: c.order, layer1: min(c.layer1, t.layers),
			res0: c.res0, res1: c.res1, comp0: c.comp0, comp1: c.comp1,
		})
	}
	return out
}

// needsPrecinct tells if a packet has data that the decoder needs.
//
// Parameters:
//   - id: the packet.
func (c *componentDecoder) needsPrecinct(id packetID) bool {
	res := &c.tile.res[id.res]
	for i := range res.bands {
		b := &res.bands[i]
		if id.precinct < len(b.precincts) && !b.precincts[id.precinct].intersect(b.interest).empty() {
			return true
		}
	}
	return false
}

// blockDecoders keeps the decoders that are not in use, for the next tile.
var blockDecoders = sync.Pool{New: func() any { return new(blockDecoder) }}

// blockJob is a code block that the decoder must decode.
type blockJob struct {
	comp  *componentDecoder
	res   int
	band  *band[decBlock]
	block *decBlock
}

// decodeBlocks decodes the code blocks into new buffers.
func (t *tileDecoder) decodeBlocks() error {
	var jobs []blockJob
	for i := range t.comps {
		if t.uses(i) {
			jobs = t.comps[i].prepare(t.reduce, jobs)
		}
	}
	var failure error
	var once sync.Once
	parallel(t.workers, len(jobs), 1, func(items iter.Seq[int]) {
		d := blockDecoders.Get().(*blockDecoder)
		defer blockDecoders.Put(d)
		for i := range items {
			j := &jobs[i]
			if err := d.decode(j.block, j.band, j.comp.params); err != nil {
				once.Do(func() { failure = err })
				return
			}
			j.comp.samples.setBlock(j, d.data)
		}
	})
	return failure
}

// prepare makes the buffer for the samples, and finds the necessary code blocks.
//
// Parameters:
//   - reduce: number of the highest resolutions to ignore.
//   - jobs: the function appends the code blocks to this slice.
func (c *componentDecoder) prepare(reduce int, jobs []blockJob) []blockJob {
	// If there is no data for the highest resolutions, only a smaller picture is
	// available.
	found := c.resFound
	plan := c.planLevels(found, c.want.ceilDivPow2(c.params.numRes-1-reduce-found))
	if c.params.reversible {
		c.samples = newSynthesizer(plan, wavelet53, func(dst, src []int32, _ float32) { halve(dst, src) },
			addClamp)
	} else {
		c.samples = newSynthesizer(plan, wavelet97, dequantize, roundClamp)
	}
	for r := range found + 1 {
		for i := range c.tile.res[r].bands {
			b := &c.tile.res[r].bands[i]
			for j := range b.precincts {
				p := &b.precincts[j]
				if p.intersect(b.interest).empty() {
					continue
				}
				for k := range p.blocks {
					if !p.blocks[k].intersect(b.interest).empty() {
						jobs = append(jobs, blockJob{c, r, b, &p.blocks[k]})
					}
				}
			}
		}
	}
	return jobs
}

// sampleBuffer has the samples of a component, as int32 or as float32.
type sampleBuffer interface {
	// setBlock stores the coefficients of a decoded code block. Different goroutines
	// can call it for different blocks.
	//
	// Parameters:
	//   - j: the code block.
	//   - data: the coefficients in rows, multiplied by 2.
	setBlock(j *blockJob, data []int32)

	// synthesize does the wavelet transform for all levels.
	//
	// Parameters:
	//   - workers: largest number of goroutines.
	synthesize(workers int)

	// store writes the samples to the picture.
	//
	// Parameters:
	//   - dst: the plane of the picture.
	//   - want: position of the samples in the picture. If the buffer has fewer
	//     samples, the function writes only the part at the top left.
	//   - info: gives the range of the samples.
	//   - shift: the number to add to each sample.
	//   - workers: largest number of goroutines.
	store(dst *plane[int32], want rect, info *componentInfo, shift int32, workers int)
}

// synthesizer is the implementation of sampleBuffer.
type synthesizer[T sample] struct {
	wavelet *wavelet[T]
	plan    []levelPlan
	// levels has the buffer of each resolution. A level uses a part of the buffer of
	// the next level, if all of its samples are necessary there.
	levels []plane[T]

	// fromBlock changes the coefficients of a code block.
	fromBlock func(dst []T, src []int32, step float32)
	// toSample rounds the samples, adds a number, and limits them to a range.
	toSample func(dst []int32, src []T, shift, lo, hi int32)
}

// newSynthesizer makes the buffers.
//
// Parameters:
//   - plan: the necessary part of each resolution.
//   - w: the wavelet transform.
//   - fromBlock, toSample: the conversion functions.
func newSynthesizer[T sample](plan []levelPlan, w *wavelet[T], fromBlock func([]T, []int32, float32),
	toSample func([]int32, []T, int32, int32, int32)) *synthesizer[T] {
	s := &synthesizer[T]{wavelet: w, plan: plan, levels: make([]plane[T], len(plan)), fromBlock: fromBlock, toSample: toSample}
	top := len(plan) - 1
	for r := top; r >= 0; r-- {
		if r < top && plan[r].work == plan[r].need {
			s.levels[r] = s.levels[r+1].part(0, 0, plan[r].work)
		} else {
			s.levels[r] = newPlane[T](plan[r].work)
		}
	}
	return s
}

func (s *synthesizer[T]) setBlock(j *blockJob, data []int32) {
	level := &s.levels[j.res]
	part := j.block.intersect(j.band.interest)
	x, y := part.x0-j.band.interest.x0, part.y0-j.band.interest.y0
	// The high bands are at the right and at the bottom of the low band.
	low := level.ceilDivPow2(1)
	if j.band.num&1 != 0 {
		x += low.width()
	}
	if j.band.num&2 != 0 {
		y += low.height()
	}
	w := j.block.width()
	step := j.band.step / 2
	for i := range part.height() {
		src := data[(part.y0-j.block.y0+i)*w+part.x0-j.block.x0:][:part.width()]
		s.fromBlock(level.row(y + i)[x:x+len(src)], src, step)
	}
}

func (s *synthesizer[T]) synthesize(workers int) {
	for r := 1; r < len(s.levels); r++ {
		if s.levels[r].empty() {
			continue
		}
		if below := &s.levels[r-1]; s.plan[r-1].work != s.plan[r-1].need && !s.plan[r-1].need.empty() {
			need := s.plan[r-1].need
			for y := range need.height() {
				copy(s.levels[r].row(y), below.row(y + need.y0 - below.y0)[need.x0-below.x0:][:need.width()])
			}
		}
		transform2D[T]{s.wavelet, s.levels[r], workers}.inverse2D()
	}
}

// result gives the samples that are correct.
func (s *synthesizer[T]) result() plane[T] {
	top := len(s.levels) - 1
	need := s.plan[top].need
	if need.empty() {
		return plane[T]{rect: need}
	}
	return s.levels[top].part(need.x0-s.levels[top].x0, need.y0-s.levels[top].y0, need)
}

func (s *synthesizer[T]) store(dst *plane[int32], want rect, info *componentInfo, shift int32, workers int) {
	src := s.result()
	lo, hi := info.sampleRange()
	parallel(workers, src.height(), 32, func(rows iter.Seq[int]) {
		for y := range rows {
			row := src.row(y)
			s.toSample(dst.row(want.y0 - dst.y0 + y)[want.x0-dst.x0:][:len(row)], row, shift, lo, hi)
		}
	})
}

// inverseTransform does the component transform.
func (t *tileDecoder) inverseTransform() error {
	if t.params.transform == transformNone || t.used != nil || len(t.comps) < 3 {
		return nil
	}
	n := 3
	if t.params.transform == transformCustom {
		if t.custom == nil {
			return nil
		}
		n = len(t.comps)
	}
	var ints []plane[int32]
	var floats []plane[float32]
	for i := range n {
		switch s := t.comps[i].samples.(type) {
		case *synthesizer[int32]:
			ints = append(ints, s.result())
		case *synthesizer[float32]:
			floats = append(floats, s.result())
		}
	}
	switch {
	case len(ints) == n && sameSize(ints):
		if t.params.transform == transformCustom {
			return errorf("a custom component transform with the reversible wavelet transform is not supported")
		}
		transformRows(t.workers, ints, rctInverse)
	case len(floats) == n && sameSize(floats):
		if t.params.transform == transformCustom {
			t.custom.decode(t.workers, floats)
		} else {
			transformRows(t.workers, floats, ictInverse)
		}
	default:
		return errorf("the components of the component transform are different")
	}
	return nil
}

// sameSize tells if all planes have the same size.
//
// Parameters:
//   - p: the planes.
func sameSize[T sample](p []plane[T]) bool {
	for i := range p {
		if p[i].width() != p[0].width() || p[i].height() != p[0].height() {
			return false
		}
	}
	return true
}
