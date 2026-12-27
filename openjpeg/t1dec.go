// Copyright (c) 2002-2014, Universite catholique de Louvain (UCL), Belgium
// Copyright (c) 2002-2014, Professor Benoit Macq
// Copyright (c) 2001-2003, David Janssens
// Copyright (c) 2002-2003, Yannick Verschueren
// Copyright (c) 2003-2007, Francois-Olivier Devaux
// Copyright (c) 2003-2014, Antonin Descampe
// Copyright (c) 2005, Herve Drolon, FreeImage Team
// Copyright (c) 2007, Callum Lerwick
// Copyright (c) 2012, Carl Hetherington
// Copyright (c) 2017, IntoPIX SA
// Use of this source code is governed by the BSD license in the LICENSE file.
//
// Ported from OpenJPEG 2.5.4: src/lib/openjp2/t1.c

package openjpeg

// blockDecoder decodes the passes of one code block after the other. It is not safe
// for concurrent use: each worker has its own decoder.
type blockDecoder struct {
	blockState
	mq   mqDecoder
	zc   *[512]uint8 // Zero-coding contexts of the band.
	data []int32     // Coefficients in rows of w samples, multiplied by 2.
	raw  bool        // The current segment has raw bits.

	bytes []byte  // Copy of the compressed bytes.
	ht    htState // Working memory for HT code blocks.
}

// decode decodes a code block into d.data.
//
// Parameters:
//   - cblk: the code block.
//   - b: the band that contains it.
//   - c: the coding parameters of the component.
func (d *blockDecoder) decode(cblk *decBlock, b *band[decBlock], c *componentParams) error {
	d.setSize(cblk.width(), cblk.height())
	d.causal = c.blockStyle&styleCausal != 0
	n := d.w * d.h
	if cap(d.data) < n {
		d.data = make([]int32, n)
	}
	d.data = d.data[:n]
	clear(d.data)
	d.zc = &luts.zc[b.num]

	plane := c.roiShift + cblk.numBPS // Current bit plane plus one.
	if plane >= 31 {
		return errorf("code block has %d bit planes; the maximum is 30", plane)
	}
	if cblk.corrupted || len(cblk.chunks) == 0 {
		return nil
	}
	// The entropy decoder writes a marker into the 2 bytes after a segment.
	d.bytes = append(cblk.appendBytes(d.bytes[:0]), 0, 0)
	if c.blockStyle&styleHT != 0 {
		return d.decodeHT(cblk, b.numBPS, c)
	}

	d.mq.resetContexts()
	pass := passCleanup
	pos := 0
	for i := range cblk.segs[:cblk.realNumSegs] {
		seg := &cblk.segs[i]
		d.raw = c.blockStyle&styleBypass != 0 && pass != passCleanup && plane <= cblk.numBPS-4
		if d.raw {
			d.mq.initRaw(d.bytes, pos, seg.length)
		} else {
			d.mq.initMQ(d.bytes, pos, seg.length)
		}
		pos += seg.length
		for n := 0; n < seg.realNumPasses && plane >= 1; n++ {
			switch pass {
			case passSignificance:
				d.significancePass(plane)
			case passRefinement:
				d.refinementPass(plane)
			case passCleanup:
				d.cleanupPass(plane)
				if c.blockStyle&styleSegSymbols != 0 {
					for range 4 {
						d.mq.decode(&d.mq.ctx[ctxUni])
					}
				}
			}
			if c.blockStyle&styleReset != 0 && !d.raw {
				d.mq.resetContexts()
			}
			if pass++; pass > passCleanup {
				pass = passSignificance
				plane--
			}
		}
		d.mq.closeSegment()
	}
	if c.roiShift > 0 {
		d.unshiftInterest(c.roiShift)
	}
	return nil
}

// unshiftInterest divides the samples of the region of interest. The encoder
// multiplied them, so that all their bits come before the bits of the other samples.
//
// Parameters:
//   - shift: base-2 logarithm of the factor.
func (d *blockDecoder) unshiftInterest(shift int) {
	if shift >= 31 {
		clear(d.data)
		return
	}
	for i, v := range d.data {
		switch {
		case v >= 1<<uint(shift):
			d.data[i] = v >> uint(shift)
		case v <= -1<<uint(shift):
			d.data[i] = -(-v >> uint(shift))
		}
	}
}

// The coding passes of a bit plane, in their order.
const (
	passSignificance = iota
	passRefinement
	passCleanup
)

