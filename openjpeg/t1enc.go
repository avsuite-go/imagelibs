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

import "math"

// blockEncoder encodes code blocks. It is not safe for concurrent use: each worker
// has its own encoder.
type blockEncoder struct {
	blockState
	mq mqEncoder
	zc *[512]uint8 // Zero-coding contexts of the band.
	// data has the coefficients as a sign bit and a magnitude with nmseFracBits
	// fractional bits. The 4 samples of a stripe column are together: this is the
	// order in which the passes read them.
	data []uint32
	nmse int32 // Decrease of the distortion in the current pass, times 8192.
	raw  bool  // The current pass writes raw bits.
}

// signBit marks a negative coefficient in blockEncoder.data.
const signBit = 1 << 31

// magnitude gives the absolute value of an element of blockEncoder.data.
//
// Parameters:
//   - v: the element.
func magnitude(v uint32) uint32 { return v &^ signBit }

// blockWeights has the factors that change the errors of the coefficients of a band
// into errors of the picture.
type blockWeights struct {
	component float64 // Norm of the component transform.
	band      float64 // Norm of the wavelet band.
	step      float64 // Quantisation step.
}

// distortion calculates the decrease of the squared error for a coding pass.
//
// Parameters:
//   - nmse: the sum from the lookup tables.
//   - plane: the bit plane.
func (w blockWeights) distortion(nmse int32, plane int) float64 {
	v := float64(float64(w.component*w.band)*w.step) * float64(int32(1)<<plane)
	return float64(v * float64(float64(v*float64(nmse))/8192))
}

// load copies the coefficients of a code block from the tile buffer.
//
// Parameters:
//   - src: the buffer, starting at the first sample of the code block.
//   - stride: distance between two rows of the buffer.
//   - w, h: size of the code block.
//   - convert: changes a buffer element into a signed coefficient with
//     nmseFracBits fractional bits.
//
// The result is the largest magnitude.
func load[T int32 | float32](e *blockEncoder, src []T, stride, w, h int, convert func(T) int32) uint32 {
	e.setSize(w, h)
	if cap(e.data) < w*h {
		e.data = make([]uint32, w*h)
	}
	e.data = e.data[:w*h]
	var largest uint32
	pos := 0
	for y := 0; y < h; y += 4 {
		rows := min(4, h-y)
		for x := range w {
			for r := range rows {
				v := convert(src[(y+r)*stride+x])
				m := uint32(v)
				if v < 0 {
					m = min(uint32(-v), signBit-1)
					largest = max(largest, m)
					m |= signBit
				} else {
					largest = max(largest, m)
				}
				e.data[pos] = m
				pos++
			}
		}
	}
	return largest
}

// encode encodes the loaded coefficients.
//
// Parameters:
//   - cblk: the code block that gets the passes and the bytes.
//   - largest: the largest magnitude, from load.
//   - band: the band number: 0 LL, 1 HL, 2 LH, 3 HH.
//   - style: the code-block style bits.
//   - weights: factors for the distortion.
//
// The result is the total decrease of the distortion.
func (e *blockEncoder) encode(cblk *encBlock, largest uint32, band int, style uint8, weights blockWeights) float64 {
	cblk.passes = cblk.passes[:0]
	cblk.numBPS = 0
	if largest != 0 {
		cblk.numBPS = max(0, floorLog2(int(largest))+1-nmseFracBits)
	}
	if cblk.numBPS == 0 {
		return 0
	}
	e.zc = &luts.zc[band]
	e.causal = style&styleCausal != 0
	if n := maxBlockBytes(e.w, e.h); len(e.mq.buf) < n {
		e.mq.buf = make([]byte, n)
	}
	e.mq.resetContexts()
	e.mq.start()

	total := 0.0
	predictable := style&stylePredictable != 0
	pass := passCleanup
	restart := false
	for plane := cblk.numBPS - 1; plane >= 0; {
		e.raw = style&styleBypass != 0 && pass != passCleanup && plane < cblk.numBPS-4
		if restart {
			if e.raw {
				e.mq.startRaw()
			} else {
				e.mq.restart()
			}
		}
		e.nmse = 0
		switch pass {
		case passSignificance:
			e.significancePass(plane)
		case passRefinement:
			e.refinementPass(plane)
		case passCleanup:
			e.cleanupPass(plane)
			if style&styleSegSymbols != 0 {
				e.mq.segmentMark()
			}
		}
		total += weights.distortion(e.nmse, plane)
		p := codingPass{distortion: total, terminated: endsSegment(cblk.numBPS, style, plane, pass)}
		switch {
		case p.terminated && e.raw:
			e.mq.flushRaw(predictable)
		case p.terminated && predictable:
			e.mq.flushPredictable()
		case p.terminated:
			e.mq.flush()
		case !e.raw:
			p.rate = 3 // The decoder can need these bytes to decode the pass.
		case e.mq.rawNeedsByte(predictable):
			p.rate = 1
		}
		p.rate += e.mq.numBytes()
		cblk.passes = append(cblk.passes, p)
		restart = p.terminated
		if pass++; pass > passCleanup {
			pass = passSignificance
			plane--
		}
		if style&styleReset != 0 {
			e.mq.resetContexts()
		}
	}
	e.finish(cblk)
	return total
}