// decodeSign decodes the sign of a sample that becomes significant, and stores the
// sample.
//
// Parameters:
//   - p: index of the flags word.
//   - pos: index of the sample.
//   - row: the row in the stripe multiplied by 3.
//   - value: the magnitude.
func (d *blockDecoder) decodeSign(p, pos int, row uint32, value int32) {
	var sign uint32
	if d.raw {
		sign = d.mq.rawBit()
	} else {
		lu := uint8(signIndex(d.flags[p], d.flags[p-1], d.flags[p+1], row))
		sign = d.mq.decode(&d.mq.ctx[luts.sc[lu]]) ^ uint32(luts.spb[lu])
	}
	if sign != 0 {
		value = -value
	}
	d.data[pos] = value
	d.setSignificant(p, row, sign)
}

// significancePass decodes the samples that are not significant, but have a
// significant neighbour.
//
// Parameters:
//   - plane: number of the bit plane plus one.
func (d *blockDecoder) significancePass(plane int) {
	value := int32(1)<<plane | int32(1)<<plane>>1
	for y := 0; y < d.h; y += 4 {
		p := (y/4+1)*d.stride + 1
		rows := min(4, d.h-y)
		for x := range d.w {
			if d.flags[p+x] == 0 {
				continue
			}
			for r := range rows {
				row := uint32(3 * r)
				f := d.flags[p+x] >> (row & 31)
				if f&(sigmaThis|piThis) != 0 || f&sigmaNeighbours == 0 {
					continue
				}
				var bit uint32
				if d.raw {
					bit = d.mq.rawBit()
				} else {
					bit = d.mq.decode(&d.mq.ctx[d.zc[f&sigmaNeighbours]])
				}
				if bit != 0 {
					d.decodeSign(p+x, (y+r)*d.w+x, row, value)
				}
				d.flags[p+x] |= piThis << (row & 31)
			}
		}
	}
}

// refinementPass decodes one more bit of the samples that were significant before
// this bit plane.
//
// Parameters:
//   - plane: number of the bit plane plus one.
func (d *blockDecoder) refinementPass(plane int) {
	half := int32(1) << plane >> 1
	for y := 0; y < d.h; y += 4 {
		p := (y/4+1)*d.stride + 1
		rows := min(4, d.h-y)
		words := d.flags[p:][:d.w]
		for x, all := range words {
			if all&sigmaColumn == 0 {
				continue
			}
			for r := range rows {
				row := uint32(3 * r)
				f := all >> (row & 31)
				if f&(sigmaThis|piThis) != sigmaThis {
					continue
				}
				var bit uint32
				if d.raw {
					bit = d.mq.rawBit()
				} else {
					bit = d.mq.decode(&d.mq.ctx[refineContext(f)])
				}
				v := &d.data[(y+r)*d.w+x]
				// Move away from zero for a 1 bit, and to zero for a 0 bit.
				if (bit != 0) != (*v < 0) {
					*v += half
				} else {
					*v -= half
				}
				words[x] |= muThis << (row & 31)
			}
		}
	}
}

// cleanupPass decodes all samples that the other passes of the bit plane did not
// decode.
//
// Parameters:
//   - plane: number of the bit plane plus one.
func (d *blockDecoder) cleanupPass(plane int) {
	value := int32(1)<<plane | int32(1)<<plane>>1
	for y := 0; y < d.h; y += 4 {
		p := (y/4+1)*d.stride + 1
		rows := min(4, d.h-y)
		for x := range d.w {
			first := 0
			// Run-length mode: a column of 4 rows without any flag.
			if rows == 4 && d.flags[p+x] == 0 {
				if d.mq.decode(&d.mq.ctx[ctxAgg]) == 0 {
					continue
				}
				run := d.mq.decode(&d.mq.ctx[ctxUni])
				run = run<<1 | d.mq.decode(&d.mq.ctx[ctxUni])
				d.decodeSign(p+x, (y+int(run))*d.w+x, 3*run, value)
				first = int(run) + 1
			}
			for r := first; r < rows; r++ {
				row := uint32(3 * r)
				f := d.flags[p+x] >> (row & 31)
				if f&(sigmaThis|piThis) != 0 {
					continue
				}
				if d.mq.decode(&d.mq.ctx[d.zc[f&sigmaNeighbours]]) != 0 {
					d.decodeSign(p+x, (y+r)*d.w+x, row, value)
				}
			}
			d.flags[p+x] &^= piColumn
		}
	}
}