// finish calculates the final length of each pass and copies the bytes.
//
// Parameters:
//   - cblk: the code block.
func (e *blockEncoder) finish(cblk *encBlock) {
	// A pass cannot be longer than the passes after it.
	limit := e.mq.numBytes()
	for i := len(cblk.passes) - 1; i >= 0; i-- {
		p := &cblk.passes[i]
		limit = min(limit, p.rate)
		p.rate = limit
	}
	out := e.mq.buf[1:]
	previous := 0
	for i := range cblk.passes {
		p := &cblk.passes[i]
		// A segment must not end with 0xFF.
		if p.rate > 0 && out[p.rate-1] == 0xff {
			p.rate--
		}
		p.length = p.rate - previous
		previous = p.rate
	}
	cblk.data = append(cblk.data[:0], out[:e.mq.numBytes()]...)
}

// maxBlockBytes gives the size of the output buffer for a code block.
//
// Parameters:
//   - w, h: size of the code block.
func maxBlockBytes(w, h int) int {
	// Each bit plane has at most 3 passes with a few bytes of termination, and each
	// sample needs at most a little more than 32 bits plus the sign.
	return 1 + 74 + 32*3*8 + w*h*8
}

// endsSegment tells if the codeword segment ends after a pass.
//
// Parameters:
//   - numBPS: number of bit planes of the code block.
//   - style: the code-block style bits.
//   - plane, pass: the bit plane and the pass.
func endsSegment(numBPS int, style uint8, plane, pass int) bool {
	switch {
	case pass == passCleanup && plane == 0, style&styleTermAll != 0:
		return true
	case style&styleBypass != 0:
		return plane == numBPS-4 && pass == passCleanup || plane < numBPS-4 && pass != passSignificance
	}
	return false
}

// distortionOf looks up the decrease of the distortion for one sample.
//
// Parameters:
//   - normal, last: the table for most bit planes and for bit plane 0.
//   - m: the magnitude of the sample.
//   - plane: the bit plane.
func distortionOf(normal, last *[1 << nmseBits]int32, m uint32, plane int) int32 {
	if plane > 0 {
		return normal[m>>uint(plane&31)&nmseMask]
	}
	return last[m&nmseMask]
}

// encodeSign encodes the sign of a sample that becomes significant.
//
// Parameters:
//   - p: index of the flags word.
//   - v: the sample.
//   - row: the row in the stripe multiplied by 3.
//   - plane: the bit plane.
func (e *blockEncoder) encodeSign(p int, v, row uint32, plane int) {
	e.nmse += distortionOf(&luts.sig, &luts.sig0, magnitude(v), plane)
	sign := v >> 31
	if e.raw {
		e.mq.putRaw(sign)
	} else {
		lu := uint8(signIndex(e.flags[p], e.flags[p-1], e.flags[p+1], row))
		e.mq.encode(&e.mq.ctx[luts.sc[lu]], sign^uint32(luts.spb[lu]))
	}
	e.setSignificant(p, row, sign)
}

// significancePass encodes the samples that are not significant, but have a
// significant neighbour.
//
// Parameters:
//   - plane: the bit plane.
func (e *blockEncoder) significancePass(plane int) {
	shift := uint(plane+nmseFracBits) & 31
	for y := 0; y < e.h; y += 4 {
		p := (y/4+1)*e.stride + 1
		rows := min(4, e.h-y)
		for x := range e.w {
			if e.flags[p+x] == 0 {
				continue
			}
			column := e.data[y*e.w+x*rows:][:rows]
			for r, v := range column {
				row := uint32(3 * r)
				f := e.flags[p+x] >> (row & 31)
				if f&(sigmaThis|piThis) != 0 || f&sigmaNeighbours == 0 {
					continue
				}
				bit := magnitude(v) >> shift & 1
				if e.raw {
					e.mq.putRaw(bit)
				} else {
					e.mq.encode(&e.mq.ctx[e.zc[f&sigmaNeighbours]], bit)
				}
				if bit != 0 {
					e.encodeSign(p+x, v, row, plane)
				}
				e.flags[p+x] |= piThis << (row & 31)
			}
		}
	}
}

// refinementPass encodes one more bit of the samples that were significant before
// this bit plane.
//
// Parameters:
//   - plane: the bit plane.
func (e *blockEncoder) refinementPass(plane int) {
	shift := uint(plane+nmseFracBits) & 31
	for y := 0; y < e.h; y += 4 {
		p := (y/4+1)*e.stride + 1
		rows := min(4, e.h-y)
		words := e.flags[p:][:e.w]
		for x, all := range words {
			if all&sigmaColumn == 0 {
				continue
			}
			column := e.data[y*e.w+x*rows:][:rows]
			for r, v := range column {
				row := uint32(3 * r)
				f := all >> (row & 31)
				if f&(sigmaThis|piThis) != sigmaThis {
					continue
				}
				m := magnitude(v)
				e.nmse += distortionOf(&luts.ref, &luts.ref0, m, plane)
				bit := m >> shift & 1
				if e.raw {
					e.mq.putRaw(bit)
				} else {
					e.mq.encode(&e.mq.ctx[refineContext(f)], bit)
				}
				words[x] |= muThis << (row & 31)
			}
		}
	}
}

// cleanupPass encodes all samples that the other passes of the bit plane did not
// encode.
//
// Parameters:
//   - plane: the bit plane.
func (e *blockEncoder) cleanupPass(plane int) {
	shift := uint(plane+nmseFracBits) & 31
	for y := 0; y < e.h; y += 4 {
		p := (y/4+1)*e.stride + 1
		rows := min(4, e.h-y)
		for x := range e.w {
			column := e.data[y*e.w+x*rows:][:rows]
			first := 0
			// Run-length mode: a column of 4 rows without any flag.
			if rows == 4 && e.flags[p+x] == 0 {
				run := 0
				for run < 4 && magnitude(column[run])>>shift&1 == 0 {
					run++
				}
				if run == 4 {
					e.mq.encode(&e.mq.ctx[ctxAgg], 0)
					continue
				}
				e.mq.encode(&e.mq.ctx[ctxAgg], 1)
				e.mq.encode(&e.mq.ctx[ctxUni], uint32(run>>1))
				e.mq.encode(&e.mq.ctx[ctxUni], uint32(run&1))
				e.encodeSign(p+x, column[run], uint32(3*run), plane)
				first = run + 1
			}
			for r := first; r < rows; r++ {
				row := uint32(3 * r)
				f := e.flags[p+x] >> (row & 31)
				if f&(sigmaThis|piThis) != 0 {
					continue
				}
				bit := magnitude(column[r]) >> shift & 1
				e.mq.encode(&e.mq.ctx[e.zc[f&sigmaNeighbours]], bit)
				if bit != 0 {
					e.encodeSign(p+x, column[r], row, plane)
				}
			}
			e.flags[p+x] &^= piColumn
		}
	}
}

// quantizer gives the conversion function for load for the irreversible transform.
//
// Parameters:
//   - step: the quantisation step of the band.
func quantizer(step float32) func(float32) int32 {
	return func(v float32) int32 {
		return int32(math.RoundToEven(float64(float32(v/step) * (1 << nmseFracBits))))
	}
}

// reversibleCoefficient is the conversion function for load for the reversible
// transform.
//
// Parameters:
//   - v: the coefficient.
func reversibleCoefficient(v int32) int32 { return v << nmseFracBits }
